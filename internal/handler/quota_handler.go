package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

// QuotaHandler 处理用户账户次数余额、次卡包购买与管理后台套餐/调次接口。
type QuotaHandler struct {
	paymentCfg *config.Config
}

func NewQuotaHandler(cfg *config.Config) *QuotaHandler {
	return &QuotaHandler{paymentCfg: cfg}
}

func (h *QuotaHandler) quotaSvc() *service.QuotaService {
	return service.NewQuotaService(database.DB)
}

func (h *QuotaHandler) promoSvc() *service.PromoCodeService {
	return service.NewPromoCodeService(database.DB)
}

// GetOverview GET /api/v1/quota/overview
func (h *QuotaHandler) GetOverview(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	svc := h.quotaSvc()
	balance, err := svc.GetUserQuota(c.Request.Context(), userID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取次数余额失败", err.Error())
		return
	}
	pkgs, err := svc.ListActivePackages(c.Request.Context())
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取次卡包列表失败", err.Error())
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	ledger, total, err := svc.ListUserLedger(c.Request.Context(), userID, page, pageSize)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取次数流水失败", err.Error())
		return
	}
	channels := service.NewPaymentService(h.paymentCfg).GetEnabledPaymentChannels()
	utils.SuccessResponse(c, "获取成功", gin.H{
		"paper_quota":     balance,
		"batch_max_files": svc.GetBatchMaxFiles(c.Request.Context()),
		"packages":        pkgs,
		"ledger":          ledger,
		"ledger_total":    total,
		"channels":        channels,
	})
}

// CreatePackageOrder POST /api/v1/quota/orders
func (h *QuotaHandler) CreatePackageOrder(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	var req struct {
		PackageID     string `json:"package_id" binding:"required"`
		PaymentMethod string `json:"payment_method"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请选择要购买的次卡包", err.Error())
		return
	}
	pkgID, err := uuid.Parse(strings.TrimSpace(req.PackageID))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的次卡包 ID", "")
		return
	}
	order, pkg, err := h.quotaSvc().CreateQuotaPackageOrder(c.Request.Context(), userID, pkgID, req.PaymentMethod)
	if err != nil {
		status := http.StatusBadRequest
		if !errors.Is(err, service.ErrQuotaPackageInvalid) && !strings.Contains(err.Error(), "支付方式") {
			status = http.StatusInternalServerError
		}
		utils.ErrorResponse(c, status, err.Error(), "")
		return
	}
	utils.CreatedResponse(c, "次卡包订单创建成功", gin.H{
		"order":   order,
		"package": pkg,
	})
}

// RedeemQuotaCode POST /api/v1/quota/redeem
func (h *QuotaHandler) RedeemQuotaCode(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	var req struct {
		Code string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请输入充值卡密", err.Error())
		return
	}
	res, err := h.promoSvc().RedeemQuotaCode(c.Request.Context(), userID, req.Code)
	if err != nil {
		status := http.StatusBadRequest
		if !errors.Is(err, service.ErrPromoCodeInvalid) && !errors.Is(err, service.ErrPromoCodeLimit) && !strings.Contains(err.Error(), "单篇体验卡密") {
			status = http.StatusInternalServerError
		}
		utils.ErrorResponse(c, status, err.Error(), "")
		return
	}
	utils.SuccessResponse(c, "充值卡密兑换成功", res)
}

// AdminListPackages GET /api/v1/admin/billing/quota-packages
func (h *QuotaHandler) AdminListPackages(c *gin.Context) {
	pkgs, err := h.quotaSvc().ListAllPackages(c.Request.Context())
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取次卡套餐列表失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", gin.H{
		"items":           pkgs,
		"batch_max_files": h.quotaSvc().GetBatchMaxFiles(c.Request.Context()),
	})
}

// AdminCreatePackage POST /api/v1/admin/billing/quota-packages
func (h *QuotaHandler) AdminCreatePackage(c *gin.Context) {
	var req service.QuotaPackageInput
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	pkg, err := h.quotaSvc().CreatePackage(c.Request.Context(), req)
	if err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	utils.CreatedResponse(c, "创建成功", pkg)
}

// AdminUpdatePackage PUT /api/v1/admin/billing/quota-packages/:id
func (h *QuotaHandler) AdminUpdatePackage(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效次卡包 ID")
		return
	}
	var req service.QuotaPackageInput
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	pkg, err := h.quotaSvc().UpdatePackage(c.Request.Context(), id, req)
	if err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	utils.SuccessResponse(c, "更新成功", pkg)
}

// AdminDeletePackage DELETE /api/v1/admin/billing/quota-packages/:id
func (h *QuotaHandler) AdminDeletePackage(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效次卡包 ID")
		return
	}
	if err := h.quotaSvc().DeletePackage(c.Request.Context(), id); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	utils.SuccessResponse(c, "已删除", gin.H{"id": id})
}

// AdminUpdateBatchConfig PUT /api/v1/admin/billing/batch-config
func (h *QuotaHandler) AdminUpdateBatchConfig(c *gin.Context) {
	var req struct {
		BatchMaxFiles int `json:"batch_max_files" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, "请输入有效的单批最大上传篇数")
		return
	}
	if err := h.quotaSvc().SetBatchMaxFiles(c.Request.Context(), req.BatchMaxFiles); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	utils.SuccessResponse(c, "配置已保存", gin.H{"batch_max_files": req.BatchMaxFiles})
}

// AdminAdjustUserQuota POST /api/v1/admin/users/:id/quota-adjust
func (h *QuotaHandler) AdminAdjustUserQuota(c *gin.Context) {
	adminID, ok := authenticatedUserID(c)
	if !ok {
		utils.Unauthorized(c, "请先登录")
		return
	}
	targetID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效用户 ID")
		return
	}
	var req struct {
		Delta  int    `json:"delta" binding:"required"`
		Remark string `json:"remark"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, "请输入有效的调整次数（正数为增加，负数为扣减）")
		return
	}
	newBalance, err := h.quotaSvc().AdminAdjustQuota(c.Request.Context(), targetID, adminID, req.Delta, req.Remark)
	if err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	utils.SuccessResponse(c, "次数余额已调整", gin.H{
		"user_id":     targetID,
		"delta":       req.Delta,
		"paper_quota": newBalance,
	})
}

// AdminGetUserQuotaLedger GET /api/v1/admin/users/:id/quota-ledger
func (h *QuotaHandler) AdminGetUserQuotaLedger(c *gin.Context) {
	targetID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效用户 ID")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "30"))
	balance, _ := h.quotaSvc().GetUserQuota(c.Request.Context(), targetID)
	items, total, err := h.quotaSvc().ListUserLedger(c.Request.Context(), targetID, page, pageSize)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取次数流水失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", gin.H{
		"paper_quota": balance,
		"items":       items,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
	})
}
