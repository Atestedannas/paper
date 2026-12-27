package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

// OrderAppealHandler 异常订单申诉处理器（用户提交 + 管理员审核补发下载权限 / 重置重传 / 原路退款）。
type OrderAppealHandler struct {
	cfg *config.Config
}

func NewOrderAppealHandler() *OrderAppealHandler {
	return &OrderAppealHandler{}
}

func NewOrderAppealHandlerWithConfig(cfg *config.Config) *OrderAppealHandler {
	return &OrderAppealHandler{cfg: cfg}
}

// CreateOrderAppeal 用户对本人订单发起异常申诉。
func (h *OrderAppealHandler) CreateOrderAppeal(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "请先登录")
		return
	}
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效的订单ID")
		return
	}
	var req struct {
		ReasonType  string `json:"reason_type"`
		Description string `json:"description" binding:"required"`
		ContactInfo string `json:"contact_info"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, "请填写申诉说明")
		return
	}

	svc := service.NewOrderAppealService(database.DB)
	appeal, err := svc.CreateAppeal(c.Request.Context(), service.CreateOrderAppealInput{
		OrderID:     orderID,
		UserID:      userID,
		ReasonType:  req.ReasonType,
		Description: req.Description,
		ContactInfo: req.ContactInfo,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrOrderNotFound):
			utils.NotFound(c, err.Error())
		case errors.Is(err, service.ErrOrderAppealDuplicate):
			utils.ErrorResponse(c, http.StatusConflict, err.Error(), "duplicate_appeal")
		case errors.Is(err, service.ErrOrderAppealInvalid):
			utils.BadRequest(c, err.Error())
		default:
			utils.ErrorResponse(c, http.StatusInternalServerError, "提交申诉失败", err.Error())
		}
		return
	}
	utils.SuccessResponse(c, "申诉已提交，我们将尽快核查处理", appeal)
}

// GetMyOrderAppeals 用户查询自己的申诉列表（兼容 page/page_size，支持可选 cursor 游标分页）。
func (h *OrderAppealHandler) GetMyOrderAppeals(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "请先登录")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	cursor, err := service.ParseAppealCursor(c.Query("cursor"))
	if err != nil {
		utils.BadRequest(c, "无效的分页游标")
		return
	}
	svc := service.NewOrderAppealService(database.DB)
	items, total, nextCursor, err := svc.ListUserAppealsWithCursor(c.Request.Context(), userID, page, pageSize, cursor)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取申诉记录失败", err.Error())
		return
	}
	utils.Success(c, gin.H{
		"items":       items,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"next_cursor": nextCursor,
	})
}

// GetAdminOrderAppeals 管理员分页查询订单申诉列表及状态统计（兼容 page/page_size，支持可选 cursor 游标分页）。
func (h *OrderAppealHandler) GetAdminOrderAppeals(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	statusFilter := c.Query("status")
	keyword := c.Query("q")
	cursor, err := service.ParseAppealCursor(c.Query("cursor"))
	if err != nil {
		utils.BadRequest(c, "无效的分页游标")
		return
	}

	svc := service.NewOrderAppealService(database.DB)
	items, total, stats, nextCursor, err := svc.ListAdminAppealsWithCursor(c.Request.Context(), page, pageSize, statusFilter, keyword, cursor)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取申诉列表失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", gin.H{
		"items":       items,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"next_cursor": nextCursor,
		"stats":       stats,
	})
}

// HandleAdminOrderAppeal 管理员审核处理申诉（支持补发 30 分钟下载权限 / 重置重传权益 / 原路退款）。
func (h *OrderAppealHandler) HandleAdminOrderAppeal(c *gin.Context) {
	adminID, ok := authenticatedUserID(c)
	if !ok || adminID == uuid.Nil {
		utils.Unauthorized(c, "请先登录")
		return
	}
	appealID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效的申诉ID")
		return
	}
	var req struct {
		Status                string `json:"status" binding:"required"`
		AdminReply            string `json:"admin_reply"`
		ReissueDownload       bool   `json:"reissue_download"`
		ResetOrderForReupload bool   `json:"reset_order_for_reupload"`
		RefundOrder           bool   `json:"refund_order"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, "请选择处理状态")
		return
	}
	var paymentSvc service.PaymentService
	if h.cfg != nil {
		paymentSvc = service.NewPaymentService(h.cfg)
	}
	svc := service.NewOrderAppealServiceWithPayment(database.DB, paymentSvc)
	res, err := svc.HandleAppealWithResult(c.Request.Context(), service.HandleOrderAppealInput{
		AppealID:              appealID,
		AdminUserID:           adminID,
		Status:                req.Status,
		AdminReply:            req.AdminReply,
		ReissueDownload:       req.ReissueDownload,
		ResetOrderForReupload: req.ResetOrderForReupload,
		RefundOrder:           req.RefundOrder,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrOrderAppealNotFound):
			utils.NotFound(c, err.Error())
		case errors.Is(err, service.ErrOrderAppealInvalid):
			utils.BadRequest(c, err.Error())
		case errors.Is(err, service.ErrOrderAppealConcurrent):
			utils.ErrorResponse(c, http.StatusConflict, err.Error(), "appeal_concurrent_conflict")
		case errors.Is(err, service.ErrRefundInProgress):
			utils.ErrorResponse(c, http.StatusConflict, "该订单正在退款处理中，请勿重复提交", err.Error())
		default:
			utils.ErrorResponse(c, http.StatusInternalServerError, "处理申诉失败", err.Error())
		}
		return
	}
	msg := "处理成功"
	if res.Warning != "" {
		msg = "状态已更新；提示：" + res.Warning
	} else if res.EmailNotified {
		msg = "处理成功，已异步发送邮件通知用户"
	}
	utils.SuccessResponse(c, msg, gin.H{
		"appeal":         res.Appeal,
		"warning":        res.Warning,
		"email_notified": res.EmailNotified,
	})
}
