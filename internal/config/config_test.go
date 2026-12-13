package config

import (
	"strings"
	"testing"
	"time"
)

func TestConfigValidateRejectsDefaultJWTSecret(t *testing.T) {
	config := &Config{
		Server: ServerConfig{Port: 8000},
		JWT:    JWTConfig{Secret: "your-secret-key", AccessTokenExpiry: time.Hour, RefreshTokenExpiry: time.Hour},
		File:   FileConfig{MaxSize: 1},
	}
	if err := config.Validate(); err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestConfigValidateAcceptsSecureConfiguration(t *testing.T) {
	config := &Config{
		Server: ServerConfig{Port: 8000},
		JWT:    JWTConfig{Secret: strings.Repeat("x", 32), AccessTokenExpiry: time.Hour, RefreshTokenExpiry: time.Hour},
		File:   FileConfig{MaxSize: 1},
	}
	if err := config.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestDeriveDefaultWechatRedirectURL(t *testing.T) {
	t.Run("prefers FRONTEND_URL", func(t *testing.T) {
		t.Setenv("FRONTEND_URL", "https://liyian.top/")
		t.Setenv("SITE_URL", "https://site.example.com")
		cfg := &Config{Alipay: AlipayConfig{RedirectURL: "http://other.example.com/auth/callback/alipay"}}
		got := deriveDefaultWechatRedirectURL(cfg)
		if got != "https://liyian.top/auth/callback/wechat" {
			t.Fatalf("got %q, want https://liyian.top/auth/callback/wechat", got)
		}
	})

	t.Run("falls back to SITE_URL", func(t *testing.T) {
		t.Setenv("FRONTEND_URL", "")
		t.Setenv("SITE_URL", "https://paper.example.com/app")
		got := deriveDefaultWechatRedirectURL(&Config{})
		if got != "https://paper.example.com/auth/callback/wechat" {
			t.Fatalf("got %q, want https://paper.example.com/auth/callback/wechat", got)
		}
	})

	t.Run("derives from ALIPAY_REDIRECT_URL frontend route", func(t *testing.T) {
		t.Setenv("FRONTEND_URL", "")
		t.Setenv("SITE_URL", "")
		cfg := &Config{Alipay: AlipayConfig{RedirectURL: "https://liyian.top/auth/callback/alipay"}}
		got := deriveDefaultWechatRedirectURL(cfg)
		if got != "https://liyian.top/auth/callback/wechat" {
			t.Fatalf("got %q, want https://liyian.top/auth/callback/wechat", got)
		}
	})

	t.Run("derives from ALIPAY_REDIRECT_URL backend route", func(t *testing.T) {
		t.Setenv("FRONTEND_URL", "")
		t.Setenv("SITE_URL", "")
		cfg := &Config{Alipay: AlipayConfig{RedirectURL: "https://liyian.top/api/v1/auth/alipay/callback"}}
		got := deriveDefaultWechatRedirectURL(cfg)
		if got != "https://liyian.top/api/v1/auth/wechat/callback" {
			t.Fatalf("got %q, want https://liyian.top/api/v1/auth/wechat/callback", got)
		}
	})

	t.Run("returns empty when no source configured", func(t *testing.T) {
		t.Setenv("FRONTEND_URL", "")
		t.Setenv("SITE_URL", "")
		if got := deriveDefaultWechatRedirectURL(&Config{}); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})
}
