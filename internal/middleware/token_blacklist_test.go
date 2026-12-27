package middleware

import (
	"context"
	"testing"
	"time"
)

func TestTokenBlacklistStopIsIdempotent(t *testing.T) {
	bl := NewTokenBlacklist(10 * time.Millisecond)
	bl.Stop()
	// 重复调用 Stop 不应 panic（如重复 close channel）
	bl.Stop()

	select {
	case <-bl.stopCh:
	default:
		t.Fatalf("expected stopCh to be closed after Stop()")
	}
}

func TestTokenBlacklistWithContextStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	bl := NewTokenBlacklistWithContext(ctx, 10*time.Millisecond)
	cancel()

	select {
	case <-bl.stopCh:
	case <-time.After(time.Second):
		t.Fatalf("expected token blacklist cleanup goroutine to stop on context cancel")
	}
}
