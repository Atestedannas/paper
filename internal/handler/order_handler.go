package handler

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

// OrderHandler 订单处理器
type OrderHandler struct {
	orderService   service.OrderService
	settingService service.SystemSettingService
}

// NewOrderHandler 创建订单处理器实例
func NewOrderHandler() *OrderHandler {
	return &OrderHandler{
		orderService:   service.NewOrderService(),
		settingService: service.GetSystemSettingService(),
	}
}

// CreateOrder 创建订单
func (h *OrderHandler) CreateOrder(c *gin.Context) {
	// 解析请求数据
	var rawReq struct {
		ServiceType   string      `json:"service_type"`
		Amount        float64     `json:"amount"`
		PaperID       string      `json:"paper_id"`
		TemplateID    interface{} `json:"template_id"` // 兼容数字和字符串
		PaymentMethod string      `json:"payment_method" binding:"required,oneof=wechat alipay"`
	}

	if err := c.ShouldBindJSON(&rawReq); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// 将 template_id 统一转为字符串（前端可能传数字）
	var req struct {
		ServiceType   string
		Amount        float64
		PaperID       string
		TemplateID    string
		PaymentMethod string
	}
	req.ServiceType = strings.TrimSpace(rawReq.ServiceType)
	if !isValidPaperServiceType(req.ServiceType) {
		utils.BadRequest(c, "不支持的服务类型")
		return
	}
	req.Amount = rawReq.Amount
	req.PaperID = rawReq.PaperID
	req.PaymentMethod = rawReq.PaymentMethod
	switch v := rawReq.TemplateID.(type) {
	case string:
		req.TemplateID = v
	case float64:
		req.TemplateID = fmt.Sprintf("%.0f", v)
	case nil:
		req.TemplateID = ""
	default:
		req.TemplateID = fmt.Sprintf("%v", v)
	}

	// 从上下文获取用户ID
	userID, _ := c.Get("user_id")

	// 获取支付配置，计算真实金额
	config, err := h.settingService.GetPaymentConfig()
	if err != nil {
		utils.InternalServerError(c, "获取支付配置失败")
		return
	}

	log.Printf("[CreateOrder] 支付配置: %+v, 类型: is_check_free=%T, format_check=%T, format_fix=%T",
		config, config["is_check_free"], config["format_check"], config["format_fix"])

	amount := paperServicePrice(config, req.ServiceType)
	if amount <= 0 {
		utils.BadRequest(c, "当前服务免费或未配置收费金额，无需创建支付订单")
		return
	}

	log.Printf("[CreateOrder] 服务类型: %s, 最终金额: %.2f", req.ServiceType, amount)

	// 创建论文检查订单（使用计算后的金额）
	order, err := h.orderService.CreatePaperCheckOrder(userID.(uuid.UUID), req.ServiceType, amount, req.PaperID, req.TemplateID, req.PaymentMethod)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建订单失败，请稍后重试", err.Error())
		return
	}

	utils.Created(c, order)
}

// GetOrderByID 根据ID获取订单
func (h *OrderHandler) GetOrderByID(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}
	// 解析订单ID
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "invalid order id")
		return
	}

	// 获取订单信息
	order, err := h.orderService.GetOrderByID(orderID)
	if err != nil || order == nil || order.UserID != userID {
		utils.NotFound(c, "订单不存在")
		return
	}

	utils.Success(c, order)
}

// userOrderSummaryDTO 在保留 model.Order 全部原始字段的同时，附加论文任务、下载状态与最新申诉摘要。
type userOrderSummaryDTO struct {
	model.Order
	PaperTitle        string                 `json:"paper_title,omitempty"`
	JobID             *uuid.UUID             `json:"job_id,omitempty"`
	DownloadUnlocked  bool                   `json:"download_unlocked"`
	DownloadExpiresAt *time.Time             `json:"download_expires_at,omitempty"`
	DownloadCount     int                    `json:"download_count"`
	FileExpired       bool                   `json:"file_expired"`
	LatestAppeal      *userOrderAppealDigest `json:"latest_appeal,omitempty"`
}

type userOrderAppealDigest struct {
	ID              uuid.UUID  `json:"id"`
	Status          string     `json:"status"`
	ReasonType      string     `json:"reason_type"`
	AdminReply      string     `json:"admin_reply"`
	ReissuedGrantAt *time.Time `json:"reissued_grant_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	HandledAt       *time.Time `json:"handled_at,omitempty"`
}

// GetOrdersByUserID 获取用户所有订单（附带任务下载状态与最新申诉进展）
func (h *OrderHandler) GetOrdersByUserID(c *gin.Context) {
	// 从上下文获取用户ID
	rawUserID, _ := c.Get("user_id")
	userID, _ := rawUserID.(uuid.UUID)

	// 解析分页参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 50 {
		pageSize = 10
	}

	// 调用服务获取订单列表
	orders, total, err := h.orderService.GetOrdersByUserID(userID, page, pageSize)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取订单列表失败", err.Error())
		return
	}

	enriched := enrichUserOrders(c, userID, orders)

	utils.Success(c, gin.H{
		"orders":    enriched,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func enrichUserOrders(c *gin.Context, userID uuid.UUID, orders []model.Order) []userOrderSummaryDTO {
	out := make([]userOrderSummaryDTO, 0, len(orders))
	if len(orders) == 0 {
		return out
	}

	orderIDs := make([]uuid.UUID, 0, len(orders))
	paperIDs := make([]uuid.UUID, 0, len(orders))
	seenPaper := map[uuid.UUID]bool{}
	for _, o := range orders {
		orderIDs = append(orderIDs, o.ID)
		if o.PaperID != nil && *o.PaperID != uuid.Nil && !seenPaper[*o.PaperID] {
			seenPaper[*o.PaperID] = true
			paperIDs = append(paperIDs, *o.PaperID)
		}
	}

	paperMap := map[uuid.UUID]model.Paper{}
	jobIDs := make([]uuid.UUID, 0)
	if database.DB != nil && len(paperIDs) > 0 && database.DB.Migrator().HasTable(&model.Paper{}) {
		var papers []model.Paper
		if err := database.DB.WithContext(c.Request.Context()).
			Select("id, title, file_name, latest_job_id").
			Where("id IN ?", paperIDs).Find(&papers).Error; err == nil {
			for _, p := range papers {
				paperMap[p.ID] = p
				if p.LatestJobID != nil && *p.LatestJobID != uuid.Nil {
					jobIDs = append(jobIDs, *p.LatestJobID)
				}
			}
		}
	}

	jobPathMap := map[uuid.UUID]string{}
	if database.DB != nil && len(jobIDs) > 0 && database.DB.Migrator().HasTable(&model.PaperWorkflowJob{}) {
		var jobs []model.PaperWorkflowJob
		if err := database.DB.WithContext(c.Request.Context()).
			Select("id, download_path").
			Where("id IN ?", jobIDs).Find(&jobs).Error; err == nil {
			for _, j := range jobs {
				jobPathMap[j.ID] = strings.TrimSpace(j.DownloadPath)
			}
		}
	}

	grantByJob := map[uuid.UUID]model.DownloadGrant{}
	if database.DB != nil && len(jobIDs) > 0 && database.DB.Migrator().HasTable(&model.DownloadGrant{}) {
		var grants []model.DownloadGrant
		if err := database.DB.WithContext(c.Request.Context()).
			Where("user_id = ? AND job_id IN ?", userID, jobIDs).
			Find(&grants).Error; err == nil {
			for _, g := range grants {
				grantByJob[g.JobID] = g
			}
		}
	}

	appealByOrder := map[uuid.UUID]*userOrderAppealDigest{}
	if database.DB != nil && len(orderIDs) > 0 && database.DB.Migrator().HasTable(&model.OrderAppeal{}) {
		var appeals []model.OrderAppeal
		if err := database.DB.WithContext(c.Request.Context()).
			Where("user_id = ? AND order_id IN ?", userID, orderIDs).
			Order("created_at DESC").
			Find(&appeals).Error; err == nil {
			for _, a := range appeals {
				if _, exists := appealByOrder[a.OrderID]; !exists {
					appealByOrder[a.OrderID] = &userOrderAppealDigest{
						ID:              a.ID,
						Status:          a.Status,
						ReasonType:      a.ReasonType,
						AdminReply:      a.AdminReply,
						ReissuedGrantAt: a.ReissuedGrantAt,
						CreatedAt:       a.CreatedAt,
						HandledAt:       a.HandledAt,
					}
				}
			}
		}
	}

	now := time.Now()
	for _, o := range orders {
		item := userOrderSummaryDTO{
			Order:        o,
			LatestAppeal: appealByOrder[o.ID],
		}
		if o.PaperID != nil && *o.PaperID != uuid.Nil {
			if p, ok := paperMap[*o.PaperID]; ok {
				if strings.TrimSpace(p.Title) != "" {
					item.PaperTitle = p.Title
				} else {
					item.PaperTitle = p.FileName
				}
				if p.LatestJobID != nil && *p.LatestJobID != uuid.Nil {
					jid := *p.LatestJobID
					item.JobID = &jid
					dlPath := jobPathMap[jid]
					if dlPath == "" {
						item.FileExpired = true
					} else if _, statErr := os.Stat(dlPath); statErr != nil {
						item.FileExpired = true
					}
					if g, ok := grantByJob[jid]; ok {
						item.DownloadCount = g.DownloadCount
						exp := g.CreatedAt.Add(model.DownloadGrantTTL)
						if g.ExpiresAt != nil && !g.ExpiresAt.IsZero() {
							exp = *g.ExpiresAt
						}
						item.DownloadExpiresAt = &exp
						if exp.After(now) || (g.Source == model.DownloadSourceOrder && g.DownloadCount == 0 && !item.FileExpired) {
							item.DownloadUnlocked = true
						}
					} else if o.PaymentStatus == "paid" && o.UsedAt == nil && !item.FileExpired {
						item.DownloadUnlocked = true
					}
				}
			}
		}
		out = append(out, item)
	}
	return out
}

// UpdateOrderStatus 更新订单状态（仅限管理员调用，纵深防御校验权限与订单ID一致性）
func (h *OrderHandler) UpdateOrderStatus(c *gin.Context) {
	if !isAdminRequest(c) {
		utils.ErrorResponse(c, http.StatusForbidden, "仅管理员可修改订单状态", "")
		return
	}

	var req struct {
		OrderID       uuid.UUID `json:"order_id"`
		OrderStatus   string    `json:"order_status" binding:"required"`
		PaymentStatus string    `json:"payment_status" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	pathIDRaw := strings.TrimSpace(c.Param("id"))
	targetOrderID := req.OrderID
	if pathIDRaw != "" {
		pathID, err := uuid.Parse(pathIDRaw)
		if err != nil || pathID == uuid.Nil {
			utils.BadRequest(c, "invalid order id")
			return
		}
		if req.OrderID != uuid.Nil && req.OrderID != pathID {
			utils.BadRequest(c, "order_id mismatch")
			return
		}
		targetOrderID = pathID
	}
	if targetOrderID == uuid.Nil {
		utils.BadRequest(c, "order_id is required")
		return
	}

	if err := h.orderService.UpdateOrderStatus(targetOrderID, req.OrderStatus, req.PaymentStatus); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新订单状态失败", err.Error())
		return
	}

	utils.Success(c, gin.H{"message": "order status updated successfully"})
}

// CancelOrder 取消订单
func (h *OrderHandler) CancelOrder(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}
	// 解析订单ID
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "invalid order id")
		return
	}
	order, err := h.orderService.GetOrderByID(orderID)
	if err != nil || order == nil || order.UserID != userID {
		utils.NotFound(c, "订单不存在")
		return
	}

	// 取消订单
	if err := h.orderService.CancelOrder(orderID); err != nil {
		utils.InternalServerError(c, "取消订单失败")
		return
	}

	utils.Success(c, gin.H{"message": "order canceled successfully"})
}

// GetOrderStatistics 获取订单统计信息
func (h *OrderHandler) GetOrderStatistics(c *gin.Context) {
	// 从上下文获取用户ID
	userID, _ := c.Get("user_id")

	stats, err := h.orderService.GetOrderStatistics(userID.(uuid.UUID))
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取订单统计失败", err.Error())
		return
	}

	utils.Success(c, stats)
}

// GetOrders 获取所有订单（管理员）
func (h *OrderHandler) GetOrders(c *gin.Context) {
	// 从JWT中获取用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.ErrorResponse(c, 401, "未授权访问", "")
		return
	}

	// 从数据库中查询用户信息以验证权限
	var user struct {
		Role string `json:"role"`
	}
	result := database.DB.Select("role").First(&user, "id = ?", userID)
	if result.Error != nil {
		utils.ErrorResponse(c, 401, "用户不存在", result.Error.Error())
		return
	}

	// 检查用户角色是否为管理员
	if user.Role != "admin" {
		utils.ErrorResponse(c, 403, "需要管理员权限", "用户角色: "+user.Role)
		return
	}

	// 解析分页和过滤参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	statusFilter := c.Query("status")

	// 调用服务获取所有订单
	orders, total, err := h.orderService.GetAllOrders(page, pageSize, statusFilter)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取订单列表失败", err.Error())
		return
	}

	utils.Success(c, gin.H{
		"orders":    orders,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetOrderStatisticsForAdmin 获取订单统计信息（管理员）
func (h *OrderHandler) GetOrderStatisticsForAdmin(c *gin.Context) {
	// 从JWT中获取用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.ErrorResponse(c, 401, "未授权访问", "")
		return
	}

	// 从数据库中查询用户信息以验证权限
	var user struct {
		Role string `json:"role"`
	}
	result := database.DB.Select("role").First(&user, "id = ?", userID)
	if result.Error != nil {
		utils.ErrorResponse(c, 401, "用户不存在", result.Error.Error())
		return
	}

	// 检查用户角色是否为管理员
	if user.Role != "admin" {
		utils.ErrorResponse(c, 403, "需要管理员权限", "用户角色: "+user.Role)
		return
	}

	stats, err := h.orderService.GetOrderStatisticsForAdmin()
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取订单统计失败", err.Error())
		return
	}

	utils.Success(c, stats)
}
