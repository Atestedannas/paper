package middleware

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	defaultAdminMaxAttempts = 5
	defaultAdminLockMinutes = 15
	defaultCaptchaTTL       = 5 * time.Minute
	maxCaptchaEntries       = 4096
	maxFailureEntries       = 8192
)

type loginFailureState struct {
	count       int
	windowStart time.Time
	lockedUntil time.Time
	lastSeen    time.Time
}

type captchaEntry struct {
	answer    string
	expiresAt time.Time
}

// AdminLoginGuard 后台登录防爆破守卫（IP/账号双维度失败锁定 + 一次性 SVG 算术验证码）。
type AdminLoginGuard struct {
	mu           sync.Mutex
	ipFailures   map[string]*loginFailureState
	acctFailures map[string]*loginFailureState
	captchas     map[string]captchaEntry
	maxAttempts  int
	lockDuration time.Duration
	nowFunc      func() time.Time
}

var (
	defaultAdminLoginGuard     *AdminLoginGuard
	defaultAdminLoginGuardOnce sync.Once
)

// DefaultAdminLoginGuard 获取全局后台登录防爆破守卫（按环境变量配置初始化）。
func DefaultAdminLoginGuard() *AdminLoginGuard {
	defaultAdminLoginGuardOnce.Do(func() {
		maxAttempts := defaultAdminMaxAttempts
		if raw := strings.TrimSpace(os.Getenv("ADMIN_LOGIN_MAX_ATTEMPTS")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 3 {
				maxAttempts = parsed
			}
		}
		lockMinutes := defaultAdminLockMinutes
		if raw := strings.TrimSpace(os.Getenv("ADMIN_LOGIN_LOCK_MINUTES")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 1 {
				lockMinutes = parsed
			}
		}
		defaultAdminLoginGuard = NewAdminLoginGuard(maxAttempts, time.Duration(lockMinutes)*time.Minute)
	})
	return defaultAdminLoginGuard
}

// NewAdminLoginGuard 创建可配置的后台登录防爆破守卫。
func NewAdminLoginGuard(maxAttempts int, lockDuration time.Duration) *AdminLoginGuard {
	if maxAttempts < 1 {
		maxAttempts = defaultAdminMaxAttempts
	}
	if lockDuration <= 0 {
		lockDuration = time.Duration(defaultAdminLockMinutes) * time.Minute
	}
	return &AdminLoginGuard{
		ipFailures:   make(map[string]*loginFailureState),
		acctFailures: make(map[string]*loginFailureState),
		captchas:     make(map[string]captchaEntry),
		maxAttempts:  maxAttempts,
		lockDuration: lockDuration,
		nowFunc:      time.Now,
	}
}

func normalizeGuardAccount(account string) string {
	return strings.ToLower(strings.TrimSpace(account))
}

func (g *AdminLoginGuard) now() time.Time {
	if g.nowFunc != nil {
		return g.nowFunc()
	}
	return time.Now()
}

// CheckAllowed 检查 IP 与账号当前是否允许尝试后台登录。
func (g *AdminLoginGuard) CheckAllowed(ip, account string) (allowed bool, retryAfterSec int) {
	now := g.now()
	ipKey := strings.TrimSpace(ip)
	acctKey := normalizeGuardAccount(account)

	g.mu.Lock()
	defer g.mu.Unlock()

	maxRetry := 0
	for _, pair := range []struct {
		m   map[string]*loginFailureState
		key string
	}{
		{g.ipFailures, ipKey},
		{g.acctFailures, acctKey},
	} {
		if pair.key == "" {
			continue
		}
		st, ok := pair.m[pair.key]
		if !ok {
			continue
		}
		if now.Before(st.lockedUntil) {
			sec := int(st.lockedUntil.Sub(now).Seconds())
			if sec < 1 {
				sec = 1
			}
			if sec > maxRetry {
				maxRetry = sec
			}
		}
	}
	if maxRetry > 0 {
		return false, maxRetry
	}
	return true, 0
}

// RecordFailure 记录一次失败尝试；返回是否已触发锁定、剩余可试次数及锁定秒数。
func (g *AdminLoginGuard) RecordFailure(ip, account string) (locked bool, remainingAttempts int, retryAfterSec int) {
	now := g.now()
	ipKey := strings.TrimSpace(ip)
	acctKey := normalizeGuardAccount(account)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.pruneFailuresLocked(now)

	maxCount := 0
	update := func(m map[string]*loginFailureState, key string) {
		if key == "" {
			return
		}
		st, ok := m[key]
		if !ok || now.Sub(st.windowStart) > g.lockDuration {
			st = &loginFailureState{
				count:       0,
				windowStart: now,
			}
			m[key] = st
		}
		st.count++
		st.lastSeen = now
		if st.count >= g.maxAttempts {
			st.lockedUntil = now.Add(g.lockDuration)
			locked = true
			sec := int(g.lockDuration.Seconds())
			if sec > retryAfterSec {
				retryAfterSec = sec
			}
		}
		if st.count > maxCount {
			maxCount = st.count
		}
	}

	update(g.ipFailures, ipKey)
	update(g.acctFailures, acctKey)

	rem := g.maxAttempts - maxCount
	if rem < 0 {
		rem = 0
	}
	return locked, rem, retryAfterSec
}

// RecordSuccess 登录成功后清除对应账号和 IP 的失败记录。
func (g *AdminLoginGuard) RecordSuccess(ip, account string) {
	ipKey := strings.TrimSpace(ip)
	acctKey := normalizeGuardAccount(account)

	g.mu.Lock()
	defer g.mu.Unlock()

	if ipKey != "" {
		delete(g.ipFailures, ipKey)
	}
	if acctKey != "" {
		delete(g.acctFailures, acctKey)
	}
}

func (g *AdminLoginGuard) pruneFailuresLocked(now time.Time) {
	for _, m := range []map[string]*loginFailureState{g.ipFailures, g.acctFailures} {
		if len(m) <= maxFailureEntries {
			continue
		}
		for k, st := range m {
			if now.After(st.lockedUntil) && now.Sub(st.lastSeen) > g.lockDuration {
				delete(m, k)
			}
		}
	}
}

func cryptoRandInt(max int) int {
	if max <= 1 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return int(n.Int64())
}

// GenerateCaptcha 生成一次性算术 SVG 图形验证码。
func (g *AdminLoginGuard) GenerateCaptcha() (id string, imageDataURL string, answer string) {
	a := cryptoRandInt(9) + 1
	b := cryptoRandInt(9) + 1
	op := "+"
	ans := a + b
	if cryptoRandInt(2) == 1 {
		op = "-"
		if a < b {
			a, b = b, a
		}
		ans = a - b
	}
	expr := fmt.Sprintf("%d %s %d = ?", a, op, b)
	id = uuid.NewString()
	answer = strconv.Itoa(ans)

	now := g.now()
	g.mu.Lock()
	if len(g.captchas) >= maxCaptchaEntries {
		for k, v := range g.captchas {
			if now.After(v.expiresAt) {
				delete(g.captchas, k)
			}
		}
	}
	// 如果清理后仍然达到上限，按随机遍历驱逐一部分最旧/多余项防止内存无限增长
	if len(g.captchas) >= maxCaptchaEntries {
		removed := 0
		for k := range g.captchas {
			delete(g.captchas, k)
			removed++
			if removed >= 256 {
				break
			}
		}
	}
	g.captchas[id] = captchaEntry{
		answer:    answer,
		expiresAt: now.Add(defaultCaptchaTTL),
	}
	g.mu.Unlock()

	svg := buildCaptchaSVG(expr)
	imageDataURL = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
	return id, imageDataURL, answer
}

// VerifyCaptcha 一次性校验验证码（无论对错立即消费删除，防止重放爆破）。
func (g *AdminLoginGuard) VerifyCaptcha(id, code string) bool {
	trimmedID := strings.TrimSpace(id)
	trimmedCode := strings.TrimSpace(code)
	if trimmedID == "" || trimmedCode == "" {
		return false
	}
	now := g.now()

	g.mu.Lock()
	entry, ok := g.captchas[trimmedID]
	delete(g.captchas, trimmedID)
	g.mu.Unlock()

	if !ok || now.After(entry.expiresAt) {
		return false
	}
	return strings.EqualFold(entry.answer, trimmedCode)
}

func buildCaptchaSVG(expr string) string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="128" height="40" viewBox="0 0 128 40">`)
	b.WriteString(`<rect width="128" height="40" rx="6" fill="#f1f5f9"/>`)
	colors := []string{"#94a3b8", "#64748b", "#3b82f6", "#6366f1"}
	for i := 0; i < 4; i++ {
		x1 := cryptoRandInt(40)
		y1 := cryptoRandInt(38) + 1
		x2 := 80 + cryptoRandInt(48)
		y2 := cryptoRandInt(38) + 1
		color := colors[cryptoRandInt(len(colors))]
		fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1" opacity="0.55"/>`, x1, y1, x2, y2, color)
	}
	for i := 0; i < 14; i++ {
		cx := cryptoRandInt(124) + 2
		cy := cryptoRandInt(36) + 2
		color := colors[cryptoRandInt(len(colors))]
		fmt.Fprintf(&b, `<circle cx="%d" cy="%d" r="1.2" fill="%s" opacity="0.45"/>`, cx, cy, color)
	}
	angle := cryptoRandInt(9) - 4
	fmt.Fprintf(&b, `<text x="64" y="26" text-anchor="middle" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="18" font-weight="700" fill="#1e293b" transform="rotate(%d 64 20)" letter-spacing="2">%s</text>`, angle, expr)
	b.WriteString(`</svg>`)
	return b.String()
}
