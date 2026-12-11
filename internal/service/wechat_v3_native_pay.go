package service

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/model"
)

const defaultWechatV3BaseURL = "https://api.mch.weixin.qq.com"

// WechatV3Config 微信支付 API v3 运行时配置（优先读库，环境变量兜底）。
type WechatV3Config struct {
	Enabled             bool
	AppID               string
	MchID               string
	SerialNo            string
	PrivateKey          string
	APIv3Key            string
	PlatformPublicKey   string
	PlatformPublicKeyID string
	NotifyURL           string
}

type WechatV3Transaction struct {
	AppID         string `json:"appid"`
	MchID         string `json:"mchid"`
	OutTradeNo    string `json:"out_trade_no"`
	TransactionID string `json:"transaction_id"`
	TradeType     string `json:"trade_type"`
	TradeState    string `json:"trade_state"`
	TradeStateDesc string `json:"trade_state_desc"`
	Amount        struct {
		Total         int64  `json:"total"`
		PayerTotal    int64  `json:"payer_total"`
		Currency      string `json:"currency"`
		PayerCurrency string `json:"payer_currency"`
	} `json:"amount"`
}

// WechatV3NativeService 纯标准库实现的微信支付 API v3 Native 扫码服务。
type WechatV3NativeService struct {
	config         *config.Config
	settingService SystemSettingService
	httpClient     *http.Client
	baseURL        string
}

func NewWechatV3NativeService(cfg *config.Config) *WechatV3NativeService {
	return &WechatV3NativeService{
		config:         cfg,
		settingService: GetSystemSettingService(),
		httpClient:     &http.Client{Timeout: 20 * time.Second},
		baseURL:        defaultWechatV3BaseURL,
	}
}

// ResolveConfig 优先从数据库 payment_settings(wechat) 读取配置；若缺字段回退 startup Config。
func (s *WechatV3NativeService) ResolveConfig() (*WechatV3Config, error) {
	cfg := &WechatV3Config{Enabled: false}
	if s.config != nil {
		cfg.AppID = strings.TrimSpace(s.config.Wechat.AppID)
		cfg.MchID = strings.TrimSpace(s.config.Wechat.MchID)
		cfg.NotifyURL = strings.TrimSpace(s.config.Wechat.NotifyURL)
	}

	if s.settingService == nil {
		return cfg, nil
	}
	raw, enabled, exists, err := s.settingService.GetRawPaymentProviderSettings("wechat")
	if err != nil {
		return cfg, err
	}
	if !exists {
		return cfg, nil
	}
	cfg.Enabled = enabled
	if v, _ := raw["app_id"].(string); strings.TrimSpace(v) != "" {
		cfg.AppID = strings.TrimSpace(v)
	}
	if v, _ := raw["mch_id"].(string); strings.TrimSpace(v) != "" {
		cfg.MchID = strings.TrimSpace(v)
	}
	if v, _ := raw["serial_no"].(string); strings.TrimSpace(v) != "" {
		cfg.SerialNo = strings.TrimSpace(v)
	}
	if v, _ := raw["private_key"].(string); strings.TrimSpace(v) != "" {
		cfg.PrivateKey = strings.TrimSpace(v)
	}
	if v, _ := raw["api_v3_key"].(string); strings.TrimSpace(v) != "" {
		cfg.APIv3Key = strings.TrimSpace(v)
	}
	if v, _ := raw["platform_public_key"].(string); strings.TrimSpace(v) != "" {
		cfg.PlatformPublicKey = strings.TrimSpace(v)
	}
	if v, _ := raw["platform_public_key_id"].(string); strings.TrimSpace(v) != "" {
		cfg.PlatformPublicKeyID = strings.TrimSpace(v)
	}
	if v, _ := raw["notify_url"].(string); strings.TrimSpace(v) != "" {
		cfg.NotifyURL = strings.TrimSpace(v)
	}
	return cfg, nil
}

// isPlaceholderCredential 过滤常见的 .env 示例占位值，避免误判为已配置真实支付商户。
func isPlaceholderCredential(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, token := range []string{"your_", "your-", "placeholder", "在此填入", "请填写", "example", "<", ">"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return strings.Trim(lower, "x*") == ""
}

func isLikelyValidWechatAppAndMch(appID, mchID string) bool {
	a := strings.TrimSpace(appID)
	m := strings.TrimSpace(mchID)
	if isPlaceholderCredential(a) || isPlaceholderCredential(m) {
		return false
	}
	if !strings.HasPrefix(a, "wx") || len(a) < 12 {
		return false
	}
	if len(m) < 8 {
		return false
	}
	for _, ch := range m {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func isLikelyValidNotifyURL(notifyURL string) bool {
	u := strings.TrimSpace(notifyURL)
	if u == "" {
		return false
	}
	lower := strings.ToLower(u)
	if strings.Contains(lower, "your_") || strings.Contains(lower, "your-") || strings.Contains(lower, "placeholder") || strings.Contains(lower, "在此填入") {
		return false
	}
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
}

// IsReadyForV3 判断微信支付 v3 是否启用且关键参数真实有效。
func (s *WechatV3NativeService) IsReadyForV3() bool {
	cfg, err := s.ResolveConfig()
	if err != nil || cfg == nil || !cfg.Enabled {
		return false
	}
	if !isLikelyValidWechatAppAndMch(cfg.AppID, cfg.MchID) {
		return false
	}
	if isPlaceholderCredential(cfg.SerialNo) || len(cfg.APIv3Key) != 32 || isPlaceholderCredential(cfg.APIv3Key) || !isLikelyValidNotifyURL(cfg.NotifyURL) {
		return false
	}
	if _, err := ParseRSAPrivateKeyFlexible(cfg.PrivateKey); err != nil {
		return false
	}
	return true
}

// IsLegacyV2Fallback 检查是否仅配置了真实的旧 V2 参数且允许启用（绝不把 .env 占位示例值当成已配置）。
func (s *WechatV3NativeService) IsLegacyV2Fallback() bool {
	if s.settingService != nil {
		raw, enabled, exists, err := s.settingService.GetRawPaymentProviderSettings("wechat")
		if err == nil && exists {
			if !enabled {
				return false
			}
			appID, _ := raw["app_id"].(string)
			mchID, _ := raw["mch_id"].(string)
			pk, _ := raw["private_key"].(string)
			ak, _ := raw["api_key"].(string)
			notify, _ := raw["notify_url"].(string)
			if strings.TrimSpace(pk) == "" && !isPlaceholderCredential(ak) && len(strings.TrimSpace(ak)) >= 16 && isLikelyValidWechatAppAndMch(appID, mchID) && isLikelyValidNotifyURL(notify) {
				return true
			}
			return false
		}
	}
	if s.config == nil {
		return false
	}
	return isLikelyValidWechatAppAndMch(s.config.Wechat.AppID, s.config.Wechat.MchID) &&
		!isPlaceholderCredential(s.config.Wechat.ApiKey) && len(strings.TrimSpace(s.config.Wechat.ApiKey)) >= 16 &&
		isLikelyValidNotifyURL(s.config.Wechat.NotifyURL)
}

func (s *WechatV3NativeService) CreateNativeOrder(order *model.Order, paymentAmount float64) (string, error) {
	cfg, err := s.ResolveConfig()
	if err != nil {
		return "", err
	}
	if !cfg.Enabled {
		return "", errors.New("微信支付未启用")
	}
	if cfg.AppID == "" || cfg.MchID == "" || cfg.SerialNo == "" || cfg.PrivateKey == "" || cfg.NotifyURL == "" {
		return "", errors.New("微信支付 API v3 配置不完整，请在后台支付设置中补全参数")
	}

	desc := "论文格式修正与下载服务"
	if order.MemberLevel != nil && strings.TrimSpace(order.MemberLevel.LevelName) != "" {
		desc = fmt.Sprintf("购买%s会员", order.MemberLevel.LevelName)
	}
	totalFen := int64(math.Round(getMinAmount(paymentAmount) * 100))
	if totalFen <= 0 {
		totalFen = 1
	}

	payload := map[string]interface{}{
		"appid":        cfg.AppID,
		"mchid":        cfg.MchID,
		"description":  desc,
		"out_trade_no": order.OrderNo,
		"notify_url":   cfg.NotifyURL,
		"amount": map[string]interface{}{
			"total":    totalFen,
			"currency": "CNY",
		},
	}

	respBytes, statusCode, err := s.doRequest(http.MethodPost, "/v3/pay/transactions/native", payload, cfg)
	if err != nil {
		return "", err
	}
	if statusCode < 200 || statusCode >= 300 {
		return "", fmt.Errorf("微信 Native 下单失败 (%d): %s", statusCode, extractWechatV3Error(respBytes))
	}

	var result struct {
		CodeURL string `json:"code_url"`
	}
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return "", fmt.Errorf("解析微信 Native 下单响应失败: %w", err)
	}
	if strings.TrimSpace(result.CodeURL) == "" {
		return "", errors.New("微信返回空 code_url")
	}
	return result.CodeURL, nil
}

func (s *WechatV3NativeService) QueryOrder(orderNo string) (*WechatV3Transaction, error) {
	cfg, err := s.ResolveConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || cfg.MchID == "" || cfg.SerialNo == "" || cfg.PrivateKey == "" {
		return nil, errors.New("微信支付 API v3 未启用或配置不完整")
	}

	path := fmt.Sprintf("/v3/pay/transactions/out-trade-no/%s?mchid=%s", url.PathEscape(orderNo), url.QueryEscape(cfg.MchID))
	respBytes, statusCode, err := s.doRequest(http.MethodGet, path, nil, cfg)
	if err != nil {
		return nil, err
	}
	if statusCode < 200 || statusCode >= 300 {
		return nil, fmt.Errorf("查询微信订单失败 (%d): %s", statusCode, extractWechatV3Error(respBytes))
	}

	var tx WechatV3Transaction
	if err := json.Unmarshal(respBytes, &tx); err != nil {
		return nil, fmt.Errorf("解析微信查单响应失败: %w", err)
	}
	return &tx, nil
}

func (s *WechatV3NativeService) CloseOrder(orderNo string) error {
	cfg, err := s.ResolveConfig()
	if err != nil {
		return err
	}
	if !cfg.Enabled || cfg.MchID == "" || cfg.SerialNo == "" || cfg.PrivateKey == "" {
		return nil
	}
	path := fmt.Sprintf("/v3/pay/transactions/out-trade-no/%s/close", url.PathEscape(orderNo))
	respBytes, statusCode, err := s.doRequest(http.MethodPost, path, map[string]string{"mchid": cfg.MchID}, cfg)
	if err != nil {
		return err
	}
	if statusCode >= 200 && statusCode < 300 {
		return nil
	}
	return fmt.Errorf("关闭微信订单失败 (%d): %s", statusCode, extractWechatV3Error(respBytes))
}

func (s *WechatV3NativeService) RefundOrder(orderNo, refundNo string, refundAmount, totalAmount float64) error {
	cfg, err := s.ResolveConfig()
	if err != nil {
		return err
	}
	if !cfg.Enabled || cfg.MchID == "" || cfg.SerialNo == "" || cfg.PrivateKey == "" {
		return errors.New("微信支付 API v3 未启用或配置不完整")
	}
	payload := map[string]interface{}{
		"out_trade_no":  orderNo,
		"out_refund_no": refundNo,
		"reason":        "用户退款",
		"amount": map[string]interface{}{
			"refund":   int64(math.Round(getMinAmount(refundAmount) * 100)),
			"total":    int64(math.Round(getMinAmount(totalAmount) * 100)),
			"currency": "CNY",
		},
	}
	respBytes, statusCode, err := s.doRequest(http.MethodPost, "/v3/refund/domestic/refunds", payload, cfg)
	if err != nil {
		return err
	}
	if statusCode < 200 || statusCode >= 300 {
		return fmt.Errorf("微信退款失败 (%d): %s", statusCode, extractWechatV3Error(respBytes))
	}
	return nil
}

// VerifyAndDecryptCallback 校验微信支付 v3 异步通知签名并用 APIv3Key 解密交易资源。
func (s *WechatV3NativeService) VerifyAndDecryptCallback(headers http.Header, body []byte) (*WechatV3Transaction, error) {
	cfg, err := s.ResolveConfig()
	if err != nil {
		return nil, err
	}
	if len(cfg.APIv3Key) != 32 {
		return nil, errors.New("wechat APIv3Key must be 32 bytes")
	}

	if strings.TrimSpace(cfg.PlatformPublicKey) != "" {
		if err := VerifyWechatV3CallbackSignature(headers, body, cfg.PlatformPublicKey); err != nil {
			return nil, fmt.Errorf("wechat v3 signature verification failed: %w", err)
		}
	}

	var envelope struct {
		EventType string `json:"event_type"`
		Resource  struct {
			Algorithm      string `json:"algorithm"`
			Ciphertext     string `json:"ciphertext"`
			AssociatedData string `json:"associated_data"`
			Nonce          string `json:"nonce"`
		} `json:"resource"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("invalid wechat v3 callback json: %w", err)
	}
	if envelope.Resource.Ciphertext == "" || envelope.Resource.Nonce == "" {
		return nil, errors.New("wechat v3 callback missing encrypted resource")
	}

	plaintext, err := DecryptWechatV3AESGCM(cfg.APIv3Key, envelope.Resource.Nonce, envelope.Resource.AssociatedData, envelope.Resource.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("decrypt wechat v3 resource failed: %w", err)
	}

	var tx WechatV3Transaction
	if err := json.Unmarshal(plaintext, &tx); err != nil {
		return nil, fmt.Errorf("unmarshal decrypted wechat v3 transaction failed: %w", err)
	}
	return &tx, nil
}

// BuildAuthorizationHeader 按微信支付 API v3 规范构造 WECHATPAY2-SHA256-RSA2048 授权头。
func BuildWechatV3AuthorizationHeader(mchID, serialNo, privateKeyPEM, method, canonicalURL, body, timestamp, nonce string) (string, error) {
	privKey, err := ParseRSAPrivateKeyFlexible(privateKeyPEM)
	if err != nil {
		return "", err
	}
	message := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n", strings.ToUpper(method), canonicalURL, timestamp, nonce, body)
	sum := sha256.Sum256([]byte(message))
	sigBytes, err := rsa.SignPKCS1v15(crand.Reader, privKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("sign wechat v3 message failed: %w", err)
	}
	signature := base64.StdEncoding.EncodeToString(sigBytes)
	return fmt.Sprintf(`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",signature="%s",timestamp="%s",serial_no="%s"`,
		mchID, nonce, signature, timestamp, serialNo), nil
}

// VerifyWechatV3CallbackSignature 使用平台证书/微信支付公钥校验回调 HTTP 签名。
func VerifyWechatV3CallbackSignature(headers http.Header, body []byte, publicKeyPEM string) error {
	timestamp := strings.TrimSpace(headers.Get("Wechatpay-Timestamp"))
	nonce := strings.TrimSpace(headers.Get("Wechatpay-Nonce"))
	sigBase64 := strings.TrimSpace(headers.Get("Wechatpay-Signature"))
	if timestamp == "" || nonce == "" || sigBase64 == "" {
		return errors.New("missing Wechatpay signature headers")
	}
	pubKey, err := ParseRSAPublicKeyFlexible(publicKeyPEM)
	if err != nil {
		return err
	}
	sigBytes, err := base64.StdEncoding.DecodeString(sigBase64)
	if err != nil {
		return fmt.Errorf("decode Wechatpay-Signature failed: %w", err)
	}
	message := fmt.Sprintf("%s\n%s\n%s\n", timestamp, nonce, string(body))
	sum := sha256.Sum256([]byte(message))
	return rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, sum[:], sigBytes)
}

// DecryptWechatV3AESGCM 解密微信支付 API v3 AEAD_AES_256_GCM 密文。
func DecryptWechatV3AESGCM(apiV3Key, nonce, associatedData, ciphertextBase64 string) ([]byte, error) {
	if len(apiV3Key) != 32 {
		return nil, errors.New("APIv3 密钥长度必须为 32 字节")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(ciphertextBase64)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher([]byte(apiV3Key))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, []byte(nonce), ciphertext, []byte(associatedData))
}

// ParseRSAPrivateKeyFlexible 解析 PEM 或裸 Base64 的 PKCS#8 / PKCS#1 私钥。
func ParseRSAPrivateKeyFlexible(raw string) (*rsa.PrivateKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("商户私钥为空")
	}
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if rk, ok := k.(*rsa.PrivateKey); ok {
				return rk, nil
			}
		}
		if rk, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
			return rk, nil
		}
		return nil, errors.New("无法识别的 RSA 私钥格式")
	}
	clean := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(trimmed)
	der, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("base64 解码私钥失败: %w", err)
	}
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
	}
	if rk, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return rk, nil
	}
	return nil, errors.New("无法解析裸 Base64 私钥")
}

// ParseRSAPublicKeyFlexible 解析 X.509 证书 PEM、PKIX 公钥 PEM 或裸 Base64 公钥。
func ParseRSAPublicKeyFlexible(raw string) (*rsa.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("公钥为空")
	}
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		if block.Type == "CERTIFICATE" {
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("解析 X.509 证书失败: %w", err)
			}
			if rk, ok := cert.PublicKey.(*rsa.PublicKey); ok {
				return rk, nil
			}
		}
		if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
			if rk, ok := pub.(*rsa.PublicKey); ok {
				return rk, nil
			}
		}
		return nil, errors.New("无法识别的 RSA 公钥或证书格式")
	}
	clean := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(trimmed)
	der, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("base64 解码公钥失败: %w", err)
	}
	if cert, err := x509.ParseCertificate(der); err == nil {
		if rk, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			return rk, nil
		}
	}
	if pub, err := x509.ParsePKIXPublicKey(der); err == nil {
		if rk, ok := pub.(*rsa.PublicKey); ok {
			return rk, nil
		}
	}
	return nil, errors.New("无法解析裸 Base64 公钥")
}

func (s *WechatV3NativeService) doRequest(method, canonicalURL string, payload interface{}, cfg *WechatV3Config) ([]byte, int, error) {
	var bodyStr string
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		bodyStr = string(raw)
		bodyReader = bytes.NewReader(raw)
	}

	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonceBytes := make([]byte, 16)
	_, _ = crand.Read(nonceBytes)
	nonce := hex.EncodeToString(nonceBytes)

	authHeader, err := BuildWechatV3AuthorizationHeader(cfg.MchID, cfg.SerialNo, cfg.PrivateKey, method, canonicalURL, bodyStr, ts, nonce)
	if err != nil {
		return nil, 0, err
	}

	base := strings.TrimRight(s.baseURL, "/")
	if base == "" {
		base = defaultWechatV3BaseURL
	}
	req, err := http.NewRequest(method, base+canonicalURL, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PaperFormatChecker-Go/1.0")
	if strings.TrimSpace(cfg.PlatformPublicKeyID) != "" {
		req.Header.Set("Wechatpay-Serial", strings.TrimSpace(cfg.PlatformPublicKeyID))
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("请求微信 API v3 失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return respBytes, resp.StatusCode, nil
}

func extractWechatV3Error(body []byte) string {
	var errResp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &errResp); err == nil && (errResp.Code != "" || errResp.Message != "") {
		return fmt.Sprintf("%s: %s", errResp.Code, errResp.Message)
	}
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) > 200 {
		return trimmed[:200]
	}
	return trimmed
}
