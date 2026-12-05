package verify

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenXMLSchemaValidationFailsClosedWhenRequired(t *testing.T) {
	t.Setenv("OPENXML_VALIDATOR_REQUIRED", "true")
	t.Setenv("OPENXML_VALIDATOR_BIN", filepath.Join(t.TempDir(), "missing-validator"))
	if runtime.GOOS == "windows" {
		t.Setenv("PATH", "")
	} else {
		t.Setenv("PATH", "/nonexistent")
	}

	result := Result{}
	addOpenXMLSchemaIssues(context.Background(), "paper.docx", &result)
	if len(result.FatalIssues) != 1 || result.FatalIssues[0].Kind != "openxml_schema_validator_failed" {
		t.Fatalf("FatalIssues = %#v", result.FatalIssues)
	}
}

func TestOpenXMLSchemaValidationCanBeOptionalForLocalTests(t *testing.T) {
	t.Setenv("OPENXML_VALIDATOR_REQUIRED", "false")
	t.Setenv("OPENXML_VALIDATOR_BIN", "")
	t.Setenv("PATH", "")

	result := Result{}
	addOpenXMLSchemaIssues(context.Background(), "paper.docx", &result)
	if len(result.FatalIssues) != 0 {
		t.Fatalf("FatalIssues = %#v", result.FatalIssues)
	}
}
