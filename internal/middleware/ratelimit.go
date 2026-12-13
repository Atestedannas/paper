package middleware

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type RateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*rateBucket
	rate     float64
	capacity float64
}

type rateBucket struct {
	tokens float64
	last   time.Time
}

func NewRateLimiter(rate, capacity int) *RateLimiter {
	return &RateLimiter{
		buckets:  make(map[string]*rateBucket),
		rate:     float64(rate),
		capacity: float64(capacity),
	}
}

func (rl *RateLimiter) Limit() gin.HandlerFunc {
	return func(c *gin.Context) {
		clientIP := remoteIP(c.Request.RemoteAddr)
		now := time.Now()

		rl.mu.Lock()
		bucket, exists := rl.buckets[clientIP]
		if !exists {
			bucket = &rateBucket{tokens: minFloat(rl.rate, rl.capacity), last: now}
			rl.buckets[clientIP] = bucket
		}
		bucket.tokens = minFloat(rl.capacity, bucket.tokens+now.Sub(bucket.last).Seconds()*rl.rate)
		bucket.last = now
		if bucket.tokens < 1 {
			rl.mu.Unlock()
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate limit exceeded"})
			return
		}
		bucket.tokens--
		rl.mu.Unlock()

		c.Next()
	}
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return remoteAddr
}

func minFloat(left, right float64) float64 {
	if left < right {
		return left
	}
	return right
}

// NewRateLimiterFromEnv 构建限流器，优先读取环境变量，未配置或非法时使用默认值。
func NewRateLimiterFromEnv(rpsEnv, burstEnv string, defaultRate float64, defaultCapacity int) *RateLimiter {
	rate := defaultRate
	if raw := strings.TrimSpace(os.Getenv(rpsEnv)); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed > 0 {
			rate = parsed
		}
	}
	capacity := defaultCapacity
	if raw := strings.TrimSpace(os.Getenv(burstEnv)); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			capacity = parsed
		}
	}
	return &RateLimiter{
		buckets:  make(map[string]*rateBucket),
		rate:     rate,
		capacity: float64(capacity),
	}
}

var (
	GlobalRateLimiter = NewRateLimiter(100, 200)
	LoginRateLimiter  = NewRateLimiter(1, 5)
	rateLimitInitOnce sync.Once
)

func initRateLimitersFromEnv() {
	rateLimitInitOnce.Do(func() {
		GlobalRateLimiter = NewRateLimiterFromEnv("RATE_LIMIT_RPS", "RATE_LIMIT_BURST", 100, 200)
		LoginRateLimiter = NewRateLimiterFromEnv("LOGIN_RATE_LIMIT_RPS", "LOGIN_RATE_LIMIT_BURST", 1, 5)
	})
}

func RateLimitMiddleware() gin.HandlerFunc {
	initRateLimitersFromEnv()
	return GlobalRateLimiter.Limit()
}

func LoginRateLimitMiddleware() gin.HandlerFunc {
	initRateLimitersFromEnv()
	return LoginRateLimiter.Limit()
}
