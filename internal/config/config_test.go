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
