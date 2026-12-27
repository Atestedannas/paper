package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/service"
)

type fakePaymentConfigSettingService struct {
	service.SystemSettingService
	cfg map[string]interface{}
}

func (f fakePaymentConfigSettingService) GetPaymentConfig() (map[string]interface{}, error) {
	return f.cfg, nil
}

func TestIsValidPaperServiceType(t *testing.T) {
	for _, valid := range []string{"paper_download", "format_check", "format_fix", "check_and_fix"} {
		if !isValidPaperServiceType(valid) {
			t.Errorf("isValidPaperServiceType(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{"", "unknown", "free", "paper_download "} {
		if isValidPaperServiceType(invalid) {
			t.Errorf("isValidPaperServiceType(%q) = true, want false", invalid)
		}
	}
}

func TestCreateOrderRejectsUnknownServiceTypeAndZeroAmount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	userID := uuid.New()

	cases := []struct {
		name string
		cfg  map[string]interface{}
		body string
	}{
		{
			name: "unknown service_type",
			cfg:  map[string]interface{}{"paper_download": 9.9, "is_check_free": false},
			body: `{"service_type":"hack_free","payment_method":"alipay"}`,
		},
		{
			name: "free service returns zero amount",
			cfg:  map[string]interface{}{"paper_download": 9.9, "is_check_free": true},
			body: `{"service_type":"paper_download","payment_method":"wechat"}`,
		},
		{
			name: "unconfigured zero price",
			cfg:  map[string]interface{}{"format_fix": 0, "is_check_free": false},
			body: `{"service_type":"format_fix","payment_method":"alipay"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &OrderHandler{
				settingService: fakePaymentConfigSettingService{cfg: tc.cfg},
			}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set("user_id", userID)
				c.Next()
			})
			router.POST("/api/v1/orders", h.CreateOrder)

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/orders", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}
