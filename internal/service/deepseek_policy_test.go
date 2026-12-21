package service

import (
	"os"
	"path/filepath"
	"testing"
)

// 即使环境与 .env 同时声明启用并提供 cookie，工作流也不得创建 AI 客户端。
func TestWorkflowAIClientStaysDisabledEvenWhenConfigured(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envPath, []byte("DEEPSEEK_COOKIE=ds_session_id=file-cookie\nDEEPSEEK_ENABLED=true\n"), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}
	t.Setenv("PAPER_BACKEND_ENV_FILE", envPath)
	t.Setenv("DEEPSEEK_COOKIE", "ds_session_id=env-cookie")
	t.Setenv("DEEPSEEK_BEARER", "env-bearer")
	t.Setenv("DEEPSEEK_ENABLED", "true")

	if client := newDeepSeekSemanticBlockClient(); client != nil {
		t.Fatalf("newDeepSeekSemanticBlockClient() = %T, want nil (AI disabled by policy)", client)
	}
}
