package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OrderService 订单服务接口
type OrderService interface {
	CreateOrder(userID, memberLevelID uuid.UUID, paymentMethod string) (*model.Order, error)
	CreatePaperCheckOrder(userID uuid.UUID, serviceType string, amount float64, paperID, templateID, paymentMethod string) (*model.Order, error)
	GetOrderByID(orderID uuid.UUID) (*model.Order, error)
	GetOrderByOrderNo(orderNo string) (*model.Order, error)
	GetOrdersByUserID(userID uuid.UUID, page, pageSize int) ([]model.Order, int64, error)
	GetAllOrders(page, pageSize int, statusFilter string) ([]model.Order, int64, error) // 管理员获取所有订单
	UpdateOrderStatus(orderID uuid.UUID, orderStatus, paymentStatus string) error
	GetOrderStatistics(userID uuid.UUID) (map[string]interface{}, error)
	GetOrderStatisticsForAdmin() (map[string]interface{}, error) // 管理员统计
	CancelOrder(orderID uuid.UUID) error
	GetExpiredOrders() ([]model.Order, error)
	DeleteOrder(orderID uuid.UUID) error
	BatchUpdateOrderStatus(orderIDs []uuid.UUID, orderStatus string) error
}

// orderService 订单服务实现
type orderService struct{}

// NewOrderService 创建订单服务实例
func NewOrderService() OrderService {
	return &orderService{}
}

// generateOrderNo 生成订单号
func generateOrderNo() string {
	return "ORD" + time.Now().UTC().Format("20060102150405") + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:12]
}

func ExpirePendingOrders() (int64, error) {
	result := database.DB.Model(&model.Order{}).
		Where("expired_at < ? AND order_status = ? AND payment_status = ?", time.Now(), "created", "pending").
		Updates(map[string]interface{}{
			"order_status":   "cancelled",
			"payment_status": "expired",
			"updated_at":     time.Now(),
		})
	return result.RowsAffected, result.Error
}

func StartOrderExpirationTask(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		runWithPanicRecovery("ORDER_EXPIRATION", func() {
			if _, err := ExpirePendingOrders(); err != nil {
				log.Printf("expire pending orders: %v", err)
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CreateOrder 创建订单（事务内锁用户行防并发双建同等级未过期 pending 订单）
func (s *orderService) CreateOrder(userID, memberLevelID uuid.UUID, paymentMethod string) (*model.Order, error) {
	// 获取会员等级
	memberService := NewMemberService()
	level, err := memberService.GetMemberLevelByID(memberLevelID)
	if err != nil {
		return nil, err
	}

	var resultOrder *model.Order
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		lockUserRowIfExists(tx, userID)

		var existing model.Order
		if err := tx.Preload("MemberLevel").Where(
			"user_id = ? AND member_level_id = ? AND order_status = ? AND payment_status = ? AND expired_at > ?",
			userID, memberLevelID, "created", "pending", time.Now(),
		).Order("created_at DESC").First(&existing).Error; err == nil {
			resultOrder = &existing
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		now := time.Now()
		order := &model.Order{
			UserID:        userID,
			MemberLevelID: memberLevelID,
			OrderNo:       generateOrderNo(),
			TotalAmount:   level.Price,
			PaymentMethod: paymentMethod,
			PaymentStatus: "pending",
			OrderStatus:   "created",
			ExpiredAt:     now.Add(30 * time.Minute), // 订单30分钟后过期
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		if err := tx.Preload("MemberLevel").First(order, order.ID).Error; err != nil {
			return err
		}
		resultOrder = order
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resultOrder, nil
}

// CreatePaperCheckOrder 创建论文检查订单（事务内锁用户行防并发双建同参数未过期 pending 订单）
func (s *orderService) CreatePaperCheckOrder(userID uuid.UUID, serviceType string, amount float64, paperID, templateID, paymentMethod string) (*model.Order, error) {
	var parsedPaperID *uuid.UUID
	if value := strings.TrimSpace(paperID); value != "" {
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, fmt.Errorf("invalid paper id: %w", err)
		}
		parsedPaperID = &id
	}

	var resultOrder *model.Order
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		lockUserRowIfExists(tx, userID)

		if parsedPaperID != nil {
			var existing model.Order
			if err := tx.Where(
				"user_id = ? AND service_type = ? AND paper_id = ? AND order_status = ? AND payment_status = ? AND expired_at > ? AND ABS(total_amount - ?) < 0.001",
				userID, serviceType, *parsedPaperID, "created", "pending", time.Now(), amount,
			).Order("created_at DESC").First(&existing).Error; err == nil {
				resultOrder = &existing
				return nil
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		now := time.Now()
		order := &model.Order{
			UserID:        userID,
			MemberLevelID: uuid.Nil,
			OrderNo:       generateOrderNo(),
			TotalAmount:   amount,
			PaymentMethod: paymentMethod,
			PaymentStatus: "pending",
			OrderStatus:   "created",
			ServiceType:   serviceType,
			PaperID:       parsedPaperID,
			ExpiredAt:     now.Add(30 * time.Minute), // 订单30分钟后过期
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		resultOrder = order
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resultOrder, nil
}

// lockUserRowIfExists 在支持行锁的数据库（PostgreSQL）上串行化同一用户的并发建单请求；
// 若用户表或记录在精简单元测试中不存在，则跳过行锁以免影响测试。
func lockUserRowIfExists(tx *gorm.DB, userID uuid.UUID) {
	if tx == nil || !tx.Migrator().HasTable(&model.User{}) {
		return
	}
	var u model.User
	_ = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", userID).First(&u).Error
}

// GetOrderByID 根据ID获取订单
func (s *orderService) GetOrderByID(orderID uuid.UUID) (*model.Order, error) {
	var order model.Order
	if err := database.DB.Preload("MemberLevel").Preload("PaymentRecord").Preload("User").First(&order, orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("order not found")
		}
		return nil, err
	}
	return &order, nil
}

// GetOrderByOrderNo 根据订单号获取订单
func (s *orderService) GetOrderByOrderNo(orderNo string) (*model.Order, error) {
	var order model.Order
	if err := database.DB.Preload("MemberLevel").Preload("PaymentRecord").Preload("User").Where("order_no = ?", orderNo).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("order not found")
		}
		return nil, err
	}
	return &order, nil
}

// GetOrdersByUserID 根据用户ID获取订单列表（包含 ACL 授权的订单）
func (s *orderService) GetOrdersByUserID(userID uuid.UUID, page, pageSize int) ([]model.Order, int64, error) {
	var orders []model.Order
	var total int64

	offset := (page - 1) * pageSize

	aclService := NewACLService()
	accessibleOrderIDs, err := aclService.GetAccessibleResources(userID, model.ACLResourceTypeOrder)
	if err != nil {
		// ACL 表可能尚未创建，降级为仅查询本人订单
		log.Printf("[GetOrdersByUserID] ACL 查询失败，降级为仅用户订单: %v", err)
		accessibleOrderIDs = nil
	}

	query := database.DB.Model(&model.Order{})

	if len(accessibleOrderIDs) > 0 {
		query = query.Where("user_id = ? OR id IN ?", userID, accessibleOrderIDs)
	} else {
		query = query.Where("user_id = ?", userID)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	findQuery := database.DB.Preload("MemberLevel").Preload("PaymentRecord").
		Where("user_id = ?", userID)
	if len(accessibleOrderIDs) > 0 {
		findQuery = findQuery.Or("id IN ? AND user_id != ?", accessibleOrderIDs, userID)
	}
	if err := findQuery.Order("created_at DESC").
		Offset(offset).Limit(pageSize).
		Find(&orders).Error; err != nil {
		return nil, 0, err
	}

	return orders, total, nil
}

// GetAllOrders 管理员获取所有订单列表（裁剪关联大字段）
func (s *orderService) GetAllOrders(page, pageSize int, statusFilter string) ([]model.Order, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	if pageSize > 100 {
		pageSize = 100
	}

	orders := make([]model.Order, 0)
	var total int64

	offset := (page - 1) * pageSize

	baseQuery := database.DB.Model(&model.Order{})
	if statusFilter != "" {
		switch statusFilter {
		case "created", "completed":
			baseQuery = baseQuery.Where("order_status = ?", statusFilter)
		case "pending", "paid", "expired":
			baseQuery = baseQuery.Where("payment_status = ?", statusFilter)
		default:
			baseQuery = baseQuery.Where("order_status = ? OR payment_status = ?", statusFilter, statusFilter)
		}
	}

	// 获取总记录数（Count 时不带 Preload）
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 获取分页数据，关联表仅查列表展示需要的轻量字段
	if err := baseQuery.
		Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, username, email, full_name")
		}).
		Preload("MemberLevel", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, level_name, price, duration_days")
		}).
		Preload("PaymentRecord", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, order_id, transaction_id, payment_amount, payment_method, payment_status, payment_time, created_at")
		}).
		Order("created_at DESC, id DESC").
		Offset(offset).Limit(pageSize).
		Find(&orders).Error; err != nil {
		return nil, 0, err
	}

	return orders, total, nil
}

// UpdateOrderStatus 更新订单状态
func (s *orderService) UpdateOrderStatus(orderID uuid.UUID, orderStatus, paymentStatus string) error {
	order, err := s.GetOrderByID(orderID)
	if err != nil {
		return err
	}
	sameState := order.OrderStatus == orderStatus && order.PaymentStatus == paymentStatus
	if sameState && !(orderStatus == "completed" && paymentStatus == "paid" && order.MemberLevelID != uuid.Nil && order.UsedAt == nil) {
		return nil
	}
	if !sameState && !validOrderTransition(order.OrderStatus, orderStatus, order.PaymentStatus, paymentStatus) {
		return fmt.Errorf("invalid order status transition: %s/%s -> %s/%s", order.OrderStatus, order.PaymentStatus, orderStatus, paymentStatus)
	}

	updates := map[string]interface{}{
		"order_status":   orderStatus,
		"payment_status": paymentStatus,
		"updated_at":     time.Now(),
	}

	if !sameState {
		result := database.DB.Model(&model.Order{}).
			Where("id = ? AND order_status = ? AND payment_status = ?", orderID, order.OrderStatus, order.PaymentStatus).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			// 并发回调或主动查单已先一步推进状态时，若已到达目标状态则幂等返回成功
			var refreshed model.Order
			if refreshErr := database.DB.Select("order_status", "payment_status").First(&refreshed, "id = ?", orderID).Error; refreshErr == nil &&
				refreshed.OrderStatus == orderStatus && refreshed.PaymentStatus == paymentStatus {
				return nil
			}
			return errors.New("order status changed concurrently")
		}
	}

	// 退款状态变更时同步作废该订单关联的下载授权，防止后台手工改 refunded 后仍可继续下载
	if paymentStatus == "refunded" || orderStatus == "refunded" {
		if database.DB.Migrator().HasTable(&model.DownloadGrant{}) {
			if err := database.DB.Where("ref_id = ? AND source = ?", orderID, model.DownloadSourceOrder).
				Delete(&model.DownloadGrant{}).Error; err != nil {
				return fmt.Errorf("作废退款订单下载授权失败: %w", err)
			}
		}
		return nil
	}

	// 如果订单已支付，在同一个事务内原子认领 used_at 并创建/续费会员，消除事务外手动回滚 used_at 互相覆盖的竞态
	if paymentStatus == "paid" && orderStatus == "completed" {
		if order.MemberLevelID == uuid.Nil {
			return nil
		}
		var activatedMember *model.Member
		var skipped bool
		err := database.DB.Transaction(func(tx *gorm.DB) error {
			claimedAt := time.Now()
			claim := tx.Model(&model.Order{}).
				Where("id = ? AND used_at IS NULL", orderID).
				Update("used_at", claimedAt)
			if claim.Error != nil {
				return claim.Error
			}
			if claim.RowsAffected == 0 {
				skipped = true
				return nil
			}
			member, mErr := activateOrRenewMemberTx(tx, order.UserID, order.MemberLevelID, true)
			if mErr != nil {
				return fmt.Errorf("开通或续费会员失败: %w", mErr)
			}
			activatedMember = member
			return nil
		})
		if err != nil {
			return err
		}
		if !skipped && activatedMember != nil {
			log.Printf("会员开通/续费成功: 用户ID %s, 会员等级 %s, 到期时间 %s", order.UserID, activatedMember.MemberLevel.LevelName, activatedMember.EndDate)
		}
	}

	return nil
}

func validOrderTransition(currentOrder, nextOrder, currentPayment, nextPayment string) bool {
	orderAllowed := map[string]map[string]bool{
		"created":   {"completed": true, "cancelled": true, "failed": true},
		"failed":    {"completed": true},
		"cancelled": {"completed": true}, // 允许已确认实付的异步回调恢复临界过期订单
		"completed": {"refunded": true},
	}
	paymentAllowed := map[string]map[string]bool{
		"pending":   {"paid": true, "cancelled": true, "expired": true, "failed": true},
		"failed":    {"paid": true},
		"expired":   {"paid": true},
		"cancelled": {"paid": true},
		"paid":      {"refunded": true},
	}
	return orderAllowed[currentOrder][nextOrder] && paymentAllowed[currentPayment][nextPayment]
}

// GetOrderStatistics 获取订单统计信息
func (s *orderService) GetOrderStatistics(userID uuid.UUID) (map[string]interface{}, error) {
	var totalOrders, completedOrders, cancelledOrders int64
	var totalAmount float64

	// 总订单数
	if err := database.DB.Model(&model.Order{}).Where("user_id = ?", userID).Count(&totalOrders).Error; err != nil {
		return nil, err
	}

	// 已完成订单数
	if err := database.DB.Model(&model.Order{}).Where("user_id = ? AND order_status = ?", userID, "completed").Count(&completedOrders).Error; err != nil {
		return nil, err
	}

	// 已取消订单数
	if err := database.DB.Model(&model.Order{}).Where("user_id = ? AND order_status = ?", userID, "cancelled").Count(&cancelledOrders).Error; err != nil {
		return nil, err
	}

	// 总消费金额
	if err := database.DB.Model(&model.Order{}).Where("user_id = ? AND payment_status = ?", userID, "paid").Select("COALESCE(SUM(total_amount), 0)").Scan(&totalAmount).Error; err != nil {
		return nil, err
	}

	statistics := map[string]interface{}{
		"total_orders":     totalOrders,
		"completed_orders": completedOrders,
		"cancelled_orders": cancelledOrders,
		"total_amount":     totalAmount,
	}

	return statistics, nil
}

// GetOrderStatisticsForAdmin 管理员获取订单统计信息
func (s *orderService) GetOrderStatisticsForAdmin() (map[string]interface{}, error) {
	var totalOrders, completedOrders, pendingOrders, cancelledOrders int64
	var totalRevenue float64

	// 总订单数
	if err := database.DB.Model(&model.Order{}).Count(&totalOrders).Error; err != nil {
		return nil, err
	}

	// 已完成订单数
	if err := database.DB.Model(&model.Order{}).Where("order_status = ?", "completed").Count(&completedOrders).Error; err != nil {
		return nil, err
	}

	// 待支付订单数
	if err := database.DB.Model(&model.Order{}).Where("payment_status = ?", "pending").Count(&pendingOrders).Error; err != nil {
		return nil, err
	}

	// 已取消订单数
	if err := database.DB.Model(&model.Order{}).Where("order_status = ?", "cancelled").Count(&cancelledOrders).Error; err != nil {
		return nil, err
	}

	// 总收入
	if err := database.DB.Model(&model.Order{}).Where("payment_status = ?", "paid").Select("COALESCE(SUM(total_amount), 0)").Scan(&totalRevenue).Error; err != nil {
		return nil, err
	}

	statistics := map[string]interface{}{
		"total_orders":     totalOrders,
		"completed_orders": completedOrders,
		"pending_orders":   pendingOrders,
		"cancelled_orders": cancelledOrders,
		"total_revenue":    totalRevenue,
	}

	return statistics, nil
}

// CancelOrder 取消订单
func (s *orderService) CancelOrder(orderID uuid.UUID) error {
	// 更新订单状态
	return s.UpdateOrderStatus(orderID, "cancelled", "cancelled")
}

// GetExpiredOrders 获取过期订单
func (s *orderService) GetExpiredOrders() ([]model.Order, error) {
	var orders []model.Order
	now := time.Now()

	// 获取已过期但未处理的订单
	if err := database.DB.Where("expired_at < ? AND order_status = ? AND payment_status = ?", now, "created", "pending").Find(&orders).Error; err != nil {
		return nil, err
	}

	return orders, nil
}

// DeleteOrder 删除订单
func (s *orderService) DeleteOrder(orderID uuid.UUID) error {
	return database.DB.Transaction(func(tx *gorm.DB) error {
		var paymentIDs []uuid.UUID
		if err := tx.Model(&model.PaymentRecord{}).Where("order_id = ?", orderID).Pluck("id", &paymentIDs).Error; err != nil {
			return err
		}
		if len(paymentIDs) > 0 {
			if err := tx.Where("payment_id IN ?", paymentIDs).Delete(&model.PaymentResourceLink{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("order_id = ?", orderID).Delete(&model.PaymentRecord{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", orderID).Delete(&model.Order{}).Error
	})
}

// BatchUpdateOrderStatus 批量更新订单状态（单事务内逐条校验状态机与 CAS，变更为 refunded 时同步作废下载授权）。
func (s *orderService) BatchUpdateOrderStatus(orderIDs []uuid.UUID, orderStatus string) error {
	if len(orderIDs) == 0 {
		return nil
	}
	targetOrderStatus := strings.TrimSpace(orderStatus)
	return database.DB.Transaction(func(tx *gorm.DB) error {
		var orders []model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", orderIDs).Find(&orders).Error; err != nil {
			return err
		}
		if len(orders) == 0 {
			return errors.New("orders not found")
		}
		hasGrantTable := tx.Migrator().HasTable(&model.DownloadGrant{})
		now := time.Now()
		for _, order := range orders {
			nextPaymentStatus := order.PaymentStatus
			switch targetOrderStatus {
			case "cancelled":
				nextPaymentStatus = "cancelled"
			case "refunded":
				nextPaymentStatus = "refunded"
			case "failed":
				nextPaymentStatus = "failed"
			}
			sameState := order.OrderStatus == targetOrderStatus && order.PaymentStatus == nextPaymentStatus
			if sameState {
				continue
			}
			if !validOrderTransition(order.OrderStatus, targetOrderStatus, order.PaymentStatus, nextPaymentStatus) {
				return fmt.Errorf("invalid order status transition for order %s: %s/%s -> %s/%s",
					order.OrderNo, order.OrderStatus, order.PaymentStatus, targetOrderStatus, nextPaymentStatus)
			}
			res := tx.Model(&model.Order{}).
				Where("id = ? AND order_status = ? AND payment_status = ?", order.ID, order.OrderStatus, order.PaymentStatus).
				Updates(map[string]interface{}{
					"order_status":   targetOrderStatus,
					"payment_status": nextPaymentStatus,
					"updated_at":     now,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("order %s status changed concurrently", order.OrderNo)
			}
			if (targetOrderStatus == "refunded" || nextPaymentStatus == "refunded") && hasGrantTable {
				if err := tx.Where("ref_id = ? AND source = ?", order.ID, model.DownloadSourceOrder).
					Delete(&model.DownloadGrant{}).Error; err != nil {
					return fmt.Errorf("作废退款订单下载授权失败: %w", err)
				}
			}
		}
		return nil
	})
}
