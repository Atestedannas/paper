package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 下载授权失败原因。handler 据此返回 402 并告诉用户可以用哪几种方式解锁。
var (
	// ErrDownloadAccessDenied 所有免费/已付途径都不满足，需要支付
	ErrDownloadAccessDenied = errors.New("需要支付或使用卡密后才能下载")
)

// 免费额度类型，与 system_settings 的 key 对应。
const (
	// SettingFreeDownloadLimit 每用户免费下载次数（0 或缺失表示不提供免费额度）
	SettingFreeDownloadLimit = "free_download_limit"
	// SettingPaymentConfig 支付策略配置（价格、是否免费）
	SettingPaymentConfig = "payment_config"
)

// DownloadAccessResult 描述一次下载授权的结果。
// Granted=false 时 Price 是建议售价，前端据此展示支付入口。
type DownloadAccessResult struct {
	Granted bool
	// Source 命中哪条通路：order | promo | free_quota | member | admin | free_service
	Source string
	// RefID 命中通路的凭证 ID（订单 ID / 卡密 grant ID），便于审计
	RefID *uuid.UUID
	// Idempotent=true 表示这个 job 之前已授权过（且仍在30分钟有效期内），本次没有产生任何扣费
	Idempotent bool
	// Price 未授权时的建议售价（元）
	Price float64
	// ExpiresAt 本次授权失效时间（30分钟防断网重下有效期）
	ExpiresAt *time.Time
	// Reason 未授权的可读原因
	Reason string
}

// DownloadStatusResult 描述下载前只读查询到的解锁与权益状态（不触发任何扣费）。
type DownloadStatusResult struct {
	Unlocked           bool       `json:"unlocked"`
	Source             string     `json:"source,omitempty"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	RemainingSeconds   int64      `json:"remaining_seconds"`
	IsFreeService       bool       `json:"is_free_service"`
	IsPrivileged        bool       `json:"is_privileged"`
	FreeQuotaRemaining  int        `json:"free_quota_remaining"`
	PaperQuotaRemaining int        `json:"paper_quota_remaining"`
	Price               float64    `json:"price"`
	HasUnusedPaidOrder  bool       `json:"has_unused_paid_order"`
}

// DownloadAccessGuard 是下载收费的唯一判定入口。
//
// 设计要点：
//  1. 幂等优先——先查 download_grants，命中直接放行，绝不重复扣费
//  2. 免费优先于收费——管理员/免费用户/会员/免费额度/卡密依次判断
//  3. 价格只从 system_settings 读，不再有第二套价格源
type DownloadAccessGuard struct {
	db *gorm.DB
}

func NewDownloadAccessGuard(db *gorm.DB) *DownloadAccessGuard {
	if db == nil {
		db = database.DB
	}
	return &DownloadAccessGuard{db: db}
}

// Authorize 判定 userID 是否可以下载 jobID 的产物。
// 授权成功时会写入 download_grants（幂等）。
func (g *DownloadAccessGuard) Authorize(ctx context.Context, jobID, userID uuid.UUID) (DownloadAccessResult, error) {
	if g == nil || g.db == nil {
		return DownloadAccessResult{}, fmt.Errorf("download access guard is not ready")
	}
	if jobID == uuid.Nil || userID == uuid.Nil {
		return DownloadAccessResult{}, fmt.Errorf("invalid job or user id")
	}

	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}

	// ① 幂等：这个 job 在 30 分钟防断网有效期内已授权过，直接放行且不产生任何扣费。
	// 若订单已支付解锁但从未成功下载完成（download_count == 0），即使超过 30 分钟也自动顺延刷新窗口，
	// 防止用户因首次网络中断或下载失败被迫二次付费。
	now := time.Now()
	var existing model.DownloadGrant
	if err := g.db.WithContext(ctx).
		Where("job_id = ? AND user_id = ?", jobID, userID).First(&existing).Error; err == nil {
		if isDownloadGrantActive(existing, now) {
			exp := grantEffectiveExpiry(existing)
			return DownloadAccessResult{
				Granted:    true,
				Source:     existing.Source,
				RefID:      existing.RefID,
				Idempotent: true,
				ExpiresAt:  &exp,
			}, nil
		}
		if existing.Source == model.DownloadSourceOrder && existing.DownloadCount == 0 {
			exp, renewErr := g.grant(ctx, job, existing.Source, existing.RefID)
			if renewErr == nil {
				return DownloadAccessResult{
					Granted:    true,
					Source:     existing.Source,
					RefID:      existing.RefID,
					Idempotent: true,
					ExpiresAt:  &exp,
				}, nil
			}
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return DownloadAccessResult{}, err
	}

	price, serviceFree := g.downloadPrice(ctx)

	// ② 服务本身免费（后台把下载价格设为 0 / 开启全站限免）
	if serviceFree {
		exp, err := g.grant(ctx, job, model.DownloadSourceFreeService, nil)
		if err != nil {
			return DownloadAccessResult{}, err
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceFreeService, ExpiresAt: &exp}, nil
	}

	var user model.User
	if err := g.db.WithContext(ctx).Select("id", "role", "is_free_user", "free_checks").
		First(&user, "id = ?", userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}

	// ③ 管理员 / 后台指定的免费用户
	if user.IsFreeUser || UserHasAdminRole(ctx, g.db, userID, user.Role) {
		exp, err := g.grant(ctx, job, model.DownloadSourceAdmin, nil)
		if err != nil {
			return DownloadAccessResult{}, err
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceAdmin, ExpiresAt: &exp}, nil
	}

	// ④ 会员权益包含 paper_download
	if granted, exp, err := g.tryMember(ctx, userID, job); err != nil {
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceMember, ExpiresAt: &exp}, nil
	}

	// ⑤ 免费额度（与后台 free_download_limit 实时联动，扣减与写入 grant 同事务原子执行）
	if granted, exp, err := g.tryFreeQuota(ctx, userID, job, user.FreeChecks); err != nil {
		if existingGrant, ok := g.lookupActiveGrant(ctx, job.ID, userID); ok {
			expVal := grantEffectiveExpiry(existingGrant)
			return DownloadAccessResult{Granted: true, Source: existingGrant.Source, RefID: existingGrant.RefID, Idempotent: true, ExpiresAt: &expVal}, nil
		}
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceFreeQuota, ExpiresAt: &exp}, nil
	}

	// ⑥ 已支付的订单（check_and_fix 或 paper_download，未使用）
	if granted, refID, exp, err := g.tryOrder(ctx, userID, job); err != nil {
		if existingGrant, ok := g.lookupActiveGrant(ctx, job.ID, userID); ok {
			expVal := grantEffectiveExpiry(existingGrant)
			return DownloadAccessResult{Granted: true, Source: existingGrant.Source, RefID: existingGrant.RefID, Idempotent: true, ExpiresAt: &expVal}, nil
		}
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceOrder, RefID: refID, ExpiresAt: &exp}, nil
	}

	// ⑦ 全部不满足：返回售价，让前端展示支付入口
	return DownloadAccessResult{
		Granted: false,
		Price:   price,
		Reason:  "请完成支付、使用体验卡密，或消耗免费次数后下载",
	}, nil
}

func isDownloadGrantActive(grant model.DownloadGrant, now time.Time) bool {
	return grantEffectiveExpiry(grant).After(now)
}

func grantEffectiveExpiry(grant model.DownloadGrant) time.Time {
	if grant.ExpiresAt != nil && !grant.ExpiresAt.IsZero() {
		return *grant.ExpiresAt
	}
	return grant.CreatedAt.Add(model.DownloadGrantTTL)
}

func (g *DownloadAccessGuard) lookupActiveGrant(ctx context.Context, jobID, userID uuid.UUID) (model.DownloadGrant, bool) {
	var existing model.DownloadGrant
	if err := g.db.WithContext(ctx).
		Where("job_id = ? AND user_id = ?", jobID, userID).First(&existing).Error; err == nil {
		if isDownloadGrantActive(existing, time.Now()) {
			return existing, true
		}
	}
	return model.DownloadGrant{}, false
}

// grant 写入或刷新授权凭证（30分钟有效）。并发冲突时回查是否已有有效授权。
func (g *DownloadAccessGuard) grant(ctx context.Context, job model.PaperWorkflowJob, source string, refID *uuid.UUID) (time.Time, error) {
	now := time.Now()
	exp := now.Add(model.DownloadGrantTTL)
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return g.grantInTxWithTime(ctx, tx, job, source, refID, now, exp)
	})
	if err == nil {
		return exp, nil
	}
	// 并发重复下载：唯一索引冲突说明别的请求已抢先授权且在有效期内。
	if existing, ok := g.lookupActiveGrant(ctx, job.ID, job.UserID); ok {
		return grantEffectiveExpiry(existing), nil
	}
	return time.Time{}, err
}

func (g *DownloadAccessGuard) grantInTx(ctx context.Context, tx *gorm.DB, job model.PaperWorkflowJob, source string, refID *uuid.UUID) error {
	now := time.Now()
	return g.grantInTxWithTime(ctx, tx, job, source, refID, now, now.Add(model.DownloadGrantTTL))
}

func (g *DownloadAccessGuard) grantInTxWithTime(ctx context.Context, tx *gorm.DB, job model.PaperWorkflowJob, source string, refID *uuid.UUID, now, exp time.Time) error {
	record := model.DownloadGrant{
		ID:            uuid.New(),
		JobID:         job.ID,
		UserID:        job.UserID,
		PaperID:       job.PaperID,
		Source:        source,
		RefID:         refID,
		ExpiresAt:     &exp,
		DownloadCount: 0,
		CreatedAt:     now,
	}
	return tx.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "job_id"}, {Name: "user_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"paper_id":       job.PaperID,
				"source":         source,
				"ref_id":         refID,
				"expires_at":     exp,
				"download_count": 0,
				"created_at":     now,
			}),
		}).
		Create(&record).Error
}

// RecordDownloadHit 在实际返回下载文件流后累计下载次数。
func (g *DownloadAccessGuard) RecordDownloadHit(ctx context.Context, jobID, userID uuid.UUID) error {
	if g == nil || g.db == nil || jobID == uuid.Nil || userID == uuid.Nil {
		return nil
	}
	return g.db.WithContext(ctx).Model(&model.DownloadGrant{}).
		Where("job_id = ? AND user_id = ?", jobID, userID).
		UpdateColumn("download_count", gorm.Expr("download_count + 1")).Error
}

// tryMember 检查会员权益是否包含下载服务且未超次数（扣减与 grant 同事务）。
func (g *DownloadAccessGuard) tryMember(ctx context.Context, userID uuid.UUID, job model.PaperWorkflowJob) (bool, time.Time, error) {
	granted := false
	var exp time.Time
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var member model.Member
		if err := tx.WithContext(ctx).
			Where("user_id = ? AND status = ? AND end_date > ?", userID, "active", time.Now()).
			First(&member).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var level model.MemberLevel
		if err := tx.WithContext(ctx).First(&level, "id = ?", member.MemberLevelID).Error; err != nil {
			return nil
		}
		features := map[string]interface{}{}
		if err := jsonUnmarshalFeatures(level.Features, &features); err != nil {
			return nil
		}
		allowed, _ := features["paper_download"].(bool)
		if !allowed {
			return nil
		}
		if level.MaxChecks > 0 && member.TotalChecks >= level.MaxChecks {
			return nil
		}
		// 原子扣减，避免并发超用
		query := tx.WithContext(ctx).Model(&model.Member{}).Where("id = ?", member.ID)
		if level.MaxChecks > 0 {
			query = query.Where("total_checks < ?", level.MaxChecks)
		}
		result := query.UpdateColumn("total_checks", gorm.Expr("total_checks + 1"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		now := time.Now()
		exp = now.Add(model.DownloadGrantTTL)
		if err := g.grantInTxWithTime(ctx, tx, job, model.DownloadSourceMember, nil, now, exp); err != nil {
			return err
		}
		granted = true
		return nil
	})
	if err != nil {
		return false, time.Time{}, err
	}
	return granted, exp, nil
}

// configuredFreeDownloadLimit 读取后台显式配置的免费次数上限。
// 返回 (次数上限, 是否已显式配置)。若两处配置均未设置（如精简测试库），返回 (0, false) 以兼容按 users.free_checks 校验。
func (g *DownloadAccessGuard) configuredFreeDownloadLimit(ctx context.Context) (int, bool) {
	if settings, err := g.paymentSettings(ctx); err == nil {
		if raw, exists := settings[SettingFreeDownloadLimit]; exists && raw != nil {
			if parsed, ok := parseConfigInt(raw); ok {
				if parsed < 0 {
					return 0, true
				}
				return parsed, true
			}
		}
	}
	var setting model.SystemSetting
	if err := g.db.WithContext(ctx).Where("key = ?", SettingFreeDownloadLimit).First(&setting).Error; err == nil {
		trimmed := strings.TrimSpace(setting.Value)
		if trimmed != "" {
			val := intFromSettingValue(trimmed)
			if val < 0 {
				val = 0
			}
			return val, true
		}
	}
	return 0, false
}

// EffectiveFreeQuotaRemaining 实时计算用户当前剩余可用免费下载次数（绝不依赖前端缓存）。
// 当后台显式配置了 free_download_limit：
//   - 若为 0：全站所有用户（含老账号残留余额）均返回 0；
//   - 若 > 0：按 max(0, free_download_limit - 该用户历史消耗 free_quota 次数) 实时计算。
func (g *DownloadAccessGuard) EffectiveFreeQuotaRemaining(ctx context.Context, userID uuid.UUID) int {
	if g == nil || g.db == nil || userID == uuid.Nil {
		return 0
	}
	var user model.User
	userFreeChecks := 0
	if err := g.db.WithContext(ctx).Select("free_checks").First(&user, "id = ?", userID).Error; err == nil {
		userFreeChecks = user.FreeChecks
	}
	return g.effectiveFreeQuotaRemainingWithDB(ctx, g.db, userID, userFreeChecks)
}

func (g *DownloadAccessGuard) effectiveFreeQuotaRemainingWithDB(ctx context.Context, db *gorm.DB, userID uuid.UUID, userFreeChecks int) int {
	limit, configured := g.configuredFreeDownloadLimit(ctx)
	if !configured {
		if userFreeChecks < 0 {
			return 0
		}
		return userFreeChecks
	}
	if limit <= 0 {
		return 0
	}
	var usedCount int64
	if err := db.WithContext(ctx).Model(&model.DownloadGrant{}).
		Where("user_id = ? AND source = ?", userID, model.DownloadSourceFreeQuota).
		Count(&usedCount).Error; err != nil {
		return 0
	}
	rem := limit - int(usedCount)
	if rem < 0 {
		return 0
	}
	return rem
}

// tryFreeQuota 消耗一次用户免费额度。
// 扣减/计数校验与 download_grants 写入在同一事务内，失败自动回滚。
func (g *DownloadAccessGuard) tryFreeQuota(ctx context.Context, userID uuid.UUID, job model.PaperWorkflowJob, _ int) (bool, time.Time, error) {
	granted := false
	var exp time.Time
	limit, configured := g.configuredFreeDownloadLimit(ctx)
	if configured && limit <= 0 {
		return false, time.Time{}, nil
	}

	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if configured {
			// 锁住用户行串行化同一账号的并发免费额度扣减
			var userRow model.User
			if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("id").First(&userRow, "id = ?", userID).Error; err != nil {
				return err
			}
			var usedCount int64
			if err := tx.WithContext(ctx).Model(&model.DownloadGrant{}).
				Where("user_id = ? AND source = ?", userID, model.DownloadSourceFreeQuota).
				Count(&usedCount).Error; err != nil {
				return err
			}
			if int(usedCount) >= limit {
				return nil
			}
			now := time.Now()
			exp = now.Add(model.DownloadGrantTTL)
			if err := g.grantInTxWithTime(ctx, tx, job, model.DownloadSourceFreeQuota, nil, now, exp); err != nil {
				return err
			}
			newRem := limit - int(usedCount) - 1
			if newRem < 0 {
				newRem = 0
			}
			if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).
				UpdateColumn("free_checks", newRem).Error; err != nil {
				return err
			}
			granted = true
			return nil
		}

		result := tx.WithContext(ctx).Model(&model.User{}).
			Where("id = ? AND free_checks > 0", userID).
			UpdateColumn("free_checks", gorm.Expr("free_checks - 1"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		now := time.Now()
		exp = now.Add(model.DownloadGrantTTL)
		if err := g.grantInTxWithTime(ctx, tx, job, model.DownloadSourceFreeQuota, nil, now, exp); err != nil {
			return err
		}
		granted = true
		return nil
	})
	if err != nil {
		return false, time.Time{}, err
	}
	return granted, exp, nil
}

// tryOrder 查找该用户已支付但尚未使用的订单（优先匹配当前论文，其次通用未绑定订单，禁止跨论文串单）。
// 订单认领与 download_grants 写入在同一事务内，失败自动回滚。
func (g *DownloadAccessGuard) tryOrder(ctx context.Context, userID uuid.UUID, job model.PaperWorkflowJob) (bool, *uuid.UUID, time.Time, error) {
	var claimedOrderID *uuid.UUID
	var exp time.Time
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var orders []model.Order
		if err := tx.WithContext(ctx).
			Where("user_id = ? AND payment_status = ? AND used_at IS NULL", userID, "paid").
			Order("created_at ASC").Find(&orders).Error; err != nil {
			return err
		}

		var candidates []model.Order
		var generic []model.Order
		for _, order := range orders {
			if order.ServiceType != "" && order.ServiceType != "check_and_fix" && order.ServiceType != "paper_download" {
				continue
			}
			if order.PaperID != nil && *order.PaperID != uuid.Nil {
				if *order.PaperID == job.PaperID {
					candidates = append(candidates, order)
				}
				// 跳过已绑定到其他论文的订单，防止跨论文串单
				continue
			}
			generic = append(generic, order)
		}
		candidates = append(candidates, generic...)

		for _, order := range candidates {
			now := time.Now()
			claim := tx.WithContext(ctx).Model(&model.Order{}).
				Where("id = ? AND used_at IS NULL", order.ID).
				Updates(map[string]interface{}{"paper_id": job.PaperID, "used_at": now})
			if claim.Error != nil {
				return claim.Error
			}
			if claim.RowsAffected != 1 {
				continue // 被别的请求抢先认领，试下一张
			}
			orderID := order.ID
			exp = now.Add(model.DownloadGrantTTL)
			if err := g.grantInTxWithTime(ctx, tx, job, model.DownloadSourceOrder, &orderID, now, exp); err != nil {
				return err
			}
			claimedOrderID = &orderID
			return nil
		}
		return nil
	})
	if err != nil {
		return false, nil, time.Time{}, err
	}
	if claimedOrderID != nil {
		return true, claimedOrderID, exp, nil
	}
	return false, nil, time.Time{}, nil
}

// downloadPrice 只从 system_settings 读取下载价格，消除多套价格源。
// 返回 (价格, 是否整体免费)。
func (g *DownloadAccessGuard) downloadPrice(ctx context.Context) (float64, bool) {
	settings, err := g.paymentSettings(ctx)
	if err != nil {
		return 9.9, false
	}
	if isCheckFree, ok := settings["is_check_free"].(bool); ok && isCheckFree {
		return 0, true
	}
	price, ok := parseSettingFloat(settings["paper_download"])
	if !ok {
		return 9.9, false
	}
	return price, price <= 0
}

// GetDownloadStatus 只读查询当前任务对用户的下载解锁与可用权益状态，绝不产生任何扣费。
func (g *DownloadAccessGuard) GetDownloadStatus(ctx context.Context, jobID, userID uuid.UUID) (*DownloadStatusResult, error) {
	if g == nil || g.db == nil {
		return nil, fmt.Errorf("download access guard is not ready")
	}
	if jobID == uuid.Nil || userID == uuid.Nil {
		return nil, fmt.Errorf("invalid job or user id")
	}

	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}

	price, serviceFree := g.downloadPrice(ctx)
	var user model.User
	if err := g.db.WithContext(ctx).Select("id", "role", "is_free_user", "free_checks", "paper_quota").
		First(&user, "id = ?", userID).Error; err != nil {
		return nil, err
	}

	isPrivileged := user.IsFreeUser || UserHasAdminRole(ctx, g.db, userID, user.Role) || g.hasActiveMemberDownload(ctx, userID)
	paperQuota := user.PaperQuota
	if paperQuota < 0 {
		paperQuota = 0
	}

	status := &DownloadStatusResult{
		IsFreeService:       serviceFree,
		IsPrivileged:        isPrivileged,
		FreeQuotaRemaining:  g.effectiveFreeQuotaRemainingWithDB(ctx, g.db, userID, user.FreeChecks),
		PaperQuotaRemaining: paperQuota,
		Price:               price,
	}

	now := time.Now()
	var existing model.DownloadGrant
	if err := g.db.WithContext(ctx).
		Where("job_id = ? AND user_id = ?", jobID, userID).First(&existing).Error; err == nil {
		if isDownloadGrantActive(existing, now) {
			exp := grantEffectiveExpiry(existing)
			rem := int64(exp.Sub(now).Seconds())
			if rem < 0 {
				rem = 0
			}
			status.Unlocked = true
			status.Source = existing.Source
			status.ExpiresAt = &exp
			status.RemainingSeconds = rem
		} else if existing.Source == model.DownloadSourceOrder && existing.DownloadCount == 0 {
			// 已支付订单若从未完成过下载（download_count == 0），即使超过 30 分钟也保持 Unlocked=true，
			// 避免前端误弹收费弹窗；实际下载时 Authorize 会自动续期刷新 30 分钟窗口。
			status.Unlocked = true
			status.Source = existing.Source
			status.RemainingSeconds = int64(model.DownloadGrantTTL.Seconds())
		}
	}

	if !status.Unlocked && g.db.Migrator().HasTable(&model.Order{}) {
		var count int64
		if err := g.db.WithContext(ctx).Model(&model.Order{}).
			Where("user_id = ? AND payment_status = ? AND used_at IS NULL AND (service_type IN (?, ?, ?) OR service_type IS NULL) AND (paper_id IS NULL OR paper_id = ?)",
				userID, "paid", "", "check_and_fix", "paper_download", job.PaperID).
			Count(&count).Error; err == nil && count > 0 {
			status.HasUnusedPaidOrder = true
		}
	}
	return status, nil
}

func (g *DownloadAccessGuard) hasActiveMemberDownload(ctx context.Context, userID uuid.UUID) bool {
	var member model.Member
	if err := g.db.WithContext(ctx).
		Where("user_id = ? AND status = ? AND end_date > ?", userID, "active", time.Now()).
		First(&member).Error; err != nil {
		return false
	}
	var level model.MemberLevel
	if err := g.db.WithContext(ctx).First(&level, "id = ?", member.MemberLevelID).Error; err != nil {
		return false
	}
	features := map[string]interface{}{}
	if err := jsonUnmarshalFeatures(level.Features, &features); err != nil {
		return false
	}
	allowed, _ := features["paper_download"].(bool)
	if !allowed {
		return false
	}
	return level.MaxChecks <= 0 || member.TotalChecks < level.MaxChecks
}

// UnlockWithFreeQuota 显式使用 1 次免费下载额度（或全站限免/管理员/会员特权）解锁 30 分钟下载。
func (g *DownloadAccessGuard) UnlockWithFreeQuota(ctx context.Context, jobID, userID uuid.UUID) (DownloadAccessResult, error) {
	if g == nil || g.db == nil {
		return DownloadAccessResult{}, fmt.Errorf("download access guard is not ready")
	}
	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}

	if existing, ok := g.lookupActiveGrant(ctx, jobID, userID); ok {
		exp := grantEffectiveExpiry(existing)
		return DownloadAccessResult{Granted: true, Source: existing.Source, RefID: existing.RefID, Idempotent: true, ExpiresAt: &exp}, nil
	}

	price, serviceFree := g.downloadPrice(ctx)
	if serviceFree {
		exp, err := g.grant(ctx, job, model.DownloadSourceFreeService, nil)
		if err != nil {
			return DownloadAccessResult{}, err
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceFreeService, ExpiresAt: &exp}, nil
	}

	var user model.User
	if err := g.db.WithContext(ctx).Select("id", "role", "is_free_user", "free_checks").
		First(&user, "id = ?", userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}
	if user.IsFreeUser || UserHasAdminRole(ctx, g.db, userID, user.Role) {
		exp, err := g.grant(ctx, job, model.DownloadSourceAdmin, nil)
		if err != nil {
			return DownloadAccessResult{}, err
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceAdmin, ExpiresAt: &exp}, nil
	}
	if granted, exp, err := g.tryMember(ctx, userID, job); err != nil {
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceMember, ExpiresAt: &exp}, nil
	}

	if granted, exp, err := g.tryFreeQuota(ctx, userID, job, user.FreeChecks); err != nil {
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceFreeQuota, ExpiresAt: &exp}, nil
	}

	return DownloadAccessResult{
		Granted: false,
		Price:   price,
		Reason:  "免费下载次数已用完，请选择账户次数余额抵扣、扫码支付或输入推广卡密",
	}, nil
}

// UnlockWithQuotaBalance 使用 1 次永久账户次数余额（次卡包/充值卡密）解锁 30 分钟下载。
func (g *DownloadAccessGuard) UnlockWithQuotaBalance(ctx context.Context, jobID, userID uuid.UUID) (DownloadAccessResult, error) {
	if g == nil || g.db == nil {
		return DownloadAccessResult{}, fmt.Errorf("download access guard is not ready")
	}
	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}
	if existing, ok := g.lookupActiveGrant(ctx, jobID, userID); ok {
		exp := grantEffectiveExpiry(existing)
		return DownloadAccessResult{Granted: true, Source: existing.Source, RefID: existing.RefID, Idempotent: true, ExpiresAt: &exp}, nil
	}

	var exp time.Time
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		jid := job.ID
		if _, err := adjustQuotaInTx(
			ctx, tx, userID, -1,
			model.QuotaChangeSingleDownload, "workflow_job", &jid,
			"单篇论文下载抵扣 1 次",
			nil,
		); err != nil {
			return err
		}
		now := time.Now()
		exp = now.Add(model.DownloadGrantTTL)
		return g.grantInTxWithTime(ctx, tx, job, model.DownloadSourceQuotaBalance, nil, now, exp)
	})
	if err != nil {
		if existing, ok := g.lookupActiveGrant(ctx, jobID, userID); ok {
			expVal := grantEffectiveExpiry(existing)
			return DownloadAccessResult{Granted: true, Source: existing.Source, RefID: existing.RefID, Idempotent: true, ExpiresAt: &expVal}, nil
		}
		if errors.Is(err, ErrInsufficientQuota) {
			price, _ := g.downloadPrice(ctx)
			return DownloadAccessResult{
				Granted: false,
				Price:   price,
				Reason:  ErrInsufficientQuota.Error(),
			}, nil
		}
		return DownloadAccessResult{}, err
	}
	return DownloadAccessResult{Granted: true, Source: model.DownloadSourceQuotaBalance, ExpiresAt: &exp}, nil
}

// UnlockWithOrder 显式使用已支付订单（可指定 orderID，为空时匹配最早未使用订单）解锁 30 分钟下载。
func (g *DownloadAccessGuard) UnlockWithOrder(ctx context.Context, jobID, userID, orderID uuid.UUID) (DownloadAccessResult, error) {
	if g == nil || g.db == nil {
		return DownloadAccessResult{}, fmt.Errorf("download access guard is not ready")
	}
	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}

	if existing, ok := g.lookupActiveGrant(ctx, jobID, userID); ok {
		exp := grantEffectiveExpiry(existing)
		return DownloadAccessResult{Granted: true, Source: existing.Source, RefID: existing.RefID, Idempotent: true, ExpiresAt: &exp}, nil
	}
	var expiredOrderGrant model.DownloadGrant
	if err := g.db.WithContext(ctx).
		Where("job_id = ? AND user_id = ? AND source = ? AND download_count = 0", jobID, userID, model.DownloadSourceOrder).
		First(&expiredOrderGrant).Error; err == nil {
		if exp, renewErr := g.grant(ctx, job, expiredOrderGrant.Source, expiredOrderGrant.RefID); renewErr == nil {
			return DownloadAccessResult{Granted: true, Source: expiredOrderGrant.Source, RefID: expiredOrderGrant.RefID, Idempotent: true, ExpiresAt: &exp}, nil
		}
	}

	if orderID == uuid.Nil {
		granted, refID, exp, err := g.tryOrder(ctx, userID, job)
		if err != nil {
			return DownloadAccessResult{}, err
		}
		if !granted {
			return DownloadAccessResult{}, errors.New("未找到已支付且未使用的下载订单")
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceOrder, RefID: refID, ExpiresAt: &exp}, nil
	}

	var exp time.Time
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ?", orderID, userID).
			First(&order).Error; err != nil {
			return errors.New("订单不存在")
		}
		if order.PaymentStatus != "paid" {
			return errors.New("订单尚未完成支付，请完成扫码或点击我已支付同步状态")
		}
		if order.UsedAt != nil {
			return errors.New("该支付订单已被使用")
		}
		if order.ServiceType != "" && order.ServiceType != "check_and_fix" && order.ServiceType != "paper_download" {
			return errors.New("订单服务类型不支持下载解锁")
		}
		now := time.Now()
		claim := tx.WithContext(ctx).Model(&model.Order{}).
			Where("id = ? AND used_at IS NULL", order.ID).
			Updates(map[string]interface{}{"paper_id": job.PaperID, "used_at": now})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			return errors.New("该支付订单已被使用")
		}
		exp = now.Add(model.DownloadGrantTTL)
		oid := order.ID
		return g.grantInTxWithTime(ctx, tx, job, model.DownloadSourceOrder, &oid, now, exp)
	})
	if err != nil {
		return DownloadAccessResult{}, err
	}
	oid := orderID
	return DownloadAccessResult{Granted: true, Source: model.DownloadSourceOrder, RefID: &oid, ExpiresAt: &exp}, nil
}

// UnlockWithPromoCode 直接输入卡密并在单事务内扣减卡密总次数、记录用户消耗并签发 30 分钟下载授权。
func (g *DownloadAccessGuard) UnlockWithPromoCode(ctx context.Context, jobID, userID uuid.UUID, rawCode string) (DownloadAccessResult, error) {
	if g == nil || g.db == nil {
		return DownloadAccessResult{}, fmt.Errorf("download access guard is not ready")
	}
	if strings.TrimSpace(rawCode) == "" {
		return DownloadAccessResult{}, ErrPromoCodeInvalid
	}

	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}

	if existing, ok := g.lookupActiveGrant(ctx, jobID, userID); ok {
		exp := grantEffectiveExpiry(existing)
		return DownloadAccessResult{Granted: true, Source: existing.Source, RefID: existing.RefID, Idempotent: true, ExpiresAt: &exp}, nil
	}

	var grantRef uuid.UUID
	var exp time.Time
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		var code model.PromoCode
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("code_hash = ?", promoCodeHash(rawCode)).First(&code).Error; err != nil {
			return ErrPromoCodeInvalid
		}
		if !code.IsActive || code.UsedCount >= code.MaxUses || (code.ExpiresAt != nil && !code.ExpiresAt.After(now)) || !promoServiceMatches(code.ServiceType, "paper_download") {
			return ErrPromoCodeInvalid
		}

		var userUses int64
		if err := tx.WithContext(ctx).Model(&model.PromoCodeGrant{}).
			Where("promo_code_id = ? AND user_id = ?", code.ID, userID).Count(&userUses).Error; err != nil {
			return err
		}
		if userUses >= int64(code.PerUserLimit) {
			return ErrPromoCodeLimit
		}

		paperID := job.PaperID
		promoGrant := model.PromoCodeGrant{
			ID:          uuid.New(),
			PromoCodeID: code.ID,
			UserID:      userID,
			ServiceType: code.ServiceType,
			Status:      model.PromoGrantConsumed,
			PaperID:     &paperID,
			ExpiresAt:   code.ExpiresAt,
			CreatedAt:   now,
			ConsumedAt:  &now,
		}
		if err := tx.WithContext(ctx).Create(&promoGrant).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&code).UpdateColumn("used_count", gorm.Expr("used_count + 1")).Error; err != nil {
			return err
		}
		grantRef = promoGrant.ID
		exp = now.Add(model.DownloadGrantTTL)
		return g.grantInTxWithTime(ctx, tx, job, model.DownloadSourcePromo, &grantRef, now, exp)
	})
	if err != nil {
		return DownloadAccessResult{}, err
	}
	return DownloadAccessResult{
		Granted:   true,
		Source:    model.DownloadSourcePromo,
		RefID:     &grantRef,
		ExpiresAt: &exp,
	}, nil
}

func parseSettingFloat(raw interface{}) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case float32:
		f := float64(v)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

// paymentSettings 读取 system_settings 里的支付策略。
func (g *DownloadAccessGuard) paymentSettings(ctx context.Context) (map[string]interface{}, error) {
	var setting model.SystemSetting
	if err := g.db.WithContext(ctx).Where("key = ?", SettingPaymentConfig).First(&setting).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return map[string]interface{}{}, nil
		}
		return nil, err
	}
	settings := map[string]interface{}{}
	if err := jsonUnmarshalFeatures(setting.Value, &settings); err != nil {
		return map[string]interface{}{}, nil
	}
	return settings, nil
}

// FreeDownloadLimit 读取后台配置的免费下载次数上限（展示用）。
func (g *DownloadAccessGuard) FreeDownloadLimit(ctx context.Context) int {
	var setting model.SystemSetting
	if err := g.db.WithContext(ctx).Where("key = ?", SettingFreeDownloadLimit).First(&setting).Error; err != nil {
		return 0
	}
	return intFromSettingValue(setting.Value)
}

// AuthorizeWithPromoGrant 在下载环节核销卡密授权（同事务回滚保护）。
// 卡密此前只支持 check_and_fix；下载场景需要 paper_download 类型。
func (g *DownloadAccessGuard) AuthorizeWithPromoGrant(ctx context.Context, jobID, userID, grantID uuid.UUID) (DownloadAccessResult, error) {
	if g == nil || g.db == nil {
		return DownloadAccessResult{}, fmt.Errorf("download access guard is not ready")
	}
	var grantRef uuid.UUID
	var exp time.Time
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var grant model.PromoCodeGrant
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ? AND status = ?", grantID, userID, model.PromoGrantAvailable).
			First(&grant).Error; err != nil {
			return ErrPromoGrantInvalid
		}
		if grant.ExpiresAt != nil && !grant.ExpiresAt.After(time.Now()) {
			return ErrPromoGrantInvalid
		}

		var job model.PaperWorkflowJob
		if err := tx.WithContext(ctx).Select("id", "paper_id", "user_id").
			First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
			return err
		}

		now := time.Now()
		consume := tx.WithContext(ctx).Model(&model.PromoCodeGrant{}).
			Where("id = ? AND status = ?", grant.ID, model.PromoGrantAvailable).
			Updates(map[string]interface{}{"paper_id": job.PaperID, "status": model.PromoGrantConsumed, "consumed_at": now})
		if consume.Error != nil {
			return consume.Error
		}
		if consume.RowsAffected != 1 {
			return ErrPromoGrantInvalid
		}
		grantRef = grant.ID
		exp = now.Add(model.DownloadGrantTTL)
		return g.grantInTxWithTime(ctx, tx, job, model.DownloadSourcePromo, &grantRef, now, exp)
	})
	if err != nil {
		return DownloadAccessResult{}, err
	}
	return DownloadAccessResult{Granted: true, Source: model.DownloadSourcePromo, RefID: &grantRef, ExpiresAt: &exp}, nil
}

// 小工具：避免为此单独引 json 包到多处。
func jsonUnmarshalFeatures(raw string, target interface{}) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("empty json")
	}
	return json.Unmarshal([]byte(trimmed), target)
}

// AdminReissueGrant 供管理员处理异常订单申诉时重新签发 30 分钟下载权限。
// 会校验任务是否已产生可交付修正稿；若尚未勾选确认，则自动标记为已确认避免用户回来卡在 job_not_confirmed。
func (g *DownloadAccessGuard) AdminReissueGrant(ctx context.Context, jobID, userID uuid.UUID, orderID *uuid.UUID) (time.Time, error) {
	if g == nil || g.db == nil {
		return time.Time{}, fmt.Errorf("download access guard is not ready")
	}
	var job model.PaperWorkflowJob
	if err := g.db.WithContext(ctx).Select("id", "paper_id", "user_id", "status", "stage", "download_path", "confirmed").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return time.Time{}, err
	}
	if !WorkflowJobHasDeliverableArtifact(job.Status, job.Stage, job.DownloadPath) {
		return time.Time{}, errors.New("任务尚未生成可交付的修正稿，无法补发下载权限")
	}
	if !job.Confirmed {
		if err := g.db.WithContext(ctx).Model(&model.PaperWorkflowJob{}).
			Where("id = ? AND user_id = ?", job.ID, userID).
			Update("confirmed", true).Error; err != nil {
			return time.Time{}, err
		}
	}
	return g.grant(ctx, job, model.DownloadSourceOrder, orderID)
}

// AdminResetOrderForReupload 重置已支付订单的使用状态与绑定论文，允许用户在文件超期清理后重新上传论文并免费解锁一次。
func (g *DownloadAccessGuard) AdminResetOrderForReupload(ctx context.Context, orderID, userID uuid.UUID) error {
	if g == nil || g.db == nil {
		return fmt.Errorf("download access guard is not ready")
	}
	if orderID == uuid.Nil || userID == uuid.Nil {
		return errors.New("无效的订单或用户 ID")
	}
	return g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ?", orderID, userID).
			First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOrderNotFound
			}
			return err
		}
		if order.PaymentStatus != "paid" {
			return errors.New("仅已支付订单支持重置重传权益")
		}
		if err := tx.WithContext(ctx).Model(&model.Order{}).
			Where("id = ?", order.ID).
			Updates(map[string]interface{}{
				"used_at":    nil,
				"paper_id":   nil,
				"updated_at": time.Now(),
			}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&model.DownloadGrant{}) {
			if err := tx.WithContext(ctx).
				Where("ref_id = ? AND source = ?", order.ID, model.DownloadSourceOrder).
				Delete(&model.DownloadGrant{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// UserCanAccessAdmin 判断用户是否具备后台 /admin 准入资格：
// 1) 主角色或绑定角色为 admin / super_admin；
// 2) 或者其任意绑定角色已分配后台菜单（role_menus）；
// 3) 或者拥有任意 RBAC 权限（role_permissions / user_permissions）。
func UserCanAccessAdmin(ctx context.Context, db *gorm.DB, userID uuid.UUID, primaryRole string) bool {
	if UserHasAdminRole(ctx, db, userID, primaryRole) {
		return true
	}
	if db == nil || userID == uuid.Nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var roleIDs []uuid.UUID
	if db.Migrator().HasTable("user_roles") {
		if err := db.WithContext(ctx).Table("user_roles").
			Where("user_id = ?", userID).
			Pluck("role_id", &roleIDs).Error; err != nil {
			log.Printf("[RBAC] query user_roles failed user=%s err=%v", userID, err)
		}
	}

	if len(roleIDs) > 0 && db.Migrator().HasTable("role_menus") {
		var menuCount int64
		if err := db.WithContext(ctx).Table("role_menus").
			Where("role_id IN ?", roleIDs).
			Count(&menuCount).Error; err == nil && menuCount > 0 {
			return true
		}
	}

	if len(roleIDs) > 0 && db.Migrator().HasTable("role_permissions") {
		var rpCount int64
		if err := db.WithContext(ctx).Table("role_permissions").
			Where("role_id IN ?", roleIDs).
			Count(&rpCount).Error; err == nil && rpCount > 0 {
			return true
		}
	}

	if db.Migrator().HasTable("user_permissions") {
		var upCount int64
		if err := db.WithContext(ctx).Table("user_permissions").
			Where("user_id = ?", userID).
			Count(&upCount).Error; err == nil && upCount > 0 {
			return true
		}
	}

	return false
}

// IsAdminRole 统一判定角色字符串是否属于管理员（admin / super_admin，大小写与空白不敏感）。
func IsAdminRole(role string) bool {
	trimmed := strings.TrimSpace(role)
	return strings.EqualFold(trimmed, "admin") || strings.EqualFold(trimmed, "super_admin")
}

// UserHasAdminRole 联合判定用户主角色与 RBAC user_roles 绑定角色是否包含管理员角色。
func UserHasAdminRole(ctx context.Context, db *gorm.DB, userID uuid.UUID, primaryRole string) bool {
	if IsAdminRole(primaryRole) {
		return true
	}
	if db == nil || userID == uuid.Nil {
		return false
	}
	if !db.Migrator().HasTable("user_roles") || !db.Migrator().HasTable("roles") {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var codes []string
	if err := db.WithContext(ctx).Table("roles").
		Select("roles.code").
		Joins("JOIN user_roles ON user_roles.role_id = roles.id").
		Where("user_roles.user_id = ?", userID).
		Pluck("roles.code", &codes).Error; err != nil {
		return false
	}
	for _, code := range codes {
		if IsAdminRole(code) {
			return true
		}
	}
	return false
}

func intFromSettingValue(raw string) int {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0
	}
	// 配置值可能是 "5" 也可能是带引号的 "\"5\""
	value = strings.Trim(value, "\"")
	parsed := 0
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return 0
		}
		parsed = parsed*10 + int(ch-'0')
	}
	return parsed
}