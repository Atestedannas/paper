package migrations

import (
	"os"
	"strings"
	"testing"
)

func TestRBACEnhancedIndexesAreIdempotent(t *testing.T) {
	source, err := os.ReadFile("migration_rbac_enhanced.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(source), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CREATE INDEX ") && !strings.HasPrefix(line, "CREATE INDEX IF NOT EXISTS ") {
			t.Fatalf("non-idempotent index statement: %s", line)
		}
	}
}
