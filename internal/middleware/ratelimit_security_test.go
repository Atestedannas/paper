package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRateLimiterIgnoresForwardedForAndLimitsInitialBurst(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(NewRateLimiter(1, 5).Limit())
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	for attempt := 0; attempt < 2; attempt++ {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "203.0.113.10:1234"
		request.Header.Set("X-Forwarded-For", "198.51.100."+string(rune('1'+attempt)))
		router.ServeHTTP(recorder, request)
		want := http.StatusNoContent
		if attempt == 1 {
			want = http.StatusTooManyRequests
		}
		if recorder.Code != want {
			t.Fatalf("attempt %d status = %d, want %d", attempt, recorder.Code, want)
		}
	}
}

func TestRateLimiterUsesForwardedForOnlyFromTrustedProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(NewRateLimiter(1, 1).Limit())
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	// 两个不同公网用户经本机 Nginx (127.0.0.1) 反代，应各自独立限流桶，不互相 429 误伤
	for _, clientIP := range []string{"198.51.100.11", "198.51.100.22"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("X-Forwarded-For", clientIP)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("client %s via trusted proxy status = %d, want 204", clientIP, rec.Code)
		}
	}

	// 同一用户再次请求触发自身桶 429
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("X-Forwarded-For", "198.51.100.11")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("repeated client via trusted proxy status = %d, want 429", rec.Code)
	}
}

func TestClientIPIgnoresSpoofedLeftmostXFFUnderProxyAppend(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name string
		xff  string
		want string
	}{
		{name: "single real ip", xff: "198.51.100.77", want: "198.51.100.77"},
		{name: "spoofed leftmost ip", xff: "1.2.3.4, 198.51.100.77", want: "198.51.100.77"},
		{name: "spoofed leftmost with trailing proxy", xff: "9.9.9.9, 198.51.100.77, 127.0.0.1", want: "198.51.100.77"},
		{name: "all trusted proxies fallback leftmost", xff: "127.0.0.1, ::1", want: "127.0.0.1"},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("X-Forwarded-For", tc.xff)
		c.Request = req

		if got := ClientIP(c); got != tc.want {
			t.Fatalf("%s: ClientIP() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestUserWindowRateLimiter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := NewUserWindowRateLimiter(2, time.Minute)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if uid := c.GetHeader("X-User-ID"); uid != "" {
			c.Set("user_id", uid)
		}
		c.Next()
	})
	router.POST("/run", limiter.Limit(), func(c *gin.Context) { c.Status(http.StatusOK) })

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/run", nil)
		req.Header.Set("X-User-ID", "user-a")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("user-a attempt %d status = %d, want 200", i+1, rec.Code)
		}
	}
	recBlocked := httptest.NewRecorder()
	reqBlocked := httptest.NewRequest(http.MethodPost, "/run", nil)
	reqBlocked.Header.Set("X-User-ID", "user-a")
	router.ServeHTTP(recBlocked, reqBlocked)
	if recBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("user-a attempt 3 status = %d, want 429", recBlocked.Code)
	}

	// 不同用户互不干扰
	recOther := httptest.NewRecorder()
	reqOther := httptest.NewRequest(http.MethodPost, "/run", nil)
	reqOther.Header.Set("X-User-ID", "user-b")
	router.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusOK {
		t.Fatalf("user-b attempt 1 status = %d, want 200", recOther.Code)
	}
}

func TestIPWindowRateLimiter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := NewIPWindowRateLimiter(2, time.Minute)
	router := gin.New()
	router.POST("/register", limiter.Limit(), func(c *gin.Context) { c.Status(http.StatusOK) })

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/register", nil)
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("X-Forwarded-For", "198.51.100.88")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("ip-1 attempt %d status = %d, want 200", i+1, rec.Code)
		}
	}
	recBlocked := httptest.NewRecorder()
	reqBlocked := httptest.NewRequest(http.MethodPost, "/register", nil)
	reqBlocked.RemoteAddr = "127.0.0.1:43210"
	reqBlocked.Header.Set("X-Forwarded-For", "198.51.100.88")
	router.ServeHTTP(recBlocked, reqBlocked)
	if recBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("ip-1 attempt 3 status = %d, want 429", recBlocked.Code)
	}

	// 不同公网 IP 互不干扰
	recOther := httptest.NewRecorder()
	reqOther := httptest.NewRequest(http.MethodPost, "/register", nil)
	reqOther.RemoteAddr = "127.0.0.1:43210"
	reqOther.Header.Set("X-Forwarded-For", "198.51.100.99")
	router.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusOK {
		t.Fatalf("ip-2 attempt 1 status = %d, want 200", recOther.Code)
	}
}
