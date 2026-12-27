package service

import (
	"context"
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

const (
	// SettingBatchMaxFiles 单批允许上传的最大论文篇数（系统配置键）。
	SettingBatchMaxFiles    = "batch_max_files"
	DefaultBatchMaxFiles    = 20
	MinAllowedBatchMaxFiles = 1
	MaxAllowedBatchMaxFiles = 100

	// OrderServiceQuotaPackage 次卡包订单服务类型。
	OrderServiceQuotaPackage = "quota_package"
)

var (
	ErrInsufficientQuota   = errors.New("账户次数余额不足，请先购买次卡包或兑换充值卡密")
	ErrQuotaPackageInvalid = errors.New("次卡包不存在或已下架")
)

type QuotaPackageInput struct {
	Name        string  `json:"name"`
	QuotaCount  int     `json:"quota_count"`
	Price       float64 `json:"price"`
	Description string  `json:"description"`
	IsActive    bool    `json:"is_active"`
	SortOrder   int     `json:"sort_order"`
}

// QuotaService 管理用户永久次数余额、变动流水、次卡包套餐与次卡包订单幂等入账。
type QuotaService struct {
	db *gorm.DB
}

func NewQuotaService(db *gorm.DB) *QuotaService {
	if db == nil {
		db = database.DB
	}
	return &QuotaService{db: db}
}

func (s *QuotaService) GetUserQuota(ctx context.Context, userID uuid.UUID) (int, error) {
	if s.db == nil || userID == uuid.Nil {
		return 0, errors.New("invalid user")
	}
	var user model.User
	if err := s.db.WithContext(ctx).Select("paper_quota").First(&user, "id = ?", userID).Error; err != nil {
		return 0, err
	}
	if user.PaperQuota < 0 {
		return 0, nil
	}
	return user.PaperQuota, nil
}

func (s *QuotaService) GetBatchMaxFiles(ctx context.Context) int {
	if s.db == nil {
		return DefaultBatchMaxFiles
	}
	var setting model.SystemSetting
	if err := s.db.WithContext(ctx).Where("key = ?", SettingBatchMaxFiles).First(&setting).Error; err != nil {
		return DefaultBatchMaxFiles
	}
	val, err := strconv.Atoi(strings.TrimSpace(setting.Value))
	if err != nil || val < MinAllowedBatchMaxFiles {
		return DefaultBatchMaxFiles
	}
	if val > MaxAllowedBatchMaxFiles {
		return MaxAllowedBatchMaxFiles
	}
	return val
}

func (s *QuotaService) SetBatchMaxFiles(ctx context.Context, maxFiles int) error {
	if maxFiles < MinAllowedBatchMaxFiles || maxFiles > MaxAllowedBatchMaxFiles {
		return fmt.Errorf("单批最大上传篇数需在 %d 至 %d 之间", MinAllowedBatchMaxFiles, MaxAllowedBatchMaxFiles)
	}
	valStr := strconv.Itoa(maxFiles)
	var existing model.SystemSetting
	err := s.db.WithContext(ctx).Where("key = ?", SettingBatchMaxFiles).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(&model.SystemSetting{
			Key:         SettingBatchMaxFiles,
			Value:       valStr,
			Description: "批量排版单次允许上传的最大论文篇数",
			IsSecret:    false,
		}).Error
	}
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&existing).Updates(map[string]interface{}{
		"value":      valStr,
		"updated_at": time.Now(),
	}).Error
}

func (s *QuotaService) ListActivePackages(ctx context.Context) ([]model.QuotaPackage, error) {
	var pkgs []model.QuotaPackage
	err := s.db.WithContext(ctx).
		Where("is_active = ?", true).
		Order("sort_order ASC, quota_count ASC, created_at ASC").
		Find(&pkgs).Error
	return pkgs, err
}

func (s *QuotaService) ListAllPackages(ctx context.Context) ([]model.QuotaPackage, error) {
	var pkgs []model.QuotaPackage
	err := s.db.WithContext(ctx).
		Order("sort_order ASC, quota_count ASC, created_at ASC").
		Find(&pkgs).Error
	return pkgs, err
}

func validateQuotaPackageInput(input QuotaPackageInput) (QuotaPackageInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	if input.Name == "" {
		return input, errors.New("套餐名称不能为空")
	}
	if input.QuotaCount < 1 || input.QuotaCount > 100000 {
		return input, errors.New("包含次数需在 1 至 100000 之间")
	}
	if input.Price < 0.01 || input.Price > 999999 {
		return input, errors.New("售价需大于 0 元")
	}
	input.Price = math.Round(input.Price*100) / 100
	return input, nil
}

func (s *QuotaService) CreatePackage(ctx context.Context, input QuotaPackageInput) (*model.QuotaPackage, error) {
	clean, err := validateQuotaPackageInput(input)
	if err != nil {
		return nil, err
	}
	pkg := &model.QuotaPackage{
		ID:          uuid.New(),
		Name:        clean.Name,
		QuotaCount:  clean.QuotaCount,
		Price:       clean.Price,
		Description: clean.Description,
		IsActive:    clean.IsActive,
		SortOrder:   clean.SortOrder,
	}
	if err := s.db.WithContext(ctx).Create(pkg).Error; err != nil {
		return nil, err
	}
	return pkg, nil
}

func (s *QuotaService) UpdatePackage(ctx context.Context, id uuid.UUID, input QuotaPackageInput) (*model.QuotaPackage, error) {
	clean, err := validateQuotaPackageInput(input)
	if err != nil {
		return nil, err
	}
	var pkg model.QuotaPackage
	if err := s.db.WithContext(ctx).First(&pkg, "id = ?", id).Error; err != nil {
		return nil, errors.New("次卡包不存在")
	}
	updates := map[string]interface{}{
		"name":        clean.Name,
		"quota_count": clean.QuotaCount,
		"price":       clean.Price,
		"description": clean.Description,
		"is_active":   clean.IsActive,
		"sort_order":  clean.SortOrder,
		"updated_at":  time.Now(),
	}
	if err := s.db.WithContext(ctx).Model(&pkg).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).First(&pkg, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &pkg, nil
}

func (s *QuotaService) DeletePackage(ctx context.Context, id uuid.UUID) error {
	res := s.db.WithContext(ctx).Delete(&model.QuotaPackage{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("次卡包不存在")
	}
	return nil
}

func (s *QuotaService) ListUserLedger(ctx context.Context, userID uuid.UUID, page, pageSize int) ([]model.UserQuotaLedger, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	db := s.db.WithContext(ctx).Model(&model.UserQuotaLedger{}).Where("user_id = ?", userID)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.UserQuotaLedger
	err := db.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error
	return items, total, err
}

// adjustQuotaInTx 在给定事务内原子调整用户余额并写入流水，确保余额绝不为负。
func adjustQuotaInTx(ctx context.Context, tx *gorm.DB, userID uuid.UUID, delta int, changeType, refType string, refID *uuid.UUID, remark string, operatorID *uuid.UUID) (int, error) {
	if userID == uuid.Nil {
		return 0, errors.New("无效用户 ID")
	}
	if delta == 0 {
		return 0, errors.New("次数变动不能为 0")
	}
	if delta > 0 {
		res := tx.WithContext(ctx).Model(&model.User{}).
			Where("id = ?", userID).
			UpdateColumn("paper_quota", gorm.Expr("paper_quota + ?", delta))
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected != 1 {
			return 0, errors.New("用户不存在")
		}
	} else {
		need := -delta
		res := tx.WithContext(ctx).Model(&model.User{}).
			Where("id = ? AND paper_quota >= ?", userID, need).
			UpdateColumn("paper_quota", gorm.Expr("paper_quota - ?", need))
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected != 1 {
			var exists int64
			if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Count(&exists).Error; err != nil {
				return 0, err
			}
			if exists == 0 {
				return 0, errors.New("用户不存在")
			}
			return 0, ErrInsufficientQuota
		}
	}

	var user model.User
	if err := tx.WithContext(ctx).Select("paper_quota").First(&user, "id = ?", userID).Error; err != nil {
		return 0, err
	}
	ledger := &model.UserQuotaLedger{
		ID:           uuid.New(),
		UserID:       userID,
		Delta:        delta,
		BalanceAfter: user.PaperQuota,
		ChangeType:   changeType,
		RefType:      refType,
		RefID:        refID,
		Remark:       strings.TrimSpace(remark),
		OperatorID:   operatorID,
		CreatedAt:    time.Now(),
	}
	if err := tx.WithContext(ctx).Create(ledger).Error; err != nil {
		return 0, err
	}
	return user.PaperQuota, nil
}

func (s *QuotaService) CreditQuota(ctx context.Context, userID uuid.UUID, amount int, changeType, refType string, refID *uuid.UUID, remark string, operatorID *uuid.UUID) (int, error) {
	if amount <= 0 {
		return 0, errors.New("增加次数必须大于 0")
	}
	var balance int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		balance, txErr = adjustQuotaInTx(ctx, tx, userID, amount, changeType, refType, refID, remark, operatorID)
		return txErr
	})
	return balance, err
}

func (s *QuotaService) ReserveQuota(ctx context.Context, userID uuid.UUID, amount int, refType string, refID *uuid.UUID, remark string) (int, error) {
	if amount <= 0 {
		return 0, errors.New("扣减次数必须大于 0")
	}
	var balance int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		balance, txErr = adjustQuotaInTx(ctx, tx, userID, -amount, model.QuotaChangeBatchReserve, refType, refID, remark, nil)
		return txErr
	})
	return balance, err
}

func (s *QuotaService) RefundQuota(ctx context.Context, userID uuid.UUID, amount int, refType string, refID *uuid.UUID, remark string) (int, error) {
	if amount <= 0 {
		return 0, errors.New("退回次数必须大于 0")
	}
	var balance int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		balance, txErr = adjustQuotaInTx(ctx, tx, userID, amount, model.QuotaChangeBatchRefund, refType, refID, remark, nil)
		return txErr
	})
	return balance, err
}

func (s *QuotaService) AdminAdjustQuota(ctx context.Context, targetUserID, adminID uuid.UUID, delta int, remark string) (int, error) {
	if delta == 0 {
		return 0, errors.New("调整次数不能为 0")
	}
	if strings.TrimSpace(remark) == "" {
		if delta > 0 {
			remark = "管理员手动增加次数"
		} else {
			remark = "管理员手动扣减次数"
		}
	}
	var balance int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		balance, txErr = adjustQuotaInTx(ctx, tx, targetUserID, delta, model.QuotaChangeAdminAdjust, "admin", &adminID, remark, &adminID)
		return txErr
	})
	return balance, err
}

// CreateQuotaPackageOrder 创建次卡包购买订单，复用现有 Order + 支付渠道链路。
func (s *QuotaService) CreateQuotaPackageOrder(ctx context.Context, userID, packageID uuid.UUID, paymentMethod string) (*model.Order, *model.QuotaPackage, error) {
	method := strings.ToLower(strings.TrimSpace(paymentMethod))
	if method == "" {
		method = "alipay"
	}
	if method != "alipay" && method != "wechat" {
		return nil, nil, errors.New("不支持的支付方式")
	}

	var pkg model.QuotaPackage
	if err := s.db.WithContext(ctx).Where("id = ? AND is_active = ?", packageID, true).First(&pkg).Error; err != nil {
		return nil, nil, ErrQuotaPackageInvalid
	}

	pkgID := pkg.ID
	order := &model.Order{
		ID:             uuid.New(),
		UserID:         userID,
		QuotaPackageID: &pkgID,
		OrderNo:        generateQuotaOrderNo(),
		TotalAmount:    pkg.Price,
		PaymentMethod:  method,
		PaymentStatus:  "pending",
		OrderStatus:    "created",
		ServiceType:    OrderServiceQuotaPackage,
		ExpiredAt:      time.Now().Add(30 * time.Minute),
	}
	if err := s.db.WithContext(ctx).Create(order).Error; err != nil {
		return nil, nil, err
	}
	return order, &pkg, nil
}

func generateQuotaOrderNo() string {
	return fmt.Sprintf("QP%s%04d", time.Now().Format("20060102150405"), time.Now().UnixNano()%10000)
}

// CreditQuotaForPaidOrder 在单事务内幂等核销已支付次卡包订单并充入永久次数余额。
// 利用 used_at IS NULL 条件更新确保支付宝回调与前端主动查单并发触发时绝不会双重入账。
func (s *QuotaService) CreditQuotaForPaidOrder(ctx context.Context, orderID uuid.UUID) (bool, int, error) {
	if s.db == nil || orderID == uuid.Nil {
		return false, 0, errors.New("invalid order")
	}
	credited := false
	newBalance := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ?", orderID).Error; err != nil {
			return err
		}
		if order.ServiceType != OrderServiceQuotaPackage || order.PaymentStatus != "paid" {
			return nil
		}
		if order.UsedAt != nil {
			return nil
		}
		if order.QuotaPackageID == nil || *order.QuotaPackageID == uuid.Nil {
			return errors.New("次卡包订单缺少套餐关联")
		}
		var pkg model.QuotaPackage
		if err := tx.WithContext(ctx).First(&pkg, "id = ?", *order.QuotaPackageID).Error; err != nil {
			return fmt.Errorf("未找到次卡包套餐: %w", err)
		}
		now := time.Now()
		claim := tx.WithContext(ctx).Model(&model.Order{}).
			Where("id = ? AND service_type = ? AND payment_status = ? AND used_at IS NULL", order.ID, OrderServiceQuotaPackage, "paid").
			Updates(map[string]interface{}{"used_at": now, "updated_at": now})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			return nil
		}
		oid := order.ID
		bal, adjErr := adjustQuotaInTx(
			ctx, tx, order.UserID, pkg.QuotaCount,
			model.QuotaChangePackagePurchase, "order", &oid,
			fmt.Sprintf("购买次卡包「%s」(+%d次)", pkg.Name, pkg.QuotaCount),
			nil,
		)
		if adjErr != nil {
			return adjErr
		}
		credited = true
		newBalance = bal
		return nil
	})
	if err != nil {
		log.Printf("[QUOTA] credit order=%s failed: %v", orderID, err)
		return false, 0, err
	}
	if credited {
		log.Printf("[QUOTA] credited paid quota package order=%s new_balance=%d", orderID, newBalance)
	}
	return credited, newBalance, nil
}
