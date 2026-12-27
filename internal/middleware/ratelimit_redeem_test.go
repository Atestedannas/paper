package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRedeemRateLimitMiddlewareBlocksExcessAttempts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := NewUserWindowRateLimiter(3, time.Minute)
	r := gin.New()
	r.POST("/redeem", func(c *gin.Context) {
		c.Set("user_id", "u-test-1")
		if !limiter.allowWithKey(redeemLimitKey(c)) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"code": http.StatusTooManyRequests, "msg": "兑换操作过于频繁，请稍后再试"})
			return
		}
		c.Status(http.StatusOK)
	})

	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/redeem", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("attempt %d got %d, want 200", i+1, w.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/redeem", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 4 got %d, want 429", w.Code)
	}

	// 不同用户互不影响
	r2 := gin.New()
	r2.POST("/redeem", func(c *gin.Context) {
		c.Set("user_id", "u-test-2")
		if !limiter.allowWithKey(redeemLimitKey(c)) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"code": http.StatusTooManyRequests})
			return
		}
		c.Status(http.StatusOK)
	})
	req2 := httptest.NewRequest(http.MethodPost, "/redeem", nil)
	req2.RemoteAddr = "127.0.0.1:1234"
	w2 := httptest.NewRecorder()
	r2.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("different user got %d, want 200", w2.Code)
	}
}
