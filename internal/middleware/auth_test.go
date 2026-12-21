package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestEffectiveUserRoleUsesAssignedSuperAdminRole(t *testing.T) {
	user := &model.User{Role: "admin", Roles: []model.Role{{Code: "super_admin"}}}

	if got := effectiveUserRole(user); got != "super_admin" {
		t.Fatalf("effectiveUserRole() = %q, want super_admin", got)
	}
}

func TestResolveAdminResourceMatchesPermissionPrefixes(t *testing.T) {
	tests := map[string]string{
		"/api/v1/admin/settings/payment/alipay":  "payment",
		"/api/v1/admin/settings/support-contact": "support",
		"/api/v1/admin/permission-packages":      "rbac",
	}

	for path, want := range tests {
		if got := resolveAdminResource(path); got != want {
			t.Fatalf("resolveAdminResource(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestAdminRBACAllowsCurrentUserMenuTreeWithoutPermissionLookup(t *testing.T) {
	allowed := []string{
		"/api/v1/admin/menus/user-tree",
		"/api/admin/menus/user-tree",
		"/api/v1/admin/menus/user",
		"/api/admin/menus/user",
	}

	for _, path := range allowed {
		t.Run(path, func(t *testing.T) {
			if !isAdminRBACSelfMenuPath(path) {
				t.Fatalf("isAdminRBACSelfMenuPath(%q) = false, want true", path)
			}
		})
	}
}

func TestAdminRBACDoesNotBypassGeneralMenuManagement(t *testing.T) {
	blocked := []string{
		"/api/v1/admin/menus",
		"/api/v1/admin/menus/tree",
		"/api/admin/menus",
		"/api/admin/menus/tree",
	}

	for _, path := range blocked {
		t.Run(path, func(t *testing.T) {
			if isAdminRBACSelfMenuPath(path) {
				t.Fatalf("isAdminRBACSelfMenuPath(%q) = true, want false", path)
			}
		})
	}
}

func TestAdminMiddlewareAllowsAuthenticatedUserMenuTreeForNonAdmin(t *testing.T) {
	rec := performAdminMiddlewareRequest("/api/v1/admin/menus/user-tree", "user")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
	}
}

func TestAdminMiddlewareStillBlocksNonAdminMenuManagement(t *testing.T) {
	rec := performAdminMiddlewareRequest("/api/v1/admin/menus", "user")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusForbidden, rec.Body.String())
	}
}

func performAdminMiddlewareRequest(path, role string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/*path", func(c *gin.Context) {
		c.Set("user_id", uuid.New())
		c.Set("role", role)
		c.Next()
	}, AdminMiddleware(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	router.ServeHTTP(rec, req)
	return rec
}

func TestGenerateRefreshTokenUniqueJTIAndConcurrency(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{
			Secret:             "unit-test-signing-key-not-used-in-prod",
			RefreshTokenExpiry: 24 * time.Hour,
		},
	}
	userID := uuid.New()
	verifyUniqueTokens := func(t *testing.T, tokens []string) {
		t.Helper()
		seenTokens := make(map[string]struct{}, len(tokens))
		seenJTIs := make(map[string]struct{}, len(tokens))
		for _, tok := range tokens {
			if tok == "" {
				t.Fatal("generated empty refresh token")
			}
			if _, dup := seenTokens[tok]; dup {
				t.Fatalf("duplicate refresh token generated: %q", tok)
			}
			seenTokens[tok] = struct{}{}

			var claims JWTClaims
			parsed, err := jwt.ParseWithClaims(tok, &claims, func(token *jwt.Token) (any, error) {
				return []byte(cfg.JWT.Secret), nil
			})
			if err != nil || !parsed.Valid {
				t.Fatalf("parse refresh token failed: err=%v valid=%t", err, parsed != nil && parsed.Valid)
			}
			if claims.ID == "" {
				t.Fatal("refresh token missing jti (claims.ID)")
			}
			if _, err := uuid.Parse(claims.ID); err != nil {
				t.Fatalf("refresh token jti is not valid uuid: %q (%v)", claims.ID, err)
			}
			if _, dup := seenJTIs[claims.ID]; dup {
				t.Fatalf("duplicate refresh token jti: %q", claims.ID)
			}
			seenJTIs[claims.ID] = struct{}{}
		}
	}

	// 同秒连续串行调用
	serialTokens := make([]string, 0, 100)
	for i := 0; i < 100; i++ {
		tok, _, err := GenerateRefreshToken(cfg, userID, 0)
		if err != nil {
			t.Fatalf("GenerateRefreshToken serial #%d err = %v", i, err)
		}
		serialTokens = append(serialTokens, tok)
	}
	verifyUniqueTokens(t, serialTokens)

	// 并发生成（配合 -race）
	const workers = 32
	const perWorker = 20
	results := make(chan string, workers*perWorker)
	errs := make(chan error, workers*perWorker)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				tok, _, err := GenerateRefreshToken(cfg, userID, 0)
				if err != nil {
					errs <- err
					return
				}
				results <- tok
			}
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("GenerateRefreshToken concurrent err = %v", err)
	}
	concurrentTokens := make([]string, 0, workers*perWorker)
	for tok := range results {
		concurrentTokens = append(concurrentTokens, tok)
	}
	verifyUniqueTokens(t, concurrentTokens)
}

func TestGenerateTokenUniqueJTIAndConcurrency(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{
			Secret:            "unit-test-signing-key-not-used-in-prod",
			AccessTokenExpiry: time.Hour,
		},
	}
	userID := uuid.New()
	verifyUniqueAccessTokens := func(t *testing.T, tokens []string) {
		t.Helper()
		seenTokens := make(map[string]struct{}, len(tokens))
		seenJTIs := make(map[string]struct{}, len(tokens))
		for _, tok := range tokens {
			if tok == "" {
				t.Fatal("generated empty access token")
			}
			if _, dup := seenTokens[tok]; dup {
				t.Fatalf("duplicate access token generated: %q", tok)
			}
			seenTokens[tok] = struct{}{}

			var claims JWTClaims
			parsed, err := jwt.ParseWithClaims(tok, &claims, func(token *jwt.Token) (any, error) {
				return []byte(cfg.JWT.Secret), nil
			})
			if err != nil || !parsed.Valid {
				t.Fatalf("parse access token failed: err=%v valid=%t", err, parsed != nil && parsed.Valid)
			}
			if claims.ID == "" {
				t.Fatal("access token missing jti (claims.ID)")
			}
			if _, err := uuid.Parse(claims.ID); err != nil {
				t.Fatalf("access token jti is not valid uuid: %q (%v)", claims.ID, err)
			}
			if _, dup := seenJTIs[claims.ID]; dup {
				t.Fatalf("duplicate access token jti: %q", claims.ID)
			}
			seenJTIs[claims.ID] = struct{}{}
		}
	}

	serialTokens := make([]string, 0, 100)
	for i := 0; i < 100; i++ {
		tok, err := GenerateToken(cfg, userID, "same-second-user", 0)
		if err != nil {
			t.Fatalf("GenerateToken serial #%d err = %v", i, err)
		}
		serialTokens = append(serialTokens, tok)
	}
	verifyUniqueAccessTokens(t, serialTokens)

	const workers = 32
	const perWorker = 20
	results := make(chan string, workers*perWorker)
	errs := make(chan error, workers*perWorker)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				tok, err := GenerateToken(cfg, userID, "same-second-user", 0)
				if err != nil {
					errs <- err
					return
				}
				results <- tok
			}
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("GenerateToken concurrent err = %v", err)
	}
	concurrentTokens := make([]string, 0, workers*perWorker)
	for tok := range results {
		concurrentTokens = append(concurrentTokens, tok)
	}
	verifyUniqueAccessTokens(t, concurrentTokens)
}

func TestAbortUnauthorizedDrainsSmallRequestBodyWithoutReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.PUT("/protected", func(c *gin.Context) {
		abortUnauthorized(c, "缺少认证信息，请先登录")
	})

	srv := httptest.NewServer(router)
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	for i := 0; i < 30; i++ {
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/protected", strings.NewReader(`{"note":"unauth"}`))
		if err != nil {
			t.Fatalf("NewRequest #%d: %v", i, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Close = true
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("client.Do #%d failed: %v", i, err)
		}
		_, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status #%d = %d, want 401", i, resp.StatusCode)
		}
	}
}

func TestAuthMiddlewareRejectsTokenWithoutExpiresAt(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE token_blacklists (id text PRIMARY KEY, token text UNIQUE, token_type text, user_id text, expires_at datetime, revoked_at datetime, reason text, created_at datetime, updated_at datetime)`).Error; err != nil {
		t.Fatalf("create token_blacklists: %v", err)
	}

	cfg := &config.Config{
		JWT: config.JWTConfig{
			Secret: "unit-test-signing-key-not-used-in-prod",
		},
	}

	claims := JWTClaims{
		UserID:   uuid.New(),
		Username: "no-exp-user",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:       uuid.NewString(),
			IssuedAt: jwt.NewNumericDate(time.Now()),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenStr, err := tok.SignedString([]byte(cfg.JWT.Secret))
	if err != nil {
		t.Fatalf("sign token without exp: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.GET("/protected", AuthMiddleware(cfg, db), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+tokenStr)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d (must reject token without exp without panic); body = %q", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}
