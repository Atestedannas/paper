package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrPromoCodeInvalid  = errors.New("卡密无效、已过期或次数已用完")
	ErrPromoCodeLimit    = errors.New("该用户已达到此卡密的使用次数限制")
	ErrPromoGrantInvalid = errors.New("体验授权无效或已使用")
)

type GeneratePromoCodesInput struct {
	CampaignName string
	CustomCode   string
	CodeKind     string
	QuotaAmount  int
	Quantity     int
	ServiceType  string
	MaxUses      int
	PerUserLimit int
	ExpiresAt    *time.Time
}

type PromoCodeService struct{ db *gorm.DB }

func NewPromoCodeService(db *gorm.DB) *PromoCodeService { return &PromoCodeService{db: db} }

func normalizeCustomPromoCode(raw string) (string, error) {
	trimmed := strings.ToUpper(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", nil
	}
	var b strings.Builder
	prevDash := false
	for _, r := range trimmed {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		default:
			return "", errors.New("自定义卡密口令仅支持字母、数字和连字符 (-)")
		}
	}
	display := strings.Trim(b.String(), "-")
	compact := strings.ReplaceAll(display, "-", "")
	if len(compact) < 4 || len(display) > 32 {
		return "", errors.New("自定义卡密口令需为 4 至 32 位字母或数字组合")
	}
	return display, nil
}

func (s *PromoCodeService) Generate(ctx context.Context, adminID uuid.UUID, input GeneratePromoCodesInput) ([]model.PromoCode, []string, error) {
	input.CampaignName = strings.TrimSpace(input.CampaignName)
	input.CodeKind = strings.TrimSpace(input.CodeKind)
	if input.CodeKind == "" {
		if strings.TrimSpace(input.ServiceType) == model.PromoCodeKindQuotaPack {
			input.CodeKind = model.PromoCodeKindQuotaPack
		} else {
			input.CodeKind = model.PromoCodeKindSingleGrant
		}
	}
	if input.CodeKind != model.PromoCodeKindSingleGrant && input.CodeKind != model.PromoCodeKindQuotaPack {
		return nil, nil, errors.New("不支持的卡密类型")
	}
	if input.CodeKind == model.PromoCodeKindQuotaPack {
		input.ServiceType = model.PromoCodeKindQuotaPack
		if input.QuotaAmount < 1 || input.QuotaAmount > 10000 {
			return nil, nil, errors.New("次数充值卡密的单卡面值需在 1 至 10000 之间")
		}
	} else {
		input.QuotaAmount = 0
		if strings.TrimSpace(input.ServiceType) == "" {
			input.ServiceType = "paper_download"
		}
	}
	customDisplay, err := normalizeCustomPromoCode(input.CustomCode)
	if err != nil {
		return nil, nil, err
	}
	if customDisplay != "" {
		input.Quantity = 1
	}
	if input.CampaignName == "" || input.Quantity < 1 || input.Quantity > 500 || input.MaxUses < 1 || input.PerUserLimit < 1 || !validPromoService(input.ServiceType) {
		return nil, nil, errors.New("卡密生成参数不正确")
	}
	if input.ExpiresAt != nil && !input.ExpiresAt.After(time.Now()) {
		return nil, nil, errors.New("过期时间必须晚于当前时间")
	}

	codes := make([]model.PromoCode, 0, input.Quantity)
	plain := make([]string, 0, input.Quantity)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if customDisplay != "" {
			hash := promoCodeHash(customDisplay)
			var count int64
			if err := tx.Model(&model.PromoCode{}).Where("code_hash = ?", hash).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return errors.New("该卡密口令已存在，请更换其他口令")
			}
			code := model.PromoCode{
				ID: uuid.New(), CampaignName: input.CampaignName, CodeHash: hash,
				CodeMask: customDisplay, CodeKind: input.CodeKind, QuotaAmount: input.QuotaAmount,
				ServiceType: input.ServiceType, MaxUses: input.MaxUses,
				PerUserLimit: input.PerUserLimit, ExpiresAt: input.ExpiresAt, IsActive: true, CreatedBy: adminID,
			}
			if err := tx.Create(&code).Error; err != nil {
				return err
			}
			codes = append(codes, code)
			plain = append(plain, customDisplay)
			return nil
		}

		for i := 0; i < input.Quantity; i++ {
			value, err := generatePromoCode()
			if err != nil {
				return err
			}
			code := model.PromoCode{
				ID: uuid.New(), CampaignName: input.CampaignName, CodeHash: promoCodeHash(value),
				CodeMask: maskPromoCode(value), CodeKind: input.CodeKind, QuotaAmount: input.QuotaAmount,
				ServiceType: input.ServiceType, MaxUses: input.MaxUses,
				PerUserLimit: input.PerUserLimit, ExpiresAt: input.ExpiresAt, IsActive: true, CreatedBy: adminID,
			}
			if err := tx.Create(&code).Error; err != nil {
				return err
			}
			codes = append(codes, code)
			plain = append(plain, value)
		}
		return nil
	})
	return codes, plain, err
}

// RedeemQuotaCodeResult 描述兑换次数充值卡密的结果。
type RedeemQuotaCodeResult struct {
	GrantID       uuid.UUID  `json:"grant_id"`
	CodeMask      string     `json:"code_mask"`
	QuotaAdded    int        `json:"quota_added"`
	PaperQuota    int        `json:"paper_quota"`
	RemainingUses int        `json:"remaining_uses"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
}

// LookupCodeKind 探测卡密属于单次推广码还是次数充值卡密（不消耗次数）。
func (s *PromoCodeService) LookupCodeKind(ctx context.Context, rawCode string) (string, bool) {
	if strings.TrimSpace(rawCode) == "" {
		return "", false
	}
	var code model.PromoCode
	if err := s.db.WithContext(ctx).Select("code_kind", "service_type").Where("code_hash = ?", promoCodeHash(rawCode)).First(&code).Error; err != nil {
		return "", false
	}
	if code.CodeKind == model.PromoCodeKindQuotaPack || code.ServiceType == model.PromoCodeKindQuotaPack {
		return model.PromoCodeKindQuotaPack, true
	}
	return model.PromoCodeKindSingleGrant, true
}

// RedeemQuotaCode 在单事务内核销次数充值卡密并将面值充入用户永久次数余额。
func (s *PromoCodeService) RedeemQuotaCode(ctx context.Context, userID uuid.UUID, rawCode string) (*RedeemQuotaCodeResult, error) {
	if userID == uuid.Nil || strings.TrimSpace(rawCode) == "" {
		return nil, ErrPromoCodeInvalid
	}
	var result RedeemQuotaCodeResult
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var code model.PromoCode
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("code_hash = ?", promoCodeHash(rawCode)).First(&code).Error; err != nil {
			return ErrPromoCodeInvalid
		}
		if code.CodeKind != model.PromoCodeKindQuotaPack && code.ServiceType != model.PromoCodeKindQuotaPack {
			return errors.New("该卡密为单篇体验卡密，请在单篇论文下载弹窗中使用")
		}
		if !code.IsActive || code.UsedCount >= code.MaxUses || (code.ExpiresAt != nil && !code.ExpiresAt.After(time.Now())) || code.QuotaAmount <= 0 {
			return ErrPromoCodeInvalid
		}
		var userUses int64
		if err := tx.Model(&model.PromoCodeGrant{}).Where("promo_code_id = ? AND user_id = ?", code.ID, userID).Count(&userUses).Error; err != nil {
			return err
		}
		if userUses >= int64(code.PerUserLimit) {
			return ErrPromoCodeLimit
		}

		now := time.Now()
		grant := model.PromoCodeGrant{
			ID:          uuid.New(),
			PromoCodeID: code.ID,
			UserID:      userID,
			ServiceType: model.PromoCodeKindQuotaPack,
			Status:      model.PromoGrantConsumed,
			ExpiresAt:   code.ExpiresAt,
			ConsumedAt:  &now,
		}
		if err := tx.Create(&grant).Error; err != nil {
			return err
		}
		if err := tx.Model(&code).UpdateColumn("used_count", gorm.Expr("used_count + 1")).Error; err != nil {
			return err
		}

		gid := grant.ID
		newBalance, err := adjustQuotaInTx(
			ctx, tx, userID, code.QuotaAmount,
			model.QuotaChangePromoRedeem, "promo_code", &gid,
			fmt.Sprintf("兑换充值卡密 %s (+%d次)", code.CodeMask, code.QuotaAmount),
			nil,
		)
		if err != nil {
			return err
		}
		result = RedeemQuotaCodeResult{
			GrantID:       grant.ID,
			CodeMask:      code.CodeMask,
			QuotaAdded:    code.QuotaAmount,
			PaperQuota:    newBalance,
			RemainingUses: code.MaxUses - code.UsedCount - 1,
			ExpiresAt:     code.ExpiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *PromoCodeService) Redeem(ctx context.Context, userID uuid.UUID, rawCode, serviceType string) (*model.PromoCodeGrant, int, error) {
	if userID == uuid.Nil || !validPromoService(serviceType) {
		return nil, 0, ErrPromoCodeInvalid
	}
	var grant model.PromoCodeGrant
	remaining := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var code model.PromoCode
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("code_hash = ?", promoCodeHash(rawCode)).First(&code).Error; err != nil {
			return ErrPromoCodeInvalid
		}
		if !code.IsActive || code.UsedCount >= code.MaxUses || (code.ExpiresAt != nil && !code.ExpiresAt.After(time.Now())) || !promoServiceMatches(code.ServiceType, serviceType) {
			return ErrPromoCodeInvalid
		}

		// Repeated clicks return the existing unconsumed grant without spending another use.
		if err := tx.Where("promo_code_id = ? AND user_id = ? AND service_type = ? AND status = ?", code.ID, userID, serviceType, model.PromoGrantAvailable).
			Order("created_at DESC").First(&grant).Error; err == nil {
			remaining = code.MaxUses - code.UsedCount
			return nil
		}

		var userUses int64
		if err := tx.Model(&model.PromoCodeGrant{}).Where("promo_code_id = ? AND user_id = ?", code.ID, userID).Count(&userUses).Error; err != nil {
			return err
		}
		if userUses >= int64(code.PerUserLimit) {
			return ErrPromoCodeLimit
		}

		grant = model.PromoCodeGrant{
			ID: uuid.New(), PromoCodeID: code.ID, UserID: userID, ServiceType: serviceType,
			Status: model.PromoGrantAvailable, ExpiresAt: code.ExpiresAt,
		}
		if err := tx.Create(&grant).Error; err != nil {
			return err
		}
		if err := tx.Model(&code).UpdateColumn("used_count", gorm.Expr("used_count + 1")).Error; err != nil {
			return err
		}
		remaining = code.MaxUses - code.UsedCount - 1
		return nil
	})
	return &grant, remaining, err
}

func (s *PromoCodeService) ValidateGrant(ctx context.Context, grantID, userID uuid.UUID, serviceType string) (*model.PromoCodeGrant, error) {
	var grant model.PromoCodeGrant
	err := s.db.WithContext(ctx).Where("id = ? AND user_id = ? AND service_type = ? AND status = ?", grantID, userID, serviceType, model.PromoGrantAvailable).First(&grant).Error
	if err != nil || (grant.ExpiresAt != nil && !grant.ExpiresAt.After(time.Now())) {
		return nil, ErrPromoGrantInvalid
	}
	return &grant, nil
}

func (s *PromoCodeService) BindGrant(ctx context.Context, grantID, userID, paperID uuid.UUID) error {
	now := time.Now()
	result := s.db.WithContext(ctx).Model(&model.PromoCodeGrant{}).
		Where("id = ? AND user_id = ? AND status = ?", grantID, userID, model.PromoGrantAvailable).
		Updates(map[string]interface{}{"paper_id": paperID, "status": model.PromoGrantConsumed, "consumed_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrPromoGrantInvalid
	}
	return nil
}

func (s *PromoCodeService) List(ctx context.Context, page, pageSize int, query string) ([]model.PromoCode, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	db := s.db.WithContext(ctx).Model(&model.PromoCode{})
	if query = strings.TrimSpace(query); query != "" {
		if cond, args := database.BuildMultiColSearch(s.db, []string{"campaign_name", "code_mask"}, query); cond != "" {
			db = db.Where(cond, args...)
		}
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var codes []model.PromoCode
	err := db.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&codes).Error
	return codes, total, err
}

func (s *PromoCodeService) SetActive(ctx context.Context, id uuid.UUID, active bool) error {
	return s.db.WithContext(ctx).Model(&model.PromoCode{}).Where("id = ?", id).Update("is_active", active).Error
}

func (s *PromoCodeService) ListGrants(ctx context.Context, codeID uuid.UUID) ([]model.PromoCodeGrant, error) {
	var grants []model.PromoCodeGrant
	err := s.db.WithContext(ctx).Preload("User").Where("promo_code_id = ?", codeID).Order("created_at DESC").Find(&grants).Error
	return grants, err
}

// validPromoService 卡密可用于哪些服务。
//
// check_and_fix：一次完整的检查+修正（宣传用）
// paper_download：仅解锁下载（宣传/补偿用）
//
// 两种卡密共用同一张表，靠 service_type 区分，避免开第二套核销逻辑。
func validPromoService(value string) bool {
	switch value {
	case "check_and_fix", "paper_download", model.PromoCodeKindQuotaPack:
		return true
	default:
		return false
	}
}

// promoServiceMatches 判定卡密权益是否覆盖当前业务；下载场景兼容历史 check_and_fix 卡密。
func promoServiceMatches(codeService, targetService string) bool {
	if codeService == targetService {
		return true
	}
	if targetService == "paper_download" && codeService == "check_and_fix" {
		return true
	}
	return false
}

func promoCodeHash(value string) string {
	normalized := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(value)))
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func generatePromoCode() (string, error) {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	parts := make([]string, 4)
	for part := range parts {
		chunk := make([]byte, 4)
		for i := range chunk {
			chunk[i] = alphabet[int(b[part*4+i])%len(alphabet)]
		}
		parts[part] = string(chunk)
	}
	return "LIYI-" + strings.Join(parts, "-"), nil
}

func maskPromoCode(value string) string {
	if len(value) < 9 {
		return value
	}
	return fmt.Sprintf("%s-****-%s", value[:4], value[len(value)-4:])
}
