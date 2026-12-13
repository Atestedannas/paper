package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestNewRateLimiterFromEnv_DefaultsAndOverrides(t *testing.T) {
	t.Setenv("TEST_RPS", "")
	t.Setenv("TEST_BURST", "")
	rl := NewRateLimiterFromEnv("TEST_RPS", "TEST_BURST", 100, 200)
	if rl.rate != 100 || rl.capacity != 200 {
		t.Fatalf("expected defaults (100, 200), got (%v, %v)", rl.rate, rl.capacity)
	}

	t.Setenv("TEST_RPS", "-5")
	t.Setenv("TEST_BURST", "abc")
	rlInvalid := NewRateLimiterFromEnv("TEST_RPS", "TEST_BURST", 50, 80)
	if rlInvalid.rate != 50 || rlInvalid.capacity != 80 {
		t.Fatalf("expected defaults on invalid env (50, 80), got (%v, %v)", rlInvalid.rate, rlInvalid.capacity)
	}

	t.Setenv("TEST_RPS", "12.5")
	t.Setenv("TEST_BURST", "3")
	rlCustom := NewRateLimiterFromEnv("TEST_RPS", "TEST_BURST", 100, 200)
	if rlCustom.rate != 12.5 || rlCustom.capacity != 3 {
		t.Fatalf("expected custom (12.5, 3), got (%v, %v)", rlCustom.rate, rlCustom.capacity)
	}
}

func TestNewRateLimiterFromEnv_EnforcesConfiguredBurst(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("TEST_BURST_RPS", "2")
	t.Setenv("TEST_BURST_CAP", "2")
	rl := NewRateLimiterFromEnv("TEST_BURST_RPS", "TEST_BURST_CAP", 100, 200)

	router := gin.New()
	router.Use(rl.Limit())
	router.GET("/ping", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.RemoteAddr = "198.51.100.10:12345"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d expected 200, got %d", i+1, w.Code)
		}
	}

	req3 := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req3.RemoteAddr = "198.51.100.10:12345"
	w3 := httptest.NewRecorder()
	router.ServeHTTP(w3, req3)
	if w3.Code != http.StatusTooManyRequests {
		t.Fatalf("request 3 expected 429, got %d", w3.Code)
	}
}
