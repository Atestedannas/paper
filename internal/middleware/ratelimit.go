package middleware

import (
	"fmt"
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

const (
	rateLimitPruneThreshold = 4096
	rateLimitIdleTTL        = 10 * time.Minute
)

func (rl *RateLimiter) Limit() gin.HandlerFunc {
	return func(c *gin.Context) {
		clientIP := ClientIP(c)
		now := time.Now()

		rl.mu.Lock()
		if len(rl.buckets) > rateLimitPruneThreshold {
			for k, b := range rl.buckets {
				if now.Sub(b.last) > rateLimitIdleTTL {
					delete(rl.buckets, k)
				}
			}
		}
		bucket, exists := rl.buckets[clientIP]
		if !exists {
			bucket = &rateBucket{tokens: minFloat(rl.rate, rl.capacity), last: now}
			rl.buckets[clientIP] = bucket
		}
		bucket.tokens = minFloat(rl.capacity, bucket.tokens+now.Sub(bucket.last).Seconds()*rl.rate)
		bucket.last = now
		if bucket.tokens < 1 {
			rl.mu.Unlock()
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"code": http.StatusTooManyRequests, "msg": "请求过于频繁，请稍后再试", "error": "rate limit exceeded"})
			return
		}
		bucket.tokens--
		rl.mu.Unlock()

		c.Next()
	}
}

// ClientIP 提取真实客户端 IP。
// 仅当直连来源命中 TRUSTED_PROXIES（默认仅本机反代 127.0.0.1,::1）时才读取转发头，
// 防止公网客户端伪造 X-Forwarded-For 绕过限流，同时避免 Nginx 反代下所有用户共用一个桶。
func ClientIP(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	directIP := remoteIP(c.Request.RemoteAddr)
	if isTrustedProxy(directIP) {
		if realIP := strings.TrimSpace(c.Request.Header.Get("X-Real-IP")); realIP != "" {
			if parsed := net.ParseIP(realIP); parsed != nil {
				return parsed.String()
			}
		}
		// 从右向左解析 X-Forwarded-For：同时兼容覆盖式与 Nginx $proxy_add_x_forwarded_for 追加模式，
		// 跳过右侧可信反代 IP，取最右侧首个非可信代理的合法 IP，防止客户端在左侧伪造 IP 绕过限流。
		if xff := strings.TrimSpace(c.Request.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			fallback := ""
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				parsed := net.ParseIP(candidate)
				if parsed == nil {
					continue
				}
				ipStr := parsed.String()
				if !isTrustedProxy(ipStr) {
					return ipStr
				}
				fallback = ipStr
			}
			if fallback != "" {
				return fallback
			}
		}
	}
	return directIP
}

func isTrustedProxy(ipStr string) bool {
	if ipStr == "" {
		return false
	}
	raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES"))
	if raw == "" {
		raw = "127.0.0.1,::1"
	}
	targetIP := net.ParseIP(ipStr)
	for _, entry := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if trimmed == ipStr {
			return true
		}
		if strings.Contains(trimmed, "/") && targetIP != nil {
			if _, network, err := net.ParseCIDR(trimmed); err == nil && network.Contains(targetIP) {
				return true
			}
		} else if targetIP != nil {
			if parsed := net.ParseIP(trimmed); parsed != nil && parsed.Equal(targetIP) {
				return true
			}
		}
	}
	return false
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

// IPWindowRateLimiter 按客户端真实 IP 维度做滑动窗口限流（用于注册等未登录入口）。
type IPWindowRateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func NewIPWindowRateLimiter(limit int, window time.Duration) *IPWindowRateLimiter {
	return &IPWindowRateLimiter{
		limit:  limit,
		window: window,
		hits:   make(map[string][]time.Time),
	}
}

func (l *IPWindowRateLimiter) Limit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if l == nil || l.limit <= 0 || l.window <= 0 {
			c.Next()
			return
		}
		key := ClientIP(c)
		now := time.Now()
		cutoff := now.Add(-l.window)

		l.mu.Lock()
		if len(l.hits) > rateLimitPruneThreshold {
			for k, ts := range l.hits {
				kept := ts[:0]
				for _, t := range ts {
					if t.After(cutoff) {
						kept = append(kept, t)
					}
				}
				if len(kept) == 0 {
					delete(l.hits, k)
				} else {
					l.hits[k] = kept
				}
			}
		}
		prev := l.hits[key]
		kept := prev[:0]
		for _, t := range prev {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) >= l.limit {
			l.hits[key] = kept
			l.mu.Unlock()
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"code":  http.StatusTooManyRequests,
				"msg":   "注册过于频繁，请稍后再试",
				"error": "rate limit exceeded",
			})
			return
		}
		l.hits[key] = append(kept, now)
		l.mu.Unlock()

		c.Next()
	}
}

var (
	registerRateLimiter     *IPWindowRateLimiter
	registerRateLimitOnce   sync.Once
)

// RegisterRateLimitMiddleware 按客户端 IP 限制注册频率（默认每小时 5 次，REGISTER_IP_HOURLY_LIMIT<=0 可关闭）。
func RegisterRateLimitMiddleware() gin.HandlerFunc {
	registerRateLimitOnce.Do(func() {
		limit := 5
		if raw := strings.TrimSpace(os.Getenv("REGISTER_IP_HOURLY_LIMIT")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				limit = parsed
			}
		}
		registerRateLimiter = NewIPWindowRateLimiter(limit, time.Hour)
	})
	return registerRateLimiter.Limit()
}

// UserWindowRateLimiter 按登录用户 ID 维度做滑动窗口限流（未登录时回退客户端 IP），
// 用于保护重型排版任务与旧版解析接口免受单账号高频轰炸。
type UserWindowRateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func NewUserWindowRateLimiter(limit int, window time.Duration) *UserWindowRateLimiter {
	return &UserWindowRateLimiter{
		limit:  limit,
		window: window,
		hits:   make(map[string][]time.Time),
	}
}

func (l *UserWindowRateLimiter) Limit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if l == nil || l.limit <= 0 || l.window <= 0 {
			c.Next()
			return
		}
		key := "ip:" + ClientIP(c)
		if rawUID, exists := c.Get("user_id"); exists && rawUID != nil {
			key = "user:" + fmt.Sprint(rawUID)
		}
		now := time.Now()
		cutoff := now.Add(-l.window)

		l.mu.Lock()
		if len(l.hits) > rateLimitPruneThreshold {
			for k, ts := range l.hits {
				kept := ts[:0]
				for _, t := range ts {
					if t.After(cutoff) {
						kept = append(kept, t)
					}
				}
				if len(kept) == 0 {
					delete(l.hits, k)
				} else {
					l.hits[k] = kept
				}
			}
		}
		prev := l.hits[key]
		kept := prev[:0]
		for _, t := range prev {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) >= l.limit {
			l.hits[key] = kept
			l.mu.Unlock()
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"code":  http.StatusTooManyRequests,
				"msg":   "请求过于频繁，请稍后再试",
				"error": "rate limit exceeded",
			})
			return
		}
		l.hits[key] = append(kept, now)
		l.mu.Unlock()

		c.Next()
	}
}

func (l *UserWindowRateLimiter) allowWithKey(key string) bool {
	if l == nil || l.limit <= 0 || l.window <= 0 {
		return true
	}
	now := time.Now()
	cutoff := now.Add(-l.window)

	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > rateLimitPruneThreshold {
		for k, ts := range l.hits {
			kept := ts[:0]
			for _, t := range ts {
				if t.After(cutoff) {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 {
				delete(l.hits, k)
			} else {
				l.hits[k] = kept
			}
		}
	}
	prev := l.hits[key]
	kept := prev[:0]
	for _, t := range prev {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

func redeemLimitKey(c *gin.Context) string {
	ip := ClientIP(c)
	if rawUID, exists := c.Get("user_id"); exists && rawUID != nil {
		return fmt.Sprintf("user:%v|ip:%s", rawUID, ip)
	}
	return "ip:" + ip
}

var (
	RedeemRateLimiter   *UserWindowRateLimiter
	redeemRateLimitOnce sync.Once
)

func getRedeemRateLimiter() *UserWindowRateLimiter {
	redeemRateLimitOnce.Do(func() {
		limit := 10
		if raw := strings.TrimSpace(os.Getenv("REDEEM_RATE_LIMIT_MAX")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				limit = parsed
			}
		}
		windowSec := 60
		if raw := strings.TrimSpace(os.Getenv("REDEEM_RATE_LIMIT_WINDOW_SEC")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
				windowSec = parsed
			}
		}
		RedeemRateLimiter = NewUserWindowRateLimiter(limit, time.Duration(windowSec)*time.Second)
	})
	return RedeemRateLimiter
}

// AllowRedeemAttempt 按 user_id + ClientIP 组合键校验兑换尝试频率；超限时写入 429 并返回 false。
func AllowRedeemAttempt(c *gin.Context) bool {
	if getRedeemRateLimiter().allowWithKey(redeemLimitKey(c)) {
		return true
	}
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
		"code":  http.StatusTooManyRequests,
		"msg":   "兑换操作过于频繁，请稍后再试",
		"error": "rate limit exceeded",
	})
	return false
}

// RedeemRateLimitMiddleware 限制卡密兑换频率，默认每 60 秒 10 次/用户+IP。
func RedeemRateLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !AllowRedeemAttempt(c) {
			return
		}
		c.Next()
	}
}
