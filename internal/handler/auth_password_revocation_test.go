package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openAuthRevocationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddls := []string{
		`CREATE TABLE users (
			id text PRIMARY KEY,
			username text UNIQUE NOT NULL,
			email text UNIQUE NOT NULL,
			password_hash text NOT NULL,
			full_name text,
			role text DEFAULT 'user',
			status text DEFAULT 'active',
			token_version integer NOT NULL DEFAULT 0,
			free_checks integer DEFAULT 0,
			is_free_user integer DEFAULT 0,
			created_at datetime,
			updated_at datetime,
			deleted_at datetime
		)`,
		`CREATE TABLE token_blacklists (
			id text PRIMARY KEY,
			token text UNIQUE NOT NULL,
			token_type text NOT NULL,
			user_id text NOT NULL,
			expires_at datetime NOT NULL,
			revoked_at datetime NOT NULL,
			reason text,
			created_at datetime,
			updated_at datetime
		)`,
		`CREATE TABLE refresh_tokens (
			id text PRIMARY KEY,
			token text UNIQUE NOT NULL,
			user_id text NOT NULL,
			token_version integer NOT NULL DEFAULT 0,
			refresh_count integer NOT NULL DEFAULT 0,
			expires_at datetime NOT NULL,
			last_refreshed_at datetime NOT NULL,
			revoked integer NOT NULL DEFAULT 0,
			revoked_at datetime,
			revoked_reason text,
			created_at datetime,
			updated_at datetime
		)`,
	}
	for _, stmt := range ddls {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

type changePasswordStubUserService struct {
	service.UserService
	db *gorm.DB
}

func (s *changePasswordStubUserService) ChangePassword(userID uuid.UUID, oldPassword, newPassword string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.MinCost)
	if err != nil {
		return err
	}
	return s.db.Model(&model.User{}).Where("id = ?", userID).Update("password_hash", string(hash)).Error
}

func TestPasswordChangeAndResetRevokeExistingSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openAuthRevocationTestDB(t)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	cfg := &config.Config{
		JWT: config.JWTConfig{
			AccessTokenExpiry:  time.Hour,
			RefreshTokenExpiry: 24 * time.Hour,
		},
	}

	t.Run("ChangePassword revokes prior access and refresh tokens", func(t *testing.T) {
		uid := uuid.New()
		oldHash, _ := bcrypt.GenerateFromPassword([]byte("OldPass!123"), bcrypt.MinCost)
		if err := db.Exec(`INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`,
			uid.String(), "alice", "alice@example.com", string(oldHash)).Error; err != nil {
			t.Fatalf("insert user: %v", err)
		}
		if err := db.Exec(`INSERT INTO refresh_tokens (id, token, user_id, expires_at, last_refreshed_at, revoked) VALUES (?, ?, ?, ?, ?, 0)`,
			uuid.NewString(), "rt-alice-1", uid.String(), time.Now().Add(24*time.Hour), time.Now()).Error; err != nil {
			t.Fatalf("insert refresh token: %v", err)
		}

		blacklistSvc := service.NewTokenBlacklistService(db)
		refreshSvc := service.NewRefreshTokenService(db)
		issuedAt := time.Now().Add(-5 * time.Minute)
		if blacklistSvc.AreUserAccessTokensRevoked(uid, issuedAt) {
			t.Fatal("user tokens should not be blacklisted before password change")
		}

		h := &AuthHandler{
			config:                cfg,
			db:                    db,
			userService:           &changePasswordStubUserService{db: db},
			tokenBlacklistService: blacklistSvc,
			refreshTokenService:   refreshSvc,
		}
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set("user_id", uid) })
		router.POST("/auth/change-password", h.ChangePassword)

		req := httptest.NewRequest(http.MethodPost, "/auth/change-password",
			strings.NewReader(`{"old_password":"OldPass!123","new_password":"NewPass!123"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("ChangePassword status = %d: %s", w.Code, w.Body.String())
		}
		if !blacklistSvc.AreUserAccessTokensRevoked(uid, issuedAt) {
			t.Fatal("expected prior access tokens revoked after ChangePassword")
		}
		var revokedCount int64
		if err := db.Model(&model.RefreshToken{}).Where("user_id = ? AND revoked = 1", uid.String()).Count(&revokedCount).Error; err != nil || revokedCount != 1 {
			t.Fatalf("expected refresh token marked revoked, count=%d err=%v", revokedCount, err)
		}
	})

	t.Run("ResetPasswordByCode revokes prior access and refresh tokens", func(t *testing.T) {
		uid := uuid.New()
		oldHash, _ := bcrypt.GenerateFromPassword([]byte("OldPass!123"), bcrypt.MinCost)
		if err := db.Exec(`INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`,
			uid.String(), "bob", "bob@example.com", string(oldHash)).Error; err != nil {
			t.Fatalf("insert user: %v", err)
		}
		if err := db.Exec(`INSERT INTO refresh_tokens (id, token, user_id, expires_at, last_refreshed_at, revoked) VALUES (?, ?, ?, ?, ?, 0)`,
			uuid.NewString(), "rt-bob-1", uid.String(), time.Now().Add(24*time.Hour), time.Now()).Error; err != nil {
			t.Fatalf("insert refresh token: %v", err)
		}

		resetTok := "reset-tok-" + uuid.NewString()
		passwordResetMu.Lock()
		passwordResetTokens[resetTok] = passwordResetToken{Email: "bob@example.com", ExpiresAt: time.Now().Add(10 * time.Minute)}
		passwordResetMu.Unlock()

		blacklistSvc := service.NewTokenBlacklistService(db)
		refreshSvc := service.NewRefreshTokenService(db)
		issuedAt := time.Now().Add(-5 * time.Minute)

		h := &AuthHandler{
			config:                cfg,
			db:                    db,
			tokenBlacklistService: blacklistSvc,
			refreshTokenService:   refreshSvc,
		}
		router := gin.New()
		router.POST("/auth/reset-password", h.ResetPasswordByCode)

		req := httptest.NewRequest(http.MethodPost, "/auth/reset-password",
			strings.NewReader(`{"reset_token":"`+resetTok+`","new_password":"NewPass!456"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("ResetPasswordByCode status = %d: %s", w.Code, w.Body.String())
		}
		if !blacklistSvc.AreUserAccessTokensRevoked(uid, issuedAt) {
			t.Fatal("expected prior access tokens revoked after ResetPasswordByCode")
		}
		var revokedCount int64
		if err := db.Model(&model.RefreshToken{}).Where("user_id = ? AND revoked = 1", uid.String()).Count(&revokedCount).Error; err != nil || revokedCount != 1 {
			t.Fatalf("expected refresh token marked revoked, count=%d err=%v", revokedCount, err)
		}
	})
}
