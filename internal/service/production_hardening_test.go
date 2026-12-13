package service

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openEmptySettingsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.SystemSetting{}); err != nil {
		t.Fatalf("automigrate system_settings: %v", err)
	}
	return db
}

func TestSystemSettingService_GetRawEmailSettings_SMTPFromAndAliases(t *testing.T) {
	origDB := database.DB
	database.DB = openEmptySettingsTestDB(t)
	defer func() { database.DB = origDB }()

	svc := &systemSettingService{}

	t.Run("parses SMTP_FROM display name and email with SMTP_PASSWORD alias", func(t *testing.T) {
		t.Setenv("SMTP_HOST", "smtp.example.com")
		t.Setenv("SMTP_PORT", "465")
		t.Setenv("SMTP_USER", "")
		t.Setenv("SMTP_USERNAME", "")
		t.Setenv("SMTP_PASS", "")
		t.Setenv("SMTP_PASSWORD", "dummy-test-smtp-token")
		t.Setenv("SMTP_FROM", "Orinovel <sender@example.com>")
		t.Setenv("SMTP_FROM_NAME", "")
		t.Setenv("SMTP_ENABLED", "")

		cfg, err := svc.GetRawEmailSettings()
		if err != nil {
			t.Fatalf("GetRawEmailSettings error: %v", err)
		}
		if cfg.Host != "smtp.example.com" || cfg.Port != 465 {
			t.Fatalf("unexpected host/port: %+v", cfg)
		}
		if cfg.Username != "sender@example.com" {
			t.Fatalf("Username = %q, want sender@example.com", cfg.Username)
		}
		if cfg.Password != "dummy-test-smtp-token" {
			t.Fatalf("Password = %q, want dummy-test-smtp-token", cfg.Password)
		}
		if cfg.FromName != "Orinovel" {
			t.Fatalf("FromName = %q, want Orinovel", cfg.FromName)
		}
		if !cfg.Enabled {
			t.Fatalf("expected Enabled=true when username and password exist")
		}
	})

	t.Run("SMTP_USER and SMTP_FROM_NAME override aliases", func(t *testing.T) {
		t.Setenv("SMTP_USER", "primary@example.com")
		t.Setenv("SMTP_USERNAME", "alias@example.com")
		t.Setenv("SMTP_PASS", "primary-pass")
		t.Setenv("SMTP_PASSWORD", "alias-pass")
		t.Setenv("SMTP_FROM", "Ignored <ignored@example.com>")
		t.Setenv("SMTP_FROM_NAME", "CustomDisplayName")

		cfg, err := svc.GetRawEmailSettings()
		if err != nil {
			t.Fatalf("GetRawEmailSettings error: %v", err)
		}
		if cfg.Username != "primary@example.com" {
			t.Fatalf("Username = %q, want primary@example.com", cfg.Username)
		}
		if cfg.Password != "primary-pass" {
			t.Fatalf("Password = %q, want primary-pass", cfg.Password)
		}
		if cfg.FromName != "CustomDisplayName" {
			t.Fatalf("FromName = %q, want CustomDisplayName", cfg.FromName)
		}
	})
}

func TestWechatLoginService_GenerateLoginURL_ValidatesConfig(t *testing.T) {
	t.Run("rejects empty AppID", func(t *testing.T) {
		svc := NewWechatLoginService(&config.Config{
			Wechat: config.WechatConfig{RedirectURL: "https://liyian.top/auth/callback/wechat"},
		})
		_, err := svc.GenerateLoginURL("state-1")
		if !errors.Is(err, ErrWechatConfigMissing) {
			t.Fatalf("expected ErrWechatConfigMissing, got %v", err)
		}
	})

	t.Run("rejects empty RedirectURL", func(t *testing.T) {
		svc := NewWechatLoginService(&config.Config{
			Wechat: config.WechatConfig{AppID: "wx_test_appid", RedirectURL: "   "},
		})
		_, err := svc.GenerateLoginURL("state-1")
		if !errors.Is(err, ErrWechatConfigMissing) {
			t.Fatalf("expected ErrWechatConfigMissing, got %v", err)
		}
	})

	t.Run("builds valid QRConnect URL when configured", func(t *testing.T) {
		svc := NewWechatLoginService(&config.Config{
			Wechat: config.WechatConfig{
				AppID:       "wx_test_appid",
				RedirectURL: "https://liyian.top/auth/callback/wechat",
			},
		})
		rawURL, err := svc.GenerateLoginURL("state-xyz")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		parsed, err := url.Parse(strings.TrimSuffix(rawURL, "#wechat_redirect"))
		if err != nil {
			t.Fatalf("invalid generated url %q: %v", rawURL, err)
		}
		q := parsed.Query()
		if q.Get("appid") != "wx_test_appid" {
			t.Fatalf("appid = %q", q.Get("appid"))
		}
		if q.Get("redirect_uri") != "https://liyian.top/auth/callback/wechat" {
			t.Fatalf("redirect_uri = %q", q.Get("redirect_uri"))
		}
		if q.Get("state") != "state-xyz" {
			t.Fatalf("state = %q", q.Get("state"))
		}
	})
}
