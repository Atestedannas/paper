package service

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PaymentService 支付服务接口
type PaymentService interface {
	CreatePayment(orderID uuid.UUID, paymentMethod string, paymentType string, clientIP string) (*model.PaymentRecord, map[string]interface{}, error)
	HandleWeChatCallback(data []byte) (map[string]interface{}, error)
	HandleWeChatV3Callback(headers http.Header, data []byte) error
	HandleAlipayCallback(data map[string]interface{}) error
	GetEnabledPaymentChannels() map[string]bool
	SyncOrderPaymentStatus(orderID, userID uuid.UUID) (*model.Order, error)
	GetPaymentByID(id uuid.UUID) (*model.PaymentRecord, error)
	GetPaymentByOrderID(orderID uuid.UUID) (*model.PaymentRecord, error)
	GetPaymentByTransactionID(transactionID string) (*model.PaymentRecord, error)
	UpdatePaymentStatus(id uuid.UUID, status string, transactionID string) error
	RefundPayment(paymentID uuid.UUID, amount float64) error
	RefundOrderByOrderID(orderID uuid.UUID, amount float64) error
	GetPaymentStatistics(startDate, endDate time.Time) (map[string]interface{}, error)
}

// ErrRefundInProgress 表示同一笔支付记录已有退款处理中。
var ErrRefundInProgress = errors.New("refund already in progress")

// ErrInvalidOrderAmount 表示订单金额无效（<= 0），禁止发起第三方支付。
var ErrInvalidOrderAmount = errors.New("order amount must be greater than zero")

// paymentService 支付服务实现
type paymentService struct {
	config               *config.Config
	wechatNativeService  *WechatNativeService
	wechatV3Service      *WechatV3NativeService
	alipayPagePayService *AlipayPagePayService
	// refundExecutor 仅用于测试注入，为 nil 时调用真实支付渠道退款接口。
	refundExecutor func(payment *model.PaymentRecord, refundNo string, amount float64) error
	// finalizeRefundHook 仅用于测试注入，模拟阶段 3 终态回写事务失败。
	finalizeRefundHook func(tx *gorm.DB) error
}

// NewPaymentService 创建支付服务实例
func NewPaymentService(config *config.Config) PaymentService {
	return &paymentService{
		config:               config,
		wechatNativeService:  NewWechatNativeService(config),
		wechatV3Service:      NewWechatV3NativeService(config),
		alipayPagePayService: NewAlipayPagePayService(config),
	}
}

// CreatePayment 创建支付记录（幂等：同订单存在 pending 记录则复用）
func (s *paymentService) CreatePayment(orderID uuid.UUID, paymentMethod string, paymentType string, clientIP string) (*model.PaymentRecord, map[string]interface{}, error) {
	orderService := NewOrderService()
	order, err := orderService.GetOrderByID(orderID)
	if err != nil {
		return nil, nil, err
	}

	if order.TotalAmount <= 0 {
		return nil, nil, ErrInvalidOrderAmount
	}

	if order.PaymentStatus != "pending" || order.OrderStatus != "created" {
		return nil, nil, errors.New("order is not in pending state")
	}

	if time.Now().After(order.ExpiredAt) {
		orderService.UpdateOrderStatus(orderID, "cancelled", "expired")
		return nil, nil, errors.New("order has expired")
	}

	// 事务行锁防并发重复创建/切渠道导致的唯一索引冲突
	var existing model.PaymentRecord
	var switchedFrom string
	var createdNew bool
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		var lockedOrder model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&lockedOrder, "id = ?", orderID).Error; err != nil {
			return err
		}
		if lockedOrder.TotalAmount <= 0 {
			return ErrInvalidOrderAmount
		}
		if lockedOrder.PaymentStatus != "pending" || lockedOrder.OrderStatus != "created" {
			return errors.New("order is not in pending state")
		}
		if time.Now().After(lockedOrder.ExpiredAt) {
			return errors.New("order has expired")
		}
		if err := tx.Where("order_id = ? AND payment_status = 'pending'", orderID).First(&existing).Error; err == nil {
			if existing.PaymentMethod != paymentMethod {
				switchedFrom = existing.PaymentMethod
				if err := tx.Model(&existing).Updates(map[string]interface{}{
					"payment_method": paymentMethod,
					"updated_at":     time.Now(),
				}).Error; err != nil {
					return err
				}
				if err := tx.Model(&lockedOrder).Update("payment_method", paymentMethod).Error; err != nil {
					return err
				}
				existing.PaymentMethod = paymentMethod
			}
			order = &lockedOrder
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// 若该订单已有非 pending 的记录，直接返回冲突提示
		var anyRecord model.PaymentRecord
		if err := tx.Where("order_id = ?", orderID).First(&anyRecord).Error; err == nil {
			if anyRecord.PaymentStatus == "success" {
				return errors.New("order is not in pending state")
			}
			// 复用 failed 记录切回 pending
			if err := tx.Model(&anyRecord).Updates(map[string]interface{}{
				"payment_method": paymentMethod,
				"payment_status": "pending",
				"updated_at":     time.Now(),
			}).Error; err != nil {
				return err
			}
			anyRecord.PaymentMethod = paymentMethod
			anyRecord.PaymentStatus = "pending"
			existing = anyRecord
			order = &lockedOrder
			return nil
		}

		newID := uuid.New()
		existing = model.PaymentRecord{
			ID:            newID,
			OrderID:       orderID,
			TransactionID: "PENDING_" + newID.String(),
			PaymentAmount: lockedOrder.TotalAmount,
			PaymentMethod: paymentMethod,
			PaymentStatus: "pending",
			ExtraData:     "{}",
			CreatedAt:     time.Now(),
			UpdatedAt:     time.Now(),
		}
		if err := tx.Create(&existing).Error; err != nil {
			return err
		}
		createdNew = true
		order = &lockedOrder
		return nil
	}); err != nil {
		if errors.Is(err, errors.New("order has expired")) || err.Error() == "order has expired" {
			_ = orderService.UpdateOrderStatus(orderID, "cancelled", "expired")
		}
		return nil, nil, err
	}

	if switchedFrom != "" {
		if closeErr := s.closePendingProviderOrder(switchedFrom, order.OrderNo); closeErr != nil {
			log.Printf("[PaymentService] close previous %s order %s ignored: %v", switchedFrom, order.OrderNo, closeErr)
		}
	}

	paymentParams, err := s.generatePaymentParams(&existing, order, clientIP, paymentMethod, paymentType)
	if err != nil {
		if createdNew {
			// 下单失败时清理刚创建的空占位支付记录，避免污染后续切换支付渠道
			_ = database.DB.Delete(&existing).Error
		}
		return nil, nil, err
	}

	return &existing, paymentParams, nil
}

func (s *paymentService) closePendingProviderOrder(paymentMethod, orderNo string) error {
	switch paymentMethod {
	case "wechat":
		if s.wechatV3Service != nil && s.wechatV3Service.IsReadyForV3() {
			return s.wechatV3Service.CloseOrder(orderNo)
		}
		return s.wechatNativeService.CloseOrder(orderNo)
	case "alipay":
		return s.alipayPagePayService.CloseTrade(orderNo)
	default:
		return fmt.Errorf("unsupported payment method %q", paymentMethod)
	}
}

// generatePaymentParams 使用本次请求的 paymentMethod（避免复用 pending 记录时仍走旧的微信/支付宝分支）
func (s *paymentService) generatePaymentParams(payment *model.PaymentRecord, order *model.Order, clientIP string, paymentMethod string, paymentType string) (map[string]interface{}, error) {
	switch paymentMethod {
	case "wechat":
		return s.generateWeChatPaymentParams(payment, order, clientIP, paymentType)
	case "alipay":
		return s.generateAlipayPaymentParams(payment, order, paymentType)
	default:
		return nil, errors.New("unsupported payment method")
	}
}

// generateWeChatPaymentParams 生成微信支付参数（优先 API v3，未配 v3 时兼容 V2）
func (s *paymentService) generateWeChatPaymentParams(payment *model.PaymentRecord, order *model.Order, clientIP string, paymentType string) (map[string]interface{}, error) {
	switch paymentType {
	case "native":
		var codeURL string
		if s.wechatV3Service != nil {
			v3Cfg, _ := s.wechatV3Service.ResolveConfig()
			if v3Cfg != nil && !v3Cfg.Enabled && !s.wechatV3Service.IsLegacyV2Fallback() {
				return nil, errors.New("微信支付未启用")
			}
			if s.wechatV3Service.IsReadyForV3() {
				u, err := s.wechatV3Service.CreateNativeOrder(order, order.TotalAmount)
				if err != nil {
					return nil, fmt.Errorf("failed to create wechat v3 native order: %w", err)
				}
				codeURL = u
			} else if !s.wechatV3Service.IsLegacyV2Fallback() {
				return nil, errors.New("微信支付 API v3 参数未配置完整，请前往后台支付设置填写")
			}
		}
		if codeURL == "" {
			result, err := s.wechatNativeService.CreateNativePayOrder(order, payment.ID.String(), clientIP, order.TotalAmount)
			if err != nil {
				return nil, fmt.Errorf("failed to create wechat native order: %w", err)
			}
			codeURL = result.CodeURL
		}

		qrCodeURL, qrErr := GenerateQRCodeDataURL(codeURL, 256)
		if qrErr != nil || qrCodeURL == "" {
			qrCodeURL = s.wechatNativeService.GenerateQRCodeImageURL(codeURL, 256)
		}

		return map[string]interface{}{
			"payment_type": "native",
			"code_url":     codeURL,
			"qr_code_url":  qrCodeURL,
			"trade_type":   "NATIVE",
			"order_no":     order.OrderNo,
			"total_amount": order.TotalAmount,
		}, nil
	case "jsapi":
		nonceStr := fmt.Sprintf("nonce_%d", time.Now().UnixNano())
		params := map[string]interface{}{
			"appid":            s.config.Wechat.AppID,
			"mch_id":           s.config.Wechat.MchID,
			"nonce_str":        nonceStr,
			"body":             fmt.Sprintf("购买%s会员", order.MemberLevel.LevelName),
			"out_trade_no":     payment.ID.String(),
			"total_fee":        int(math.Round(order.TotalAmount * 100)),
			"spbill_create_ip": clientIP,
			"notify_url":       s.config.Wechat.NotifyURL,
			"trade_type":       "JSAPI",
		}

		sign, err := s.generateWeChatSignFromMap(params)
		if err != nil {
			return nil, fmt.Errorf("failed to generate wechat sign: %w", err)
		}
		params["sign"] = sign

		prepayID := fmt.Sprintf("wx%d", time.Now().Unix())

		jsapiParams := map[string]interface{}{
			"appId":     s.config.Wechat.AppID,
			"timeStamp": fmt.Sprintf("%d", time.Now().Unix()),
			"nonceStr":  nonceStr,
			"package":   fmt.Sprintf("prepay_id=%s", prepayID),
			"signType":  "MD5",
			"paySign":   sign,
		}

		return map[string]interface{}{
			"payment_type": "jsapi",
			"params":       jsapiParams,
			"order_no":     order.OrderNo,
			"total_amount": order.TotalAmount,
		}, nil
	default:
		return nil, errors.New("unsupported wechat payment type")
	}
}

// generateWeChatSignFromMap 从map生成微信签名
func (s *paymentService) generateWeChatSignFromMap(params map[string]interface{}) (string, error) {
	stringParams := make(map[string]string)
	for k, v := range params {
		stringParams[k] = fmt.Sprintf("%v", v)
	}
	return s.wechatNativeService.GenerateSign(stringParams), nil
}

// generateWeChatSign 生成微信支付签名
func (s *paymentService) generateWeChatSign(params map[string]interface{}) (string, error) {
	return s.generateWeChatSignFromMap(params)
}

// verifyWeChatSign 验证微信支付签名
func (s *paymentService) verifyWeChatSign(params map[string]interface{}) error {
	if strings.TrimSpace(s.config.Wechat.ApiKey) == "" {
		return errors.New("wechat API key is not configured")
	}
	stringParams := make(map[string]string, len(params))
	for key, value := range params {
		stringParams[key] = fmt.Sprint(value)
	}
	provided := strings.ToUpper(strings.TrimSpace(stringParams["sign"]))
	if provided == "" {
		return errors.New("missing sign")
	}
	expected := s.wechatNativeService.GenerateSign(stringParams)
	if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		return errors.New("invalid sign")
	}
	return nil
}

// generateAlipayPaymentParams 生成支付宝支付参数
func (s *paymentService) generateAlipayPaymentParams(payment *model.PaymentRecord, order *model.Order, paymentType string) (map[string]interface{}, error) {
	switch paymentType {
	case "precreate":
		qrContent, err := s.alipayPagePayService.CreateTradePrecreate(order, order.TotalAmount)
		if err != nil {
			return nil, fmt.Errorf("支付宝当面付创建失败: %w", err)
		}
		qrCodeURL := s.alipayPagePayService.GenerateQRCodeImageURL(qrContent, 256)
		return map[string]interface{}{
			"payment_type": "precreate",
			"qr_content":   qrContent,
			"qr_code_url":  qrCodeURL,
			"order_no":     order.OrderNo,
			"total_amount": order.TotalAmount,
		}, nil
	case "wap":
		paymentURL, err := s.alipayPagePayService.CreateTradeWapPay(order, order.TotalAmount)
		if err != nil {
			return nil, fmt.Errorf("支付宝手机网站支付创建失败: %w", err)
		}
		qrCodeURL := s.alipayPagePayService.GenerateQRCodeImageURL(paymentURL, 256)
		return map[string]interface{}{
			"payment_type": "wap",
			"payment_url":  paymentURL,
			"qr_content":   paymentURL,
			"qr_code_url":  qrCodeURL,
			"order_no":     order.OrderNo,
			"total_amount": order.TotalAmount,
		}, nil
	case "page":
		paymentURL, err := s.alipayPagePayService.CreateTradePagePay(order, order.TotalAmount)
		if err != nil {
			return nil, fmt.Errorf("支付宝页面支付创建失败: %w", err)
		}
		return map[string]interface{}{
			"payment_type": "page",
			"payment_url":  paymentURL,
			"order_no":     order.OrderNo,
			"total_amount": order.TotalAmount,
		}, nil
	case "auto":
		result, preErr := s.generateAlipayPaymentParams(payment, order, "precreate")
		if preErr == nil {
			return result, nil
		}
		log.Printf("[AlipayAuto] precreate 失败: %v，降级到 page 模式", preErr)
		pageResult, pageErr := s.generateAlipayPaymentParams(payment, order, "page")
		if pageErr != nil {
			return nil, pageErr
		}
		return pageResult, nil
	default:
		return nil, errors.New("unsupported alipay payment type")
	}
}

// verifyAlipaySign 验证支付宝异步通知签名（需配置开放平台「支付宝公钥」，非应用公钥）
func (s *paymentService) verifyAlipaySign(params map[string]interface{}) error {
	strParams := make(map[string]string)
	for k, v := range params {
		switch val := v.(type) {
		case string:
			strParams[k] = val
		case []string:
			if len(val) > 0 {
				strParams[k] = val[0]
			}
		default:
			strParams[k] = fmt.Sprintf("%v", v)
		}
	}
	sign := strParams["sign"]
	if sign == "" {
		return fmt.Errorf("missing sign")
	}
	return s.alipayPagePayService.VerifySign(strParams, sign)
}

// HandleWeChatV3Callback 处理微信支付 API v3 加密 JSON 异步回调。
func (s *paymentService) HandleWeChatV3Callback(headers http.Header, data []byte) error {
	if s.wechatV3Service == nil {
		return errors.New("wechat v3 service unavailable")
	}
	tx, err := s.wechatV3Service.VerifyAndDecryptCallback(headers, data)
	if err != nil {
		return err
	}
	if tx.TradeState != "SUCCESS" {
		return fmt.Errorf("wechat v3 callback trade_state=%s", tx.TradeState)
	}
	cfg, _ := s.wechatV3Service.ResolveConfig()
	if cfg != nil && cfg.AppID != "" && tx.AppID != cfg.AppID {
		return errors.New("wechat v3 appid mismatch")
	}
	if cfg != nil && cfg.MchID != "" && tx.MchID != cfg.MchID {
		return errors.New("wechat v3 mchid mismatch")
	}
	payment, err := s.resolvePaymentByOutTradeNo(tx.OutTradeNo)
	if err != nil {
		return err
	}
	if tx.Amount.Total > 0 && tx.Amount.Total != int64(math.Round(payment.PaymentAmount*100)) {
		return errors.New("wechat v3 payment amount mismatch")
	}
	return s.markPaymentAndOrderPaid(payment.ID, payment.OrderID, tx.TransactionID)
}

// GetEnabledPaymentChannels 返回后台已启用且配置完整的支付渠道状态。
func (s *paymentService) GetEnabledPaymentChannels() map[string]bool {
	alipayEnabled := s.alipayPagePayService != nil && s.alipayPagePayService.IsEnabledAndComplete()
	wechatEnabled := s.wechatV3Service != nil && (s.wechatV3Service.IsReadyForV3() || s.wechatV3Service.IsLegacyV2Fallback())
	return map[string]bool{
		"alipay": alipayEnabled,
		"wechat": wechatEnabled,
	}
}

// SyncOrderPaymentStatus 主动向支付渠道查询订单并同步本地支付状态（防止异步回调延迟）。
func (s *paymentService) SyncOrderPaymentStatus(orderID, userID uuid.UUID) (*model.Order, error) {
	orderService := NewOrderService()
	order, err := orderService.GetOrderByID(orderID)
	if err != nil || order == nil || order.UserID != userID {
		return nil, errors.New("订单不存在")
	}
	if order.PaymentStatus == "paid" {
		if order.ServiceType == OrderServiceQuotaPackage && order.UsedAt == nil {
			if _, _, err := NewQuotaService(database.DB).CreditQuotaForPaidOrder(context.Background(), order.ID); err != nil {
				log.Printf("[PaymentService] retry credit quota package order=%s failed: %v", order.ID, err)
			}
			return orderService.GetOrderByID(orderID)
		}
		return order, nil
	}

	switch order.PaymentMethod {
	case "alipay":
		if s.alipayPagePayService == nil {
			return order, nil
		}
		q, err := s.alipayPagePayService.QueryTrade(order.OrderNo)
		if err != nil {
			return nil, err
		}
		if q.AlipayTradeQueryResponse.TradeStatus == "TRADE_SUCCESS" || q.AlipayTradeQueryResponse.TradeStatus == "TRADE_FINISHED" {
			paymentID := uuid.Nil
			if p, pErr := s.resolvePaymentByOutTradeNo(order.OrderNo); pErr == nil && p != nil {
				paymentID = p.ID
			}
			if err := s.markPaymentAndOrderPaid(paymentID, order.ID, q.AlipayTradeQueryResponse.TradeNo); err != nil {
				return nil, err
			}
			return orderService.GetOrderByID(orderID)
		}
	case "wechat":
		if s.wechatV3Service != nil && s.wechatV3Service.IsReadyForV3() {
			tx, err := s.wechatV3Service.QueryOrder(order.OrderNo)
			if err != nil {
				return nil, err
			}
			if tx.TradeState == "SUCCESS" {
				paymentID := uuid.Nil
				if p, pErr := s.resolvePaymentByOutTradeNo(order.OrderNo); pErr == nil && p != nil {
					paymentID = p.ID
				}
				if err := s.markPaymentAndOrderPaid(paymentID, order.ID, tx.TransactionID); err != nil {
					return nil, err
				}
				return orderService.GetOrderByID(orderID)
			}
		} else if s.wechatNativeService != nil {
			q, err := s.wechatNativeService.QueryOrder(order.OrderNo)
			if err != nil {
				return nil, err
			}
			if q.TradeState == "SUCCESS" {
				paymentID := uuid.Nil
				if p, pErr := s.resolvePaymentByOutTradeNo(order.OrderNo); pErr == nil && p != nil {
					paymentID = p.ID
				}
				if err := s.markPaymentAndOrderPaid(paymentID, order.ID, q.TransactionID); err != nil {
					return nil, err
				}
				return orderService.GetOrderByID(orderID)
			}
		}
	}

	return order, nil
}

// HandleWeChatCallback 处理微信支付回调
func (s *paymentService) HandleWeChatCallback(data []byte) (map[string]interface{}, error) {
	callbackData, err := parseWechatCallbackXML(data)
	if err != nil {
		return nil, err
	}
	if err := s.verifyWeChatSign(callbackData); err != nil {
		return nil, fmt.Errorf("wechat signature verification failed: %w", err)
	}
	if callbackData["return_code"] != "SUCCESS" || callbackData["result_code"] != "SUCCESS" {
		return nil, fmt.Errorf("wechat callback reported failure: %v", callbackData["return_msg"])
	}
	if callbackData["appid"] != s.config.Wechat.AppID || callbackData["mch_id"] != s.config.Wechat.MchID {
		return nil, errors.New("wechat merchant identity mismatch")
	}
	payment, err := s.resolvePaymentByOutTradeNo(fmt.Sprint(callbackData["out_trade_no"]))
	if err != nil {
		return nil, err
	}
	totalFee, err := strconv.ParseInt(fmt.Sprint(callbackData["total_fee"]), 10, 64)
	if err != nil || totalFee != int64(math.Round(payment.PaymentAmount*100)) {
		return nil, errors.New("wechat payment amount mismatch")
	}
	if err := s.markPaymentAndOrderPaid(payment.ID, payment.OrderID, fmt.Sprint(callbackData["transaction_id"])); err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"return_code": "SUCCESS",
		"return_msg":  "OK",
	}, nil
}

func parseWechatCallbackXML(data []byte) (map[string]interface{}, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	values := make(map[string]interface{})
	var field string
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid wechat callback XML: %w", err)
		}
		switch value := token.(type) {
		case xml.Directive:
			return nil, errors.New("XML directives are not allowed")
		case xml.StartElement:
			if value.Name.Local != "xml" {
				field = value.Name.Local
			}
		case xml.CharData:
			if field != "" {
				values[field] = strings.TrimSpace(string(value))
			}
		case xml.EndElement:
			if value.Name.Local == field {
				field = ""
			}
		}
	}
	if len(values) == 0 {
		return nil, errors.New("empty wechat callback")
	}
	return values, nil
}

// resolvePaymentByOutTradeNo out_trade_no 为订单号（ORD…）或支付记录 UUID
func (s *paymentService) resolvePaymentByOutTradeNo(outTradeNo string) (*model.PaymentRecord, error) {
	if outTradeNo == "" {
		return nil, fmt.Errorf("empty out_trade_no")
	}
	if paymentID, err := uuid.Parse(outTradeNo); err == nil {
		return s.GetPaymentByID(paymentID)
	}
	orderSvc := NewOrderService()
	order, err := orderSvc.GetOrderByOrderNo(outTradeNo)
	if err != nil {
		return nil, err
	}
	var payment model.PaymentRecord
	if err := database.DB.Preload("Order").Where("order_id = ? AND payment_status = ?", order.ID, "pending").
		Order("created_at DESC").First(&payment).Error; err != nil {
		if err := database.DB.Preload("Order").Where("order_id = ?", order.ID).Order("created_at DESC").First(&payment).Error; err != nil {
			return nil, err
		}
	}
	return &payment, nil
}

// HandleAlipayCallback 处理支付宝支付回调（返回 error，由 Handler 写 success/fail 明文）
func (s *paymentService) HandleAlipayCallback(data map[string]interface{}) error {
	log.Printf("[AlipayCallback] 收到支付宝回调: trade_status=%v, out_trade_no=%v, trade_no=%v",
		data["trade_status"], data["out_trade_no"], data["trade_no"])

	if err := s.verifyAlipaySign(data); err != nil {
		log.Printf("[AlipayCallback] 验签失败: %v", err)
		return fmt.Errorf("alipay signature verification failed: %w", err)
	}
	log.Printf("[AlipayCallback] 验签成功")

	tradeStatus, _ := data["trade_status"].(string)
	outTradeNo, _ := data["out_trade_no"].(string)
	tradeNo, _ := data["trade_no"].(string)

	payment, err := s.resolvePaymentByOutTradeNo(outTradeNo)
	if err != nil {
		log.Printf("[AlipayCallback] 根据订单号 %s 查找支付记录失败: %v", outTradeNo, err)
		return err
	}
	if fmt.Sprint(data["app_id"]) != s.alipayPagePayService.effectiveAppID() {
		return errors.New("alipay app identity mismatch")
	}
	totalAmount, err := strconv.ParseFloat(fmt.Sprint(data["total_amount"]), 64)
	if err != nil || math.Abs(totalAmount-payment.PaymentAmount) > 0.001 {
		return errors.New("alipay payment amount mismatch")
	}
	paymentID := payment.ID
	log.Printf("[AlipayCallback] 找到支付记录: paymentID=%s, orderID=%s", paymentID, payment.OrderID)

	if tradeStatus == "TRADE_SUCCESS" || tradeStatus == "TRADE_FINISHED" {
		if err := s.markPaymentAndOrderPaid(paymentID, payment.OrderID, tradeNo); err != nil {
			log.Printf("[AlipayCallback] 原子标记支付与订单成功失败: %v", err)
			return err
		}
		log.Printf("[AlipayCallback] 支付成功，订单 %s 已更新为 paid", payment.OrderID)
		return nil
	}

	log.Printf("[AlipayCallback] 支付未成功，trade_status=%s", tradeStatus)
	if err := s.UpdatePaymentStatus(paymentID, "failed", tradeNo); err != nil {
		return err
	}
	orderService := NewOrderService()
	if err := orderService.UpdateOrderStatus(payment.OrderID, "failed", "failed"); err != nil {
		return err
	}
	return nil
}

// GetPaymentByID 根据ID获取支付记录
func (s *paymentService) GetPaymentByID(id uuid.UUID) (*model.PaymentRecord, error) {
	var payment model.PaymentRecord
	if err := database.DB.Preload("Order").First(&payment, id).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// GetPaymentByOrderID 根据订单ID获取支付记录
func (s *paymentService) GetPaymentByOrderID(orderID uuid.UUID) (*model.PaymentRecord, error) {
	var payment model.PaymentRecord
	if err := database.DB.Preload("Order").Where("order_id = ?", orderID).First(&payment).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// GetPaymentByTransactionID 根据交易ID获取支付记录
func (s *paymentService) GetPaymentByTransactionID(transactionID string) (*model.PaymentRecord, error) {
	var payment model.PaymentRecord
	if err := database.DB.Preload("Order").Where("transaction_id = ?", transactionID).First(&payment).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// markPaymentAndOrderPaid 在单个数据库事务与行锁内原子更新支付记录与订单状态（严格幂等，并发回调+查单安全）。
// 同时允许已确认实付的回调将临界刚过期的 cancelled/expired 订单恢复为 completed/paid。
func (s *paymentService) markPaymentAndOrderPaid(paymentID, orderID uuid.UUID, transactionID string) error {
	now := time.Now()
	var isMemberOrder bool
	var isQuotaPackageOrder bool
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, "id = ?", orderID).Error; err != nil {
			return err
		}
		if order.MemberLevelID != uuid.Nil {
			isMemberOrder = true
		}
		if order.ServiceType == OrderServiceQuotaPackage {
			isQuotaPackageOrder = true
		}

		if paymentID != uuid.Nil {
			var payment model.PaymentRecord
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&payment, "id = ?", paymentID).Error; err != nil {
				return err
			}
			if payment.PaymentStatus != "success" {
				if payment.PaymentStatus != "pending" && payment.PaymentStatus != "failed" {
					return fmt.Errorf("invalid payment status transition: %s -> success", payment.PaymentStatus)
				}
				updates := map[string]interface{}{
					"payment_status": "success",
					"payment_time":   now,
					"updated_at":     now,
				}
				if strings.TrimSpace(transactionID) != "" {
					updates["transaction_id"] = transactionID
				}
				if err := tx.Model(&payment).Updates(updates).Error; err != nil {
					return err
				}
			}
		}

		if order.OrderStatus == "completed" && order.PaymentStatus == "paid" {
			return nil
		}
		if !validOrderTransition(order.OrderStatus, "completed", order.PaymentStatus, "paid") {
			return fmt.Errorf("invalid order status transition: %s/%s -> completed/paid", order.OrderStatus, order.PaymentStatus)
		}
		if order.OrderStatus == "cancelled" || order.PaymentStatus == "expired" {
			log.Printf("[PaymentService] recovering late-confirmed paid order id=%s prev=%s/%s tx=%s", order.ID, order.OrderStatus, order.PaymentStatus, transactionID)
		}
		return tx.Model(&order).Updates(map[string]interface{}{
			"order_status":   "completed",
			"payment_status": "paid",
			"updated_at":     now,
		}).Error
	})
	if err != nil {
		return err
	}

	if isQuotaPackageOrder {
		if _, _, creditErr := NewQuotaService(database.DB).CreditQuotaForPaidOrder(context.Background(), orderID); creditErr != nil {
			return creditErr
		}
	}
	if isMemberOrder {
		// 复用 OrderService 的幂等会员开通/续费逻辑（基于 used_at 原子认领）
		return NewOrderService().UpdateOrderStatus(orderID, "completed", "paid")
	}
	return nil
}

// UpdatePaymentStatus 更新支付状态
func (s *paymentService) UpdatePaymentStatus(id uuid.UUID, status string, transactionID string) error {
	var current model.PaymentRecord
	if err := database.DB.First(&current, "id = ?", id).Error; err != nil {
		return err
	}
	if current.PaymentStatus == status {
		return nil
	}
	allowed := (current.PaymentStatus == "pending" && (status == "success" || status == "failed")) ||
		(current.PaymentStatus == "failed" && status == "success") ||
		(current.PaymentStatus == "success" && status == "refunded")
	if !allowed {
		return fmt.Errorf("invalid payment status transition: %s -> %s", current.PaymentStatus, status)
	}
	updates := map[string]interface{}{
		"payment_status": status,
		"transaction_id": transactionID,
		"payment_time":   time.Now(),
		"updated_at":     time.Now(),
	}

	result := database.DB.Model(&model.PaymentRecord{}).
		Where("id = ? AND payment_status = ?", id, current.PaymentStatus).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var refreshed model.PaymentRecord
		if err := database.DB.Select("payment_status").First(&refreshed, "id = ?", id).Error; err == nil && refreshed.PaymentStatus == status {
			return nil
		}
		return errors.New("payment status changed concurrently")
	}
	return nil
}

// stableRefundNo 为单笔支付记录生成固定且无时间戳漂移的幂等退款单号。
func stableRefundNo(paymentID uuid.UUID) string {
	return "RF_" + strings.ReplaceAll(paymentID.String(), "-", "")
}

// RefundPayment 退款（行锁 + 原子状态占位 + 稳定幂等退款单号 + 终态回写重试与重放，避免并发重复退款与卡死在 processing）
func (s *paymentService) RefundPayment(paymentID uuid.UUID, amount float64) error {
	var payment model.PaymentRecord
	var refundNo string
	skipGateway := false
	now := time.Now()

	// 阶段 1：事务行锁 + 原子 CAS 占位，提交后释放数据库锁再发起外部网络请求。
	// 若上次渠道已退款成功但本地终态回写失败（refund_status == "gateway_succeeded"），直接跳过渠道调用重放阶段 3。
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Preload("Order").
			First(&payment, "id = ?", paymentID).Error; err != nil {
			return err
		}
		if payment.PaymentStatus != "success" {
			return errors.New("payment is not in success state")
		}
		if payment.RefundStatus == "processing" {
			return ErrRefundInProgress
		}
		refundNo = strings.TrimSpace(payment.RefundNo)
		if refundNo == "" {
			refundNo = stableRefundNo(payment.ID)
		}
		if payment.RefundStatus == "gateway_succeeded" {
			skipGateway = true
			return nil
		}
		if amount <= 0 || amount > payment.PaymentAmount {
			return errors.New("invalid refund amount")
		}

		res := tx.Model(&model.PaymentRecord{}).
			Where("id = ? AND payment_status = ? AND (refund_status IS NULL OR refund_status IN (?, ?))", payment.ID, "success", "", "failed").
			Updates(map[string]interface{}{
				"refund_no":     refundNo,
				"refund_status": "processing",
				"updated_at":    now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrRefundInProgress
		}
		payment.RefundNo = refundNo
		payment.RefundStatus = "processing"
		return nil
	})
	if err != nil {
		return err
	}

	// 阶段 2：调用外部支付渠道（含 panic 保护，避免卡死在 processing 状态）。
	if !skipGateway {
		if refundErr := s.executeGatewayRefund(&payment, refundNo, amount); refundErr != nil {
			// 保留 refund_no 以便后续重试复用同一个幂等单号。
			if updateErr := database.DB.Model(&model.PaymentRecord{}).
				Where("id = ? AND refund_status = ?", payment.ID, "processing").
				Updates(map[string]interface{}{
					"refund_status": "failed",
					"updated_at":    time.Now(),
				}).Error; updateErr != nil {
				log.Printf("[PaymentService] mark refund failed error payment=%s err=%v", payment.ID, updateErr)
			}
			return refundErr
		}
	}

	// 阶段 3：事务回写支付与订单为 refunded 终态，并同步作废该订单关联的下载授权。
	// 若遇瞬时 DB 抖动最多短重试 3 次；仍失败则标记为 gateway_succeeded，允许后续安全重放而不二次调用支付渠道。
	var finalErr error
	backoffs := []time.Duration{0, 50 * time.Millisecond, 100 * time.Millisecond}
	for attempt, wait := range backoffs {
		if wait > 0 {
			time.Sleep(wait)
		}
		if finalErr = s.finalizeRefundLocally(payment.ID, payment.OrderID, refundNo); finalErr == nil {
			return nil
		}
		log.Printf("[PaymentService] finalize refund attempt %d/%d failed payment=%s refund_no=%s err=%v", attempt+1, len(backoffs), payment.ID, refundNo, finalErr)
	}

	log.Printf("[PaymentService] CRITICAL: gateway refund succeeded but local finalize failed payment=%s order=%s refund_no=%s err=%v",
		payment.ID, payment.OrderID, refundNo, finalErr)
	if !skipGateway {
		if markErr := database.DB.Model(&model.PaymentRecord{}).
			Where("id = ? AND refund_status = ?", payment.ID, "processing").
			Updates(map[string]interface{}{
				"refund_status": "gateway_succeeded",
				"refund_no":     refundNo,
				"updated_at":    time.Now(),
			}).Error; markErr != nil {
			log.Printf("[PaymentService] mark gateway_succeeded failed payment=%s refund_no=%s err=%v", payment.ID, refundNo, markErr)
		}
	}
	return fmt.Errorf("渠道已退款成功但本地状态回写失败（退款单号 %s），请稍后重试同步终态，不会重复扣款: %w", refundNo, finalErr)
}

func (s *paymentService) finalizeRefundLocally(paymentID, orderID uuid.UUID, refundNo string) error {
	finishTime := time.Now()
	return database.DB.Transaction(func(tx *gorm.DB) error {
		if s.finalizeRefundHook != nil {
			if err := s.finalizeRefundHook(tx); err != nil {
				return err
			}
		}
		if err := tx.Model(&model.PaymentRecord{}).
			Where("id = ?", paymentID).
			Updates(map[string]interface{}{
				"payment_status": "refunded",
				"refund_no":      refundNo,
				"refund_status":  "succeeded",
				"updated_at":     finishTime,
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Order{}).
			Where("id = ?", orderID).
			Updates(map[string]interface{}{
				"order_status":   "refunded",
				"payment_status": "refunded",
				"updated_at":     finishTime,
			}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&model.DownloadGrant{}) {
			if err := tx.Where("ref_id = ? AND source = ?", orderID, model.DownloadSourceOrder).
				Delete(&model.DownloadGrant{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RefundOrderByOrderID 按订单 ID 发起原路退款；amount <= 0 时默认退全额。
func (s *paymentService) RefundOrderByOrderID(orderID uuid.UUID, amount float64) error {
	var payment model.PaymentRecord
	if err := database.DB.First(&payment, "order_id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("该订单无在线支付记录，无法自动原路退款（人工标记已支付的订单请线下处理）")
		}
		return err
	}
	if amount <= 0 {
		amount = payment.PaymentAmount
	}
	return s.RefundPayment(payment.ID, amount)
}

func (s *paymentService) executeGatewayRefund(payment *model.PaymentRecord, refundNo string, amount float64) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[PaymentService] gateway refund panic recovered payment=%s refundNo=%s panic=%v\n%s", payment.ID, refundNo, r, debug.Stack())
			err = fmt.Errorf("gateway refund panic: %v", r)
		}
	}()

	if s.refundExecutor != nil {
		return s.refundExecutor(payment, refundNo, amount)
	}

	switch payment.PaymentMethod {
	case "wechat":
		if s.wechatV3Service != nil && s.wechatV3Service.IsReadyForV3() {
			return s.wechatV3Service.RefundOrder(payment.Order.OrderNo, refundNo, amount, payment.PaymentAmount)
		}
		result, callErr := s.wechatNativeService.RefundOrderWithNo(&payment.Order, refundNo, amount, payment.TransactionID)
		if callErr != nil {
			return callErr
		}
		if result.ResultCode != "SUCCESS" {
			return fmt.Errorf("wechat refund failed: %s", result.ReturnMsg)
		}
		return nil
	case "alipay":
		result, callErr := s.alipayPagePayService.RefundTradeWithNo(payment.Order.OrderNo, refundNo, amount)
		if callErr != nil {
			return callErr
		}
		if result.AlipayTradeRefundResponse.RefundAmount == "" {
			return errors.New("alipay refund was not confirmed")
		}
		return nil
	default:
		return errors.New("unsupported payment method")
	}
}

// GetPaymentStatistics 获取支付统计信息（单次条件聚合查询，修复除零 NaN）。
func (s *paymentService) GetPaymentStatistics(startDate, endDate time.Time) (map[string]interface{}, error) {
	type paymentAggRow struct {
		TotalPayments   int64   `gorm:"column:total_payments"`
		SuccessPayments int64   `gorm:"column:success_payments"`
		FailedPayments  int64   `gorm:"column:failed_payments"`
		TotalAmount     float64 `gorm:"column:total_amount"`
	}
	var agg paymentAggRow
	if err := database.DB.Model(&model.PaymentRecord{}).
		Select(
			"COUNT(*) AS total_payments, "+
				"COALESCE(SUM(CASE WHEN payment_status = ? THEN 1 ELSE 0 END), 0) AS success_payments, "+
				"COALESCE(SUM(CASE WHEN payment_status = ? THEN 1 ELSE 0 END), 0) AS failed_payments, "+
				"COALESCE(SUM(CASE WHEN payment_status = ? THEN payment_amount ELSE 0 END), 0) AS total_amount",
			"success", "failed", "success",
		).
		Where("created_at BETWEEN ? AND ?", startDate, endDate).
		Scan(&agg).Error; err != nil {
		return nil, err
	}

	var successRate float64
	if agg.TotalPayments > 0 {
		successRate = float64(agg.SuccessPayments) / float64(agg.TotalPayments) * 100
	}

	statistics := map[string]interface{}{
		"total_payments":   agg.TotalPayments,
		"success_payments": agg.SuccessPayments,
		"failed_payments":  agg.FailedPayments,
		"total_amount":     agg.TotalAmount,
		"success_rate":     successRate,
		"start_date":       startDate,
		"end_date":         endDate,
	}

	return statistics, nil
}
