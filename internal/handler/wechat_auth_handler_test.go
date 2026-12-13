package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/service"
)

func TestGetWechatAuthURL_ReturnsClearChineseErrorWhenRedirectMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &AuthHandler{
		config: &config.Config{
			Wechat: config.WechatConfig{
				AppID:       "wx_test_appid",
				RedirectURL: "",
			},
		},
	}

	router := gin.New()
	router.GET("/api/v1/auth/wechat/login-url", h.GetWechatAuthURL)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/wechat/login-url", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 ServiceUnavailable, got %d: %s", w.Code, w.Body.String())
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json response: %v", err)
	}
	msg, _ := payload["msg"].(string)
	if !strings.Contains(msg, "微信登录配置不完整") {
		t.Fatalf("expected clear Chinese error, got %q (body=%s)", msg, w.Body.String())
	}
}

func TestResolvePositiveEnvInt(t *testing.T) {
	t.Setenv("PAPER_PROCESS_CONCURRENCY", "")
	if got := resolvePositiveEnvInt("PAPER_PROCESS_CONCURRENCY", 2); got != 2 {
		t.Fatalf("default = %d, want 2", got)
	}

	t.Setenv("PAPER_PROCESS_CONCURRENCY", "4")
	if got := resolvePositiveEnvInt("PAPER_PROCESS_CONCURRENCY", 2); got != 4 {
		t.Fatalf("override = %d, want 4", got)
	}

	t.Setenv("PAPER_PROCESS_CONCURRENCY", "0")
	if got := resolvePositiveEnvInt("PAPER_PROCESS_CONCURRENCY", 2); got != 2 {
		t.Fatalf("invalid zero fallback = %d, want 2", got)
	}
}

func TestAuthQRHandlers_ReturnLocalDataURLWithoutExternalAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("wechat auth url includes base64 png qr_code_data_url", func(t *testing.T) {
		h := &AuthHandler{
			config: &config.Config{
				Wechat: config.WechatConfig{
					AppID:       "wx_test_appid",
					RedirectURL: "https://liyian.top/auth/callback/wechat",
				},
			},
		}
		router := gin.New()
		router.GET("/api/v1/auth/wechat/login-url", h.GetWechatAuthURL)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/wechat/login-url", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}
		var payload struct {
			Data map[string]interface{} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		qrDataURL, _ := payload.Data["qr_code_data_url"].(string)
		if !strings.HasPrefix(qrDataURL, "data:image/png;base64,") {
			t.Fatalf("expected png data url, got %q", qrDataURL)
		}
	})

	t.Run("alipay qr session includes base64 png qr_code_data_url", func(t *testing.T) {
		cfg := &config.Config{
			Alipay: config.AlipayConfig{
				AppID:         "2021000000000001",
				QRRedirectURL: "https://liyian.top/api/v1/auth/alipay/callback",
				AuthorizeURL:  "https://openauth.alipay.com/oauth2/publicAppAuthorize.htm",
				Scope:         "auth_user",
			},
		}
		h := &AuthHandler{
			config:               cfg,
			alipayService:        service.NewAlipayService(cfg),
			alipayQRSessionStore: service.NewAlipayQRLoginSessionStore(),
		}
		router := gin.New()
		router.GET("/api/v1/auth/alipay/qr-session", h.GetAlipayQRSession)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/alipay/qr-session", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
		}
		var payload struct {
			Data map[string]interface{} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		qrDataURL, _ := payload.Data["qr_code_data_url"].(string)
		if !strings.HasPrefix(qrDataURL, "data:image/png;base64,") {
			t.Fatalf("expected png data url, got %q", qrDataURL)
		}
	})
}
