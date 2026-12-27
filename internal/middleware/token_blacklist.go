package middleware

import (
	"context"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// TokenBlacklist 令牌黑名单管理
type TokenBlacklist struct {
	mu        sync.Mutex
	blacklist map[string]time.Time
	cleanup   time.Duration
	stopCh    chan struct{}
	stopOnce  sync.Once
}

// NewTokenBlacklist 创建令牌黑名单实例
func NewTokenBlacklist(cleanup time.Duration) *TokenBlacklist {
	if cleanup <= 0 {
		cleanup = time.Hour
	}
	bl := &TokenBlacklist{
		blacklist: make(map[string]time.Time),
		cleanup:   cleanup,
		stopCh:    make(chan struct{}),
	}

	// 启动定期清理任务
	go bl.startCleanup()

	return bl
}

// NewTokenBlacklistWithContext 创建随上下文取消自动停止清理协程的令牌黑名单实例。
func NewTokenBlacklistWithContext(ctx context.Context, cleanup time.Duration) *TokenBlacklist {
	bl := NewTokenBlacklist(cleanup)
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				bl.Stop()
			case <-bl.stopCh:
			}
		}()
	}
	return bl
}

// Stop 优雅停止后台清理协程（幂等）。
func (bl *TokenBlacklist) Stop() {
	if bl == nil {
		return
	}
	bl.stopOnce.Do(func() {
		if bl.stopCh != nil {
			close(bl.stopCh)
		}
	})
}

// AddToken 添加令牌到黑名单
func (bl *TokenBlacklist) AddToken(tokenString string) error {
	// 解析令牌获取过期时间
	claims := &JWTClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		// 这里不需要实际验证签名，只需要获取过期时间
		return []byte("dummy"), nil
	})

	if err != nil && !token.Valid {
		return err
	}

	bl.mu.Lock()
	defer bl.mu.Unlock()

	// 添加到黑名单，保存过期时间
	bl.blacklist[tokenString] = claims.ExpiresAt.Time

	return nil
}

// IsTokenBlacklisted 检查令牌是否在黑名单中
func (bl *TokenBlacklist) IsTokenBlacklisted(tokenString string) bool {
	bl.mu.Lock()
	defer bl.mu.Unlock()

	_, exists := bl.blacklist[tokenString]
	return exists
}

// startCleanup 启动定期清理任务
func (bl *TokenBlacklist) startCleanup() {
	ticker := time.NewTicker(bl.cleanup)
	defer ticker.Stop()

	for {
		select {
		case <-bl.stopCh:
			return
		case <-ticker.C:
			bl.safeCleanupExpired()
		}
	}
}

func (bl *TokenBlacklist) safeCleanupExpired() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[TOKEN_BLACKLIST] cleanup panic recovered: %v\n%s", r, debug.Stack())
		}
	}()
	bl.cleanupExpired()
}

// cleanupExpired 清理过期的黑名单令牌
func (bl *TokenBlacklist) cleanupExpired() {
	now := time.Now()

	bl.mu.Lock()
	defer bl.mu.Unlock()

	for token, expiry := range bl.blacklist {
		if now.After(expiry) {
			delete(bl.blacklist, token)
		}
	}
}

// 全局令牌黑名单实例
var GlobalTokenBlacklist = NewTokenBlacklist(1 * time.Hour)
