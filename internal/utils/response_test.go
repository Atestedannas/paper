package utils

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestErrorResponseHides5xxDetailAndPreserves4xxDetail(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 500 响应不得回传内部 detail
	rec500 := httptest.NewRecorder()
	c500, _ := gin.CreateTestContext(rec500)
	c500.Request = httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
	ErrorResponse(c500, http.StatusInternalServerError, "服务器内部错误", "pq: password authentication failed for /etc/secret")
	if rec500.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec500.Code)
	}
	if strings.Contains(rec500.Body.String(), "password authentication failed") || strings.Contains(rec500.Body.String(), "/etc/secret") {
		t.Fatalf("expected 500 detail hidden from client, got body=%s", rec500.Body.String())
	}

	// 409 响应应继续保留业务 detail（如 job_not_confirmed）
	rec409 := httptest.NewRecorder()
	c409, _ := gin.CreateTestContext(rec409)
	ErrorResponse(c409, http.StatusConflict, "请先确认", "job_not_confirmed")
	if rec409.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec409.Code)
	}
	if !strings.Contains(rec409.Body.String(), "job_not_confirmed") {
		t.Fatalf("expected 409 detail preserved for client, got body=%s", rec409.Body.String())
	}
}
