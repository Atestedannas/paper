package service

import (
	"testing"
)

func TestTokenBlacklistUsesFixedLengthTokenHash(t *testing.T) {
	raw := "header.payload.signature"
	hash := tokenHash(raw)
	if hash == raw || len(hash) != 64 {
		t.Fatalf("token was not SHA-256 hashed: %q", hash)
	}
}
