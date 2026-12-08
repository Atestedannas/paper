package service

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func TestTokenBlacklistUsesFixedLengthTokenHash(t *testing.T) {
	raw := "header.payload.signature"
	hash := tokenHash(raw)
	if hash == raw || len(hash) != 64 {
		t.Fatalf("token was not SHA-256 hashed: %q", hash)
	}
}

func TestIsAccessTokenRevokedCombinedQuery(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.TokenBlacklist{}); err != nil {
		t.Fatalf("automigrate token_blacklists: %v", err)
	}

	svc := NewTokenBlacklistService(db)
	userID := uuid.New()
	now := time.Now()
	issuedOld := now.Add(-10 * time.Minute)
	issuedFresh := now.Add(10 * time.Second)

	if svc.IsAccessTokenRevoked("clean.jwt.token", userID, issuedOld) {
		t.Fatalf("expected clean token not to be revoked")
	}

	// 1. 单个 token 加入黑名单
	if err := svc.AddToken("single.revoked.token", model.TokenTypeAccess, userID, now.Add(time.Hour), "logout"); err != nil {
		t.Fatalf("add token: %v", err)
	}
	if !svc.IsAccessTokenRevoked("single.revoked.token", userID, issuedFresh) {
		t.Fatalf("expected blacklisted single token to be revoked")
	}

	// 2. 整用户全局吊销：早于或等于吊销时间的 token 被拒绝，晚于吊销时间的放行
	if err := svc.RevokeUserAccessTokens(userID, now.Add(time.Hour), "password_changed"); err != nil {
		t.Fatalf("revoke user tokens: %v", err)
	}
	if !svc.IsAccessTokenRevoked("other.old.token", userID, issuedOld) {
		t.Fatalf("expected pre-revocation token to be rejected")
	}
	if svc.IsAccessTokenRevoked("other.fresh.token", userID, issuedFresh) {
		t.Fatalf("expected post-revocation token to pass")
	}
}
