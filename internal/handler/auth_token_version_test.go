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
			free_checks integer DEFAULT 0, paper_quota integer DEFAULT 0, is_free_user integer DEFAULT 0,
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

	// 核验被踢响应带 session_kicked 错误码，且旧 refresh_token 记录已显式标为 revoked
	kickedRec := httptest.NewRecorder()
	kickedReq := httptest.NewRequest(http.MethodGet, "/protected", nil)
	kickedReq.Header.Set("Authorization", "Bearer "+first.Data.AccessToken)
	protected.ServeHTTP(kickedRec, kickedReq)
	if !strings.Contains(kickedRec.Body.String(), "session_kicked") {
		t.Fatalf("expected session_kicked error code, got %q", kickedRec.Body.String())
	}
	var oldRT model.RefreshToken
	if err := db.Where("token = ?", first.Data.RefreshToken).First(&oldRT).Error; err != nil {
		t.Fatalf("query old refresh token: %v", err)
	}
	if !oldRT.Revoked {
		t.Fatalf("expected previous refresh token to be explicitly revoked after new login")
	}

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

func TestAdminLoginCaptchaLockoutAndCustomRoleAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openTokenVersionTestDB(t)
	if err := db.Exec(`CREATE TABLE role_menus (role_id text, menu_id text, created_at datetime, PRIMARY KEY (role_id, menu_id))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE menus (id text PRIMARY KEY, name text, title text, path text, permission text, visible integer)`).Error; err != nil {
		t.Fatal(err)
	}

	opsID := uuid.New()
	normalID := uuid.New()
	opsRoleID := uuid.New()
	menuID := uuid.New()

	if err := db.Create(&model.User{ID: opsID, Username: "ops", Email: "ops@example.com", PasswordHash: "x", Status: "active", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{ID: normalID, Username: "stu", Email: "stu@example.com", PasswordHash: "x", Status: "active", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO roles (id, name, code, type) VALUES (?, '运维人员', 'site_ops', 'business')`, opsRoleID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, opsID, opsRoleID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO menus (id, name, title, path, permission, visible) VALUES (?, 'admin-papers', '论文管理', '/admin/papers', 'paper:list', 1)`, menuID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO role_menus (role_id, menu_id) VALUES (?, ?)`, opsRoleID, menuID).Error; err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{JWT: config.JWTConfig{
		Secret:             "admin-login-test-secret",
		AccessTokenExpiry:  time.Hour,
		RefreshTokenExpiry: 24 * time.Hour,
	}}
	guard := middleware.NewAdminLoginGuard(3, 15*time.Minute)
	h := &AuthHandler{
		config:                cfg,
		db:                    db,
		userService:           &tokenVersionStubUserService{db: db, password: "Ops!1234"},
		tokenBlacklistService: service.NewTokenBlacklistService(db),
		refreshTokenService:   service.NewRefreshTokenService(db),
		loginGuard:            guard,
	}

	doLogin := func(email, password, capID, capCode string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		body := `{"email":"` + email + `","password":"` + password + `","captcha_id":"` + capID + `","captcha_code":"` + capCode + `"}`
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/admin/login", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.RemoteAddr = "203.0.113.88:5555"
		h.AdminLogin(c)
		return rec
	}

	// 1. 普通用户即使密码与验证码正确，也不允许登录后台
	id1, _, ans1 := guard.GenerateCaptcha()
	if rec := doLogin("stu@example.com", "Ops!1234", id1, ans1); rec.Code != http.StatusForbidden {
		t.Fatalf("normal user status = %d, want 403; body=%q", rec.Code, rec.Body.String())
	}

	// 2. 自定义角色（主 role=user，但绑定了 role_menus）允许登录后台，并返回 can_access_admin=true
	id2, _, ans2 := guard.GenerateCaptcha()
	recOps := doLogin("ops@example.com", "Ops!1234", id2, ans2)
	if recOps.Code != http.StatusOK || !strings.Contains(recOps.Body.String(), `"can_access_admin":true`) {
		t.Fatalf("custom ops role login status = %d, body=%q", recOps.Code, recOps.Body.String())
	}

	// 3. 验证码不可重放
	if rec := doLogin("ops@example.com", "Ops!1234", id2, ans2); rec.Code != http.StatusBadRequest {
		t.Fatalf("replayed captcha status = %d, want 400", rec.Code)
	}

	// 4. 连续失败到达上限后锁定 15 分钟
	id3, _, _ := guard.GenerateCaptcha()
	doLogin("ops@example.com", "wrong", id3, "999")
	id4, _, _ := guard.GenerateCaptcha()
	if rec := doLogin("ops@example.com", "wrong", id4, "999"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("lockout status = %d, want 429; body=%q", rec.Code, rec.Body.String())
	}
}
