package handler

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

type PromoCodeHandler struct{ service *service.PromoCodeService }

const genericPromoRedeemErrorMsg = "卡密无效、已过期或当前不可用"

func respondPromoRedeemError(c *gin.Context, uid uuid.UUID, err error) {
	if errors.Is(err, service.ErrPromoCodeInvalid) ||
		errors.Is(err, service.ErrPromoCodeLimit) ||
		strings.Contains(err.Error(), "单篇体验卡密") {
		log.Printf("[PROMO_REDEEM] denied user=%s reason=%v", uid, err)
		utils.ErrorResponse(c, http.StatusBadRequest, genericPromoRedeemErrorMsg, "")
		return
	}
	utils.ErrorResponse(c, http.StatusInternalServerError, "服务器处理失败，请稍后重试", err.Error())
}

func NewPromoCodeHandler() *PromoCodeHandler {
	return &PromoCodeHandler{service: service.NewPromoCodeService(database.DB)}
}

func (h *PromoCodeHandler) Redeem(c *gin.Context) {
	userID, ok := c.Get("user_id")
	uid, valid := userID.(uuid.UUID)
	if !ok || !valid || uid == uuid.Nil {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	var req struct {
		Code        string `json:"code" binding:"required"`
		ServiceType string `json:"service_type"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请输入有效卡密", err.Error())
		return
	}
	// 自动识别次数充值卡密，或当调用方明确传 quota_pack 时走余额入账逻辑
	kind, found := h.service.LookupCodeKind(c.Request.Context(), req.Code)
	if strings.TrimSpace(req.ServiceType) == "quota_pack" || (found && kind == "quota_pack") {
		res, err := h.service.RedeemQuotaCode(c.Request.Context(), uid, req.Code)
		if err != nil {
			respondPromoRedeemError(c, uid, err)
			return
		}
		utils.SuccessResponse(c, "次数充值成功", gin.H{
			"code_kind":      "quota_pack",
			"grant_id":       res.GrantID,
			"quota_added":    res.QuotaAdded,
			"paper_quota":    res.PaperQuota,
			"remaining_uses": res.RemainingUses,
			"expires_at":     res.ExpiresAt,
		})
		return
	}
	if strings.TrimSpace(req.ServiceType) == "" {
		req.ServiceType = "paper_download"
	}
	grant, remaining, err := h.service.Redeem(c.Request.Context(), uid, req.Code, req.ServiceType)
	if err != nil {
		respondPromoRedeemError(c, uid, err)
		return
	}
	utils.SuccessResponse(c, "体验权益已解锁", gin.H{
		"code_kind": "single_grant", "grant_id": grant.ID, "service_type": grant.ServiceType, "remaining_uses": remaining, "expires_at": grant.ExpiresAt,
	})
}

func (h *PromoCodeHandler) Generate(c *gin.Context) {
	uid, _ := c.Get("user_id")
	adminID, _ := uid.(uuid.UUID)
	var req struct {
		CampaignName string     `json:"campaign_name" binding:"required"`
		CustomCode   string     `json:"custom_code"`
		CodeKind     string     `json:"code_kind"`
		QuotaAmount  int        `json:"quota_amount"`
		Quantity     int        `json:"quantity" binding:"min=0,max=500"`
		ServiceType  string     `json:"service_type"`
		MaxUses      int        `json:"max_uses" binding:"required,min=1"`
		PerUserLimit int        `json:"per_user_limit" binding:"required,min=1"`
		ExpiresAt    *time.Time `json:"expires_at"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	if req.Quantity <= 0 {
		req.Quantity = 1
	}
	if strings.TrimSpace(req.ServiceType) == "" {
		req.ServiceType = "paper_download"
	}
	codes, plain, err := h.service.Generate(c.Request.Context(), adminID, service.GeneratePromoCodesInput{
		CampaignName: req.CampaignName, CustomCode: req.CustomCode, CodeKind: req.CodeKind, QuotaAmount: req.QuotaAmount,
		Quantity: req.Quantity, ServiceType: req.ServiceType,
		MaxUses: req.MaxUses, PerUserLimit: req.PerUserLimit, ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	utils.CreatedResponse(c, "卡密生成成功，明文仅本次返回", gin.H{"items": codes, "codes": plain})
}

func (h *PromoCodeHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	items, total, err := h.service.List(c.Request.Context(), page, pageSize, c.Query("q"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取推广卡密列表失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", gin.H{"items": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *PromoCodeHandler) SetActive(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "无效卡密 ID")
		return
	}
	var req struct {
		IsActive bool `json:"is_active"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	if err := h.service.SetActive(c.Request.Context(), id, req.IsActive); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新推广卡密状态失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "状态已更新", gin.H{"id": id, "is_active": req.IsActive})
}

func (h *PromoCodeHandler) ListGrants(c *gin.Context) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil {
		utils.BadRequest(c, "无效卡密 ID")
		return
	}
	items, err := h.service.ListGrants(c.Request.Context(), id)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取卡密使用记录失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", gin.H{"items": items})
}
