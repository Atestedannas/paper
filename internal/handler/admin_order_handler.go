package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
	"gorm.io/gorm"
)

// AdminOrderHandler 管理员订单处理器
type AdminOrderHandler struct {
	orderService   service.OrderService
	paymentService service.PaymentService
}

// NewAdminOrderHandler 创建管理员订单处理器实例
func NewAdminOrderHandler() *AdminOrderHandler {
	return &AdminOrderHandler{
		orderService: service.NewOrderService(),
	}
}

// NewAdminOrderHandlerWithConfig 创建带支付退款能力的管理员订单处理器实例
func NewAdminOrderHandlerWithConfig(cfg *config.Config) *AdminOrderHandler {
	return &AdminOrderHandler{
		orderService:   service.NewOrderService(),
		paymentService: service.NewPaymentService(cfg),
	}
}

// checkAdminPermission 检查后台准入权限（兼容 admin/super_admin 及已分配后台菜单/权限的自定义角色）
func (h *AdminOrderHandler) checkAdminPermission(c *gin.Context) bool {
	if roleVal, ok := c.Get("role"); ok {
		if roleStr, _ := roleVal.(string); service.IsAdminRole(roleStr) {
			return true
		}
	}

	userID, exists := c.Get("user_id")
	if !exists {
		utils.ErrorResponse(c, 401, "未授权访问", "")
		return false
	}

	uid, ok := userID.(uuid.UUID)
	if !ok || uid == uuid.Nil {
		utils.ErrorResponse(c, 401, "无效的用户身份", "")
		return false
	}

	var user model.User
	result := database.DB.Select("id, role").First(&user, "id = ?", uid)
	if result.Error != nil {
		utils.ErrorResponse(c, 401, "用户不存在", result.Error.Error())
		return false
	}

	if service.UserCanAccessAdmin(c.Request.Context(), database.DB, uid, user.Role) {
		return true
	}

	utils.ErrorResponse(c, 403, "需要管理员权限", "用户角色："+user.Role)
	return false
}

// GetOrders 获取所有订单（管理员）
func (h *AdminOrderHandler) GetOrders(c *gin.Context) {
	// 检查管理员权限
	if !h.checkAdminPermission(c) {
		return
	}

	// 解析分页和过滤参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	statusFilter := c.Query("status")
	if page < 1 {
		page = 1
	}

	// 兼容limit参数名
	if pageSize == 0 {
		pageSize, _ = strconv.Atoi(c.DefaultQuery("limit", "10"))
	}

	if pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}

	// 调用服务获取所有订单
	orders, total, err := h.orderService.GetAllOrders(page, pageSize, statusFilter)
	if err != nil {
		utils.ErrorResponse(c, 500, "获取订单列表失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"page":      page,
		"page_size": pageSize,
		"total":     total,
		"items":     orders,
	})
}

// GetOrderStatisticsForAdmin 获取订单统计信息（管理员）
func (h *AdminOrderHandler) GetOrderStatisticsForAdmin(c *gin.Context) {
	// 检查管理员权限
	if !h.checkAdminPermission(c) {
		return
	}

	stats, err := h.orderService.GetOrderStatisticsForAdmin()
	if err != nil {
		utils.ErrorResponse(c, 500, "获取统计信息失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", stats)
}

// GetOrderByID 获取订单详情（管理员）
func (h *AdminOrderHandler) GetOrderByID(c *gin.Context) {
	// 检查管理员权限
	if !h.checkAdminPermission(c) {
		return
	}

	// 解析订单ID
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, 400, "无效的订单ID", err.Error())
		return
	}

	// 获取订单信息
	order, err := h.orderService.GetOrderByID(orderID)
	if err != nil {
		utils.ErrorResponse(c, 404, "订单不存在", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", order)
}

// UpdateOrderStatus 更新订单状态（管理员）
func (h *AdminOrderHandler) UpdateOrderStatus(c *gin.Context) {
	// 检查管理员权限
	if !h.checkAdminPermission(c) {
		return
	}

	// 解析订单ID
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, 400, "无效的订单ID", err.Error())
		return
	}

	// 解析请求数据（order_status 允许省略，按 payment_status 自动映射，兼容仅传 payment_status 的后台操作）
	var req struct {
		OrderStatus   string `json:"order_status" binding:"omitempty,oneof=created completed cancelled processing shipped delivered failed refunded"`
		PaymentStatus string `json:"payment_status" binding:"required,oneof=pending paid failed cancelled expired refunded"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, 400, "请求参数错误", err.Error())
		return
	}

	orderStatus := strings.TrimSpace(req.OrderStatus)
	if orderStatus == "" {
		switch req.PaymentStatus {
		case "paid":
			orderStatus = "completed"
		case "refunded":
			orderStatus = "refunded"
		case "failed":
			orderStatus = "failed"
		case "cancelled", "expired":
			orderStatus = "cancelled"
		default:
			orderStatus = "created"
		}
	}

	// 更新订单状态
	err = h.orderService.UpdateOrderStatus(orderID, orderStatus, req.PaymentStatus)
	if err != nil {
		utils.ErrorResponse(c, 500, "更新订单状态失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", nil)
}

// RefundOrder 管理员发起原路退款（并同步作废该订单下载权限、异步邮件通知用户）
func (h *AdminOrderHandler) RefundOrder(c *gin.Context) {
	if !h.checkAdminPermission(c) {
		return
	}
	if h.paymentService == nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "支付退款服务未初始化", "")
		return
	}

	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的订单ID", err.Error())
		return
	}

	var req struct {
		Amount float64 `json:"amount"`
		Reason string  `json:"reason"`
	}
	if c.Request != nil && c.Request.ContentLength > 0 {
		if bindErr := c.ShouldBindJSON(&req); bindErr != nil {
			utils.ErrorResponse(c, http.StatusBadRequest, "退款参数错误", bindErr.Error())
			return
		}
	}

	if err := h.paymentService.RefundOrderByOrderID(orderID, req.Amount); err != nil {
		switch {
		case errors.Is(err, service.ErrRefundInProgress):
			utils.ErrorResponse(c, http.StatusConflict, "该订单正在退款处理中，请勿重复提交", err.Error())
		case strings.Contains(err.Error(), "not in success"),
			strings.Contains(err.Error(), "invalid refund amount"),
			strings.Contains(err.Error(), "无在线支付记录"),
			strings.Contains(err.Error(), "unsupported payment method"):
			utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
		default:
			utils.ErrorResponse(c, http.StatusBadGateway, "原路退款失败："+err.Error(), "")
		}
		return
	}

	emailNotified := false
	if database.DB != nil {
		var order model.Order
		if qErr := database.DB.Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, email, username")
		}).First(&order, "id = ?", orderID).Error; qErr == nil && order.User.Email != "" {
			subject := fmt.Sprintf("【论文格式修正系统】您的订单已完成退款发起（%s）", order.OrderNo)
			body := fmt.Sprintf("您好！\r\n\r\n您的订单（订单号：%s）已由管理员发起原路退款，预计 1-3 个工作日退回原支付账户。\r\n", order.OrderNo)
			if r := strings.TrimSpace(req.Reason); r != "" {
				body += "退款说明：" + r + "\r\n"
			}
			body += "该订单对应的修正稿下载权限已同步收回，如有疑问可前往系统「联系我们」反馈。\r\n"
			emailNotified = service.NotifyUserEmailAsync("ORDER_REFUND_EMAIL", order.User.Email, subject, body)
		}
	}

	utils.SuccessResponse(c, "原路退款已发起", gin.H{
		"order_id":       orderID,
		"email_notified": emailNotified,
	})
}

// DeleteOrder 删除订单（管理员）
func (h *AdminOrderHandler) DeleteOrder(c *gin.Context) {
	// 检查管理员权限
	if !h.checkAdminPermission(c) {
		return
	}

	// 解析订单ID
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, 400, "无效的订单ID", err.Error())
		return
	}

	// 删除订单
	err = h.orderService.DeleteOrder(orderID)
	if err != nil {
		utils.ErrorResponse(c, 500, "删除订单失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "删除成功", nil)
}

// BatchUpdateOrderStatus 批量更新订单状态（管理员）
func (h *AdminOrderHandler) BatchUpdateOrderStatus(c *gin.Context) {
	// 检查管理员权限
	if !h.checkAdminPermission(c) {
		return
	}

	// 解析请求数据
	var req struct {
		OrderIDs    []uuid.UUID `json:"order_ids" binding:"required,min=1,max=100"`
		OrderStatus string      `json:"order_status" binding:"required,oneof=created completed cancelled processing shipped delivered refunded"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, 400, "请求参数错误", err.Error())
		return
	}

	// 批量更新订单状态
	err := h.orderService.BatchUpdateOrderStatus(req.OrderIDs, req.OrderStatus)
	if err != nil {
		utils.ErrorResponse(c, 500, "批量更新订单状态失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "批量更新成功", nil)
}
