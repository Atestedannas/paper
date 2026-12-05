package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	// Idempotent=true 表示这个 job 之前已授权过，本次没有产生任何扣费
	Idempotent bool
	// Price 未授权时的建议售价（元）
	Price float64
	// Reason 未授权的可读原因
	Reason string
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

	// ① 幂等：这个 job 已经授权过，直接放行且不产生任何扣费。
	var existing model.DownloadGrant
	if err := g.db.WithContext(ctx).
		Where("job_id = ? AND user_id = ?", jobID, userID).First(&existing).Error; err == nil {
		return DownloadAccessResult{Granted: true, Source: existing.Source, RefID: existing.RefID, Idempotent: true}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return DownloadAccessResult{}, err
	}

	price, serviceFree := g.downloadPrice(ctx)

	// ② 服务本身免费（后台把下载价格设为 0 / 开启免费）
	if serviceFree {
		if err := g.grant(ctx, job, model.DownloadSourceFreeService, nil); err != nil {
			return DownloadAccessResult{}, err
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceFreeService}, nil
	}

	var user model.User
	if err := g.db.WithContext(ctx).Select("id", "role", "is_free_user", "free_checks").
		First(&user, "id = ?", userID).Error; err != nil {
		return DownloadAccessResult{}, err
	}

	// ③ 管理员 / 后台指定的免费用户
	if user.IsFreeUser || UserHasAdminRole(ctx, g.db, userID, user.Role) {
		if err := g.grant(ctx, job, model.DownloadSourceAdmin, nil); err != nil {
			return DownloadAccessResult{}, err
		}
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceAdmin}, nil
	}

	// ④ 会员权益包含 paper_download
	if granted, err := g.tryMember(ctx, userID, job); err != nil {
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceMember}, nil
	}

	// ⑤ 免费额度（复用 user.free_checks，扣减与写入 grant 同事务原子执行）
	if granted, err := g.tryFreeQuota(ctx, userID, job); err != nil {
		if existingGrant, ok := g.lookupExistingGrant(ctx, job.ID, userID); ok {
			return DownloadAccessResult{Granted: true, Source: existingGrant.Source, RefID: existingGrant.RefID, Idempotent: true}, nil
		}
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceFreeQuota}, nil
	}

	// ⑥ 已支付的订单（check_and_fix 或 paper_download，未使用）
	if granted, refID, err := g.tryOrder(ctx, userID, job); err != nil {
		if existingGrant, ok := g.lookupExistingGrant(ctx, job.ID, userID); ok {
			return DownloadAccessResult{Granted: true, Source: existingGrant.Source, RefID: existingGrant.RefID, Idempotent: true}, nil
		}
		return DownloadAccessResult{}, err
	} else if granted {
		return DownloadAccessResult{Granted: true, Source: model.DownloadSourceOrder, RefID: refID}, nil
	}

	// ⑦ 全部不满足：返回售价，让前端展示支付入口
	return DownloadAccessResult{
		Granted: false,
		Price:   price,
		Reason:  "请完成支付、使用体验卡密，或消耗免费次数后下载",
	}, nil
}

func (g *DownloadAccessGuard) lookupExistingGrant(ctx context.Context, jobID, userID uuid.UUID) (model.DownloadGrant, bool) {
	var existing model.DownloadGrant
	if err := g.db.WithContext(ctx).
		Where("job_id = ? AND user_id = ?", jobID, userID).First(&existing).Error; err == nil {
		return existing, true
	}
	return model.DownloadGrant{}, false
}

// grant 写入授权凭证。重复写入由唯一索引兜底，视为成功。
func (g *DownloadAccessGuard) grant(ctx context.Context, job model.PaperWorkflowJob, source string, refID *uuid.UUID) error {
	record := model.DownloadGrant{
		ID:      uuid.New(),
		JobID:   job.ID,
		UserID:  job.UserID,
		PaperID: job.PaperID,
		Source:  source,
		RefID:   refID,
	}
	err := g.db.WithContext(ctx).Create(&record).Error
	if err == nil {
		return nil
	}
	// 并发重复下载：唯一索引冲突说明别的请求已经授权，等价于成功。
	if _, ok := g.lookupExistingGrant(ctx, job.ID, job.UserID); ok {
		return nil
	}
	return err
}

func (g *DownloadAccessGuard) grantInTx(ctx context.Context, tx *gorm.DB, job model.PaperWorkflowJob, source string, refID *uuid.UUID) error {
	record := model.DownloadGrant{
		ID:      uuid.New(),
		JobID:   job.ID,
		UserID:  job.UserID,
		PaperID: job.PaperID,
		Source:  source,
		RefID:   refID,
	}
	return tx.WithContext(ctx).Create(&record).Error
}

// tryMember 检查会员权益是否包含下载服务且未超次数（扣减与 grant 同事务）。
func (g *DownloadAccessGuard) tryMember(ctx context.Context, userID uuid.UUID, job model.PaperWorkflowJob) (bool, error) {
	granted := false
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
		if err := g.grantInTx(ctx, tx, job, model.DownloadSourceMember, nil); err != nil {
			return err
		}
		granted = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return granted, nil
}

// tryFreeQuota 消耗一次用户免费额度（复用 user.free_checks）。
// 扣减与 download_grants 写入在同一事务内，失败自动回滚。
func (g *DownloadAccessGuard) tryFreeQuota(ctx context.Context, userID uuid.UUID, job model.PaperWorkflowJob) (bool, error) {
	granted := false
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.WithContext(ctx).Model(&model.User{}).
			Where("id = ? AND free_checks > 0", userID).
			UpdateColumn("free_checks", gorm.Expr("free_checks - 1"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		if err := g.grantInTx(ctx, tx, job, model.DownloadSourceFreeQuota, nil); err != nil {
			return err
		}
		granted = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return granted, nil
}

// tryOrder 查找该用户已支付但尚未使用的订单。
// 订单认领与 download_grants 写入在同一事务内，失败自动回滚。
func (g *DownloadAccessGuard) tryOrder(ctx context.Context, userID uuid.UUID, job model.PaperWorkflowJob) (bool, *uuid.UUID, error) {
	var claimedOrderID *uuid.UUID
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var orders []model.Order
		if err := tx.WithContext(ctx).
			Where("user_id = ? AND payment_status = ? AND used_at IS NULL", userID, "paid").
			Order("created_at ASC").Find(&orders).Error; err != nil {
			return err
		}
		for _, order := range orders {
			if order.ServiceType != "" && order.ServiceType != "check_and_fix" && order.ServiceType != "paper_download" {
				continue
			}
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
			if err := g.grantInTx(ctx, tx, job, model.DownloadSourceOrder, &orderID); err != nil {
				return err
			}
			claimedOrderID = &orderID
			return nil
		}
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	if claimedOrderID != nil {
		return true, claimedOrderID, nil
	}
	return false, nil, nil
}

// downloadPrice 只从 system_settings 读取下载价格，消除多套价格源。
// 返回 (价格, 是否整体免费)。
func (g *DownloadAccessGuard) downloadPrice(ctx context.Context) (float64, bool) {
	settings, err := g.paymentSettings(ctx)
	if err != nil {
		return 0, false
	}
	if isCheckFree, ok := settings["is_check_free"].(bool); ok && isCheckFree {
		return 0, true
	}
	price, ok := parseSettingFloat(settings["paper_download"])
	if !ok {
		return 0, false
	}
	return price, price <= 0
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
		return g.grantInTx(ctx, tx, job, model.DownloadSourcePromo, &grantRef)
	})
	if err != nil {
		return DownloadAccessResult{}, err
	}
	return DownloadAccessResult{Granted: true, Source: model.DownloadSourcePromo, RefID: &grantRef}, nil
}

// 小工具：避免为此单独引 json 包到多处。
func jsonUnmarshalFeatures(raw string, target interface{}) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("empty json")
	}
	return json.Unmarshal([]byte(trimmed), target)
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