package handler

import (
	"encoding/json"
	"errors"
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
	"github.com/paper-format-checker/backend/internal/middleware"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type tokenVersionStubUserService struct {
	service.UserService
	db       *gorm.DB
	password string
}

func (s *tokenVersionStubUserService) Login(account, password string) (*model.User, error) {
	var user model.User
	if err := s.db.Where("email = ?", account).First(&user).Error; err != nil {
		return nil, errors.New("invalid account or password")
	}
	if password != s.password {
		return nil, errors.New("invalid account or password")
	}
	return &user, nil
}

func (s *tokenVersionStubUserService) GetUserByID(id uuid.UUID) (*model.User, error) {
	var user model.User
	if err := s.db.Preload("Roles").First(&user, id).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func openTokenVersionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddls := []string{
		`CREATE TABLE users (
			id text PRIMARY KEY, username text, email text, password_hash text,
			full_name text, avatar text, status text, role text,
			token_version integer NOT NULL DEFAULT 0,
			free_checks integer DEFAULT 0, is_free_user integer DEFAULT 0,
			wechat_open_id text, alipay_open_id text, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE roles (
			id text PRIMARY KEY, name text, description text, type text, parent_id text,
			code text, sort_order integer, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE user_roles (user_id text, role_id text, created_at datetime, PRIMARY KEY (user_id, role_id))`,
		`CREATE TABLE token_blacklists (
			id text PRIMARY KEY, token text UNIQUE, token_type text, user_id text,
			expires_at datetime, revoked_at datetime, reason text, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE refresh_tokens (
			id text PRIMARY KEY, token text UNIQUE, user_id text,
			token_version integer NOT NULL DEFAULT 0,
			refresh_count integer NOT NULL DEFAULT 0, expires_at datetime, last_refreshed_at datetime,
			revoked integer NOT NULL DEFAULT 0, revoked_at datetime, revoked_reason text,
			created_at datetime, updated_at datetime
		)`,
	}
	for _, stmt := range ddls {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create test schema: %v", err)
		}
	}
	return db
}

type loginResponse struct {
	Data struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	} `json:"data"`
}

func TestTokenVersionSecondLoginKicksPreviousSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openTokenVersionTestDB(t)

	userID := uuid.New()
	hash, err := bcrypt.GenerateFromPassword([]byte("Admin!123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if err := db.Create(&model.User{
		ID: userID, Username: "admin", Email: "admin@example.com",
		PasswordHash: string(hash), Status: "active", Role: "admin",
	}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	cfg := &config.Config{JWT: config.JWTConfig{
		Secret:             "token-version-test-secret",
		AccessTokenExpiry:  time.Hour,
		RefreshTokenExpiry: 24 * time.Hour,
	}}
	h := &AuthHandler{
		config:                cfg,
		db:                    db,
		userService:           &tokenVersionStubUserService{db: db, password: "Admin!123"},
		tokenBlacklistService: service.NewTokenBlacklistService(db),
		refreshTokenService:   service.NewRefreshTokenService(db),
	}

	login := func() loginResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/auth/login",
			strings.NewReader(`{"email":"admin@example.com","password":"Admin!123"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		h.Login(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("login status = %d, body = %q", rec.Code, rec.Body.String())
		}
		var resp loginResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode login response: %v", err)
		}
		if resp.Data.AccessToken == "" || resp.Data.RefreshToken == "" {
			t.Fatal("login response missing tokens")
		}
		return resp
	}

	first := login()
	second := login()

	var user model.User
	if err := db.First(&user, userID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if user.TokenVersion != 2 {
		t.Fatalf("token_version = %d, want 2 after two logins", user.TokenVersion)
	}

	protected := gin.New()
	protected.GET("/protected", middleware.AuthMiddleware(cfg, db), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	checkAccess := func(token string, wantStatus int) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		protected.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("access status = %d, want %d; body = %q", rec.Code, wantStatus, rec.Body.String())
		}
	}
	checkAccess(first.Data.AccessToken, http.StatusUnauthorized) // 先登录的设备被踢
	checkAccess(second.Data.AccessToken, http.StatusOK)          // 后登录的设备可用

	refresh := func(token string, wantStatus int) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/auth/refresh",
			strings.NewReader(`{"refresh_token":"`+token+`"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		h.RefreshToken(c)
		if rec.Code != wantStatus {
			t.Fatalf("refresh status = %d, want %d; body = %q", rec.Code, wantStatus, rec.Body.String())
		}
	}
	refresh(first.Data.RefreshToken, http.StatusUnauthorized) // 旧 refresh 不能续命
	refresh(second.Data.RefreshToken, http.StatusOK)

	// 任意一端登出后，剩余会话同样失效
	logoutRec := httptest.NewRecorder()
	logoutCtx, _ := gin.CreateTestContext(logoutRec)
	logoutCtx.Set("user_id", userID)
	h.Logout(logoutCtx)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d, body = %q", logoutRec.Code, logoutRec.Body.String())
	}
	checkAccess(second.Data.AccessToken, http.StatusUnauthorized)
}
