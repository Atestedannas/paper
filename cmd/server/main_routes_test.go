package main

import (
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/config"
)

func TestMainDoesNotRegisterDuplicateAlipayLoginURLRoutes(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}

	count := strings.Count(string(source), `"/alipay/login-url"`)
	if count != 2 {
		t.Fatalf("alipay login-url route registrations = %d, want 2 (/api/auth and /api/v1/auth)", count)
	}
}

func TestMainPreservesOAuthRoutesForBaseAndV1Auth(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(source)

	for _, route := range []string{`"/wechat/login-url"`, `"/alipay/qr-session"`, `"/alipay/qr-session/:session_id/status"`} {
		if count := strings.Count(text, route); count != 2 {
			t.Fatalf("%s registrations = %d, want 2 (/api/auth and /api/v1/auth)", route, count)
		}
	}

	if count := strings.Count(text, `"/wechat/callback"`); count != 4 {
		t.Fatalf("wechat callback registrations = %d, want 4 (GET/POST for /api/auth and /api/v1/auth)", count)
	}
}

func TestMainDoesNotKillExistingProcessOnPortConflict(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(source)

	if strings.Contains(text, "killProcessUsingPort(cfg.Server.Port)") {
		t.Fatal("server startup must not kill the process already listening on the configured port")
	}
	if strings.Contains(text, "isPortInUse(cfg.Server.Port)") {
		t.Fatal("server startup must not release a probe listener before binding the real server")
	}
	if !strings.Contains(text, "server.ListenAndServe()") {
		t.Fatal("server startup must bind the configured port through ListenAndServe")
	}
}

func TestMainUsesOneWildcardNameForAdminUserRoutes(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}

	if strings.Contains(string(source), `"/users/:user_id/`) {
		t.Fatal("admin user routes must use the existing :id wildcard name to avoid Gin route conflicts")
	}
}

func TestMainRegistersFrontendRequiredRoutes(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(source)

	for _, route := range []string{
		`"/forgot-password"`,
		`"/verify-reset-code"`,
		`"/reset-password"`,
		`"/config/public/billing"`,
		`"/permission-packages"`,
		`"/data-rules"`,
		`"/users/:id/data-scope"`,
		`"/users/:id/data-filter"`,
		`"/users/:id/field-permissions"`,
	} {
		if !strings.Contains(text, route) {
			t.Fatalf("main.go does not register frontend route fragment %s", route)
		}
	}
}

func TestMainRegistersFrontendV2WorkflowRoutes(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(source)

	for _, route := range []string{
		`apiV2.POST("/templates/compile"`,
		`apiV2.POST("/papers"`,
		`apiV2.POST("/jobs/:job_id/run"`,
		`apiV2.GET("/jobs/:job_id"`,
		`apiV2.GET("/jobs/:job_id/download"`,
		`papers.POST("/upload"`,
	} {
		if !strings.Contains(text, route) {
			t.Fatalf("main.go does not register frontend v2 workflow route fragment %s", route)
		}
	}
}

func TestMainRequiresLoginForPreviouslyPublicServiceRoutes(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(source)

	for _, route := range []string{
		`api.PUT("/order/:id/status", middleware.AuthMiddleware(cfg, database.DB),`,
		`api.PUT("/order/:id/status", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(),`,
		`apiV1.GET("/universities/:id/download-template", middleware.AuthMiddleware(cfg, database.DB),`,
		`auth.GET("/config/system", middleware.AuthMiddleware(cfg, database.DB), configHandler.GetSystemConfig)`,
		`auth.GET("/config/paper-check", middleware.AuthMiddleware(cfg, database.DB), configHandler.GetPaperCheckConfig)`,
	} {
		if !strings.Contains(text, route) {
			t.Fatalf("service route is missing authentication: %s", route)
		}
	}

	if strings.Contains(text, `order.PUT("/:id/status"`) {
		t.Fatal("normal user order group must not expose PUT /:id/status")
	}
}

func TestBuildAllowedOriginMatcher(t *testing.T) {
	t.Run("release mode restricts origins to allowlist and rejects localhost or evil domains", func(t *testing.T) {
		t.Setenv("CORS_ALLOWED_ORIGINS", "https://admin.liyian.top, https://app.liyian.top/")
		t.Setenv("FRONTEND_URL", "https://liyian.top")
		t.Setenv("SITE_URL", "")
		matcher := buildAllowedOriginMatcher(&config.Config{
			Server: config.ServerConfig{Env: "production"},
			Alipay: config.AlipayConfig{RedirectURL: "https://pay.liyian.top/auth/callback/alipay"},
		})
		for _, okOrigin := range []string{
			"https://admin.liyian.top",
			"https://app.liyian.top",
			"https://liyian.top",
			"https://pay.liyian.top",
		} {
			if !matcher(okOrigin) {
				t.Errorf("expected origin %q to be allowed", okOrigin)
			}
		}
		for _, blockedOrigin := range []string{
			"https://evil.example.com",
			"http://localhost:5173",
			"http://127.0.0.1:8002",
			"",
			"null",
		} {
			if matcher(blockedOrigin) {
				t.Errorf("expected origin %q to be blocked in release mode", blockedOrigin)
			}
		}
	})

	t.Run("non-release mode allows localhost dev origin but blocks unknown external origins", func(t *testing.T) {
		t.Setenv("CORS_ALLOWED_ORIGINS", "")
		t.Setenv("FRONTEND_URL", "")
		t.Setenv("SITE_URL", "")
		matcher := buildAllowedOriginMatcher(&config.Config{
			Server: config.ServerConfig{Env: "development"},
		})
		if !matcher("http://localhost:5173") || !matcher("http://127.0.0.1:3000") {
			t.Fatal("expected localhost and 127.0.0.1 allowed in debug mode")
		}
		if matcher("https://evil.example.com") {
			t.Fatal("expected unknown third-party origin blocked even in debug mode")
		}
	})
}
