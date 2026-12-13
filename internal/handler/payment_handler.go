package handler

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

// PaymentHandler 支付处理器
type PaymentHandler struct {
	paymentService service.PaymentService
	orderService   service.OrderService
}

// NewPaymentHandler 创建支付处理器实例
func NewPaymentHandler(config *config.Config) *PaymentHandler {
	return &PaymentHandler{
		paymentService: service.NewPaymentService(config),
		orderService:   service.NewOrderService(),
	}
}

// CreatePayment 创建支付记录
func (h *PaymentHandler) CreatePayment(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}
	// 解析请求数据
	var req struct {
		OrderID       uuid.UUID `json:"order_id" binding:"required"`
		PaymentMethod string    `json:"payment_method" binding:"required,oneof=wechat alipay"`
		PaymentType   string    `json:"payment_type"` // wechat: native, jsapi; alipay: page
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	order, err := h.orderService.GetOrderByID(req.OrderID)
	if err != nil || order == nil || order.UserID != userID {
		utils.NotFound(c, "订单不存在")
		return
	}

	// 设置默认支付类型
	if req.PaymentType == "" {
		if req.PaymentMethod == "wechat" {
			req.PaymentType = "native"
		} else {
			req.PaymentType = "auto"
		}
	}

	// 验证支付类型
	validPaymentTypes := map[string][]string{
		"wechat": {"native", "jsapi"},
		"alipay": {"precreate", "wap", "page", "auto"},
	}
	if !contains(validPaymentTypes[req.PaymentMethod], req.PaymentType) {
		utils.BadRequest(c, "invalid payment type")
		return
	}

	clientIP := c.ClientIP()

	payment, paymentParams, err := h.paymentService.CreatePayment(req.OrderID, req.PaymentMethod, req.PaymentType, clientIP)
	if err != nil {
		msg := err.Error()
		// 统一返回清晰中文，避免把底层英文网关错误信息直接甩给用户
		switch {
		case strings.Contains(msg, "未启用"):
			utils.BadRequest(c, msg)
		case strings.Contains(msg, "未配置") || strings.Contains(msg, "incomplete") || strings.Contains(msg, "不完整"):
			utils.BadRequest(c, "支付渠道尚未配置完成，请联系管理员检查后台支付设置")
		case strings.Contains(msg, "order is not in pending"):
			utils.BadRequest(c, "当前订单状态不可支付，请关闭弹窗后重新发起")
		case strings.Contains(msg, "order has expired"):
			utils.BadRequest(c, "订单已过期，请关闭弹窗后重新下单")
		case strings.Contains(msg, "alipay"):
			utils.BadRequest(c, "发起支付宝支付失败，请核对后台支付宝参数或改用推广卡密")
		case strings.Contains(msg, "wechat"):
			utils.BadRequest(c, "发起微信支付失败，请核对后台微信支付配置或改用其他方式")
		default:
			utils.InternalServerError(c, "创建支付请求失败，请稍后重试")
		}
		return
	}

	utils.Created(c, gin.H{
		"payment":        payment,
		"payment_params": paymentParams,
	})
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// GenerateWechatPayment 生成微信支付参数 - 已合并到CreatePayment方法中
func (h *PaymentHandler) GenerateWechatPayment(c *gin.Context) {
	utils.BadRequest(c, "该方法已废弃，请使用CreatePayment")
}

// GenerateAlipayPayment 生成支付宝支付参数 - 已合并到CreatePayment方法中
func (h *PaymentHandler) GenerateAlipayPayment(c *gin.Context) {
	utils.BadRequest(c, "该方法已废弃，请使用CreatePayment")
}

// HandleWechatCallback 处理微信支付回调（自动识别 API v3 JSON 与 V2 XML）
func (h *PaymentHandler) HandleWechatCallback(c *gin.Context) {
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	trimmed := bytes.TrimSpace(data)
	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.Contains(contentType, "json") || bytes.HasPrefix(trimmed, []byte("{")) {
		if err := h.paymentService.HandleWeChatV3Callback(c.Request.Header, data); err != nil {
			log.Printf("[WechatV3Callback] failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"code": "FAIL", "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "成功"})
		return
	}

	// 兼容旧 V2 XML 回调
	result, err := h.paymentService.HandleWeChatCallback(data)
	if err != nil {
		writeWechatCallbackResponse(c, "FAIL", err.Error())
		return
	}
	writeWechatCallbackResponse(c, fmt.Sprint(result["return_code"]), fmt.Sprint(result["return_msg"]))
}

// GetEnabledChannels 公开返回当前启用的扫码支付渠道，前端未开启微信支付时自动隐藏微信选项。
func (h *PaymentHandler) GetEnabledChannels(c *gin.Context) {
	channels := h.paymentService.GetEnabledPaymentChannels()
	utils.SuccessResponse(c, "获取成功", gin.H{
		"channels": channels,
	})
}

// SyncOrderPayment 主动向支付宝/微信查单同步订单支付状态（防回调延迟）。
func (h *PaymentHandler) SyncOrderPayment(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}
	orderID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "invalid order id")
		return
	}
	order, err := h.paymentService.SyncOrderPaymentStatus(orderID, userID)
	if err != nil {
		if strings.Contains(err.Error(), "不存在") {
			utils.NotFound(c, err.Error())
			return
		}
		utils.BadRequest(c, err.Error())
		return
	}
	utils.Success(c, order)
}

func writeWechatCallbackResponse(c *gin.Context, code, message string) {
	type response struct {
		XMLName    xml.Name `xml:"xml"`
		ReturnCode string   `xml:"return_code"`
		ReturnMsg  string   `xml:"return_msg"`
	}
	body, _ := xml.Marshal(response{ReturnCode: code, ReturnMsg: message})
	c.Data(200, "application/xml; charset=utf-8", body)
}

// HandleAlipayCallback 处理支付宝异步通知（须公网 HTTPS，且路由不能要求登录）
// 支付宝要求响应 body 为纯文本 success / fail
func (h *PaymentHandler) HandleAlipayCallback(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		log.Printf("[AlipayCallback] parse form: %v", err)
		c.String(200, "fail")
		return
	}
	params := make(map[string]interface{})
	for k, v := range c.Request.Form {
		if len(v) > 0 {
			params[k] = v[0]
		}
	}
	if err := h.paymentService.HandleAlipayCallback(params); err != nil {
		log.Printf("[AlipayCallback] %v", err)
		c.String(200, "fail")
		return
	}
	c.String(200, "success")
}

// GetPaymentByID 根据ID获取支付记录
func (h *PaymentHandler) GetPaymentByID(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok || userID == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}

	// 解析支付ID
	paymentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "invalid payment id")
		return
	}

	// 获取支付记录并校验订单归属（仅记录所属用户或管理员可查看）
	payment, err := h.paymentService.GetPaymentByID(paymentID)
	if err != nil || payment == nil {
		utils.NotFound(c, "支付记录不存在")
		return
	}

	ownerID := payment.Order.UserID
	if ownerID == uuid.Nil && payment.OrderID != uuid.Nil && h.orderService != nil {
		if order, orderErr := h.orderService.GetOrderByID(payment.OrderID); orderErr == nil && order != nil {
			ownerID = order.UserID
		}
	}
	if ownerID == uuid.Nil || (ownerID != userID && !isAdminRequest(c)) {
		utils.NotFound(c, "支付记录不存在")
		return
	}

	utils.Success(c, payment)
}

func isAdminRequest(c *gin.Context) bool {
	if c == nil {
		return false
	}
	for _, key := range []string{"role", "user_role"} {
		if raw, exists := c.Get(key); exists {
			if role, ok := raw.(string); ok {
				r := strings.ToLower(strings.TrimSpace(role))
				if r == "admin" || r == "super_admin" {
					return true
				}
			}
		}
	}
	return false
}

// GetPayQrCode 获取支付二维码
func (h *PaymentHandler) GetPayQrCode(c *gin.Context) {
	// 解析订单ID
	_, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.BadRequest(c, "invalid order id")
		return
	}

	// 获取支付类型
	payType := c.DefaultQuery("pay_type", "alipay")
	if payType != "wechat" && payType != "alipay" {
		utils.BadRequest(c, "invalid pay_type")
		return
	}

	utils.InternalServerError(c, "GetPayQrCode not implemented yet")
}
