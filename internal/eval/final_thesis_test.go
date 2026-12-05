package eval

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

// This opt-in check validates the delivered file after local TOC pagination,
// rather than re-running the formatter and discarding those final mutations.
func TestFinalThesisAfterPagination(t *testing.T) {
	output := os.Getenv("PAPER_FINAL_THESIS_PATH")
	if output == "" {
		t.Skip("set PAPER_FINAL_THESIS_PATH, PAPER_PUBLIC_THESIS_INPUT and PAPER_SELECTED_TEMPLATE")
	}
	input := os.Getenv("PAPER_PUBLIC_THESIS_INPUT")
	profile, err := templateprofile.Extract(os.Getenv("PAPER_SELECTED_TEMPLATE"))
	if err != nil {
		t.Fatal(err)
	}
	before, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	after, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	oldStructure, err := repaircontract.CaptureStructure(input)
	if err != nil {
		t.Fatal(err)
	}
	newStructure, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatal(err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(before.Nodes))
	format, err := templateapply.ValidateRoleFormatPlan(context.Background(), output, profile, assignments)
	if err != nil {
		t.Fatal(err)
	}
	content := repaircontract.ValidateVisibleContentPreserved(before, after)
	structure := repaircontract.ValidateStructurePreserved(oldStructure, newStructure)
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "idempotence.docx")
	if err := os.WriteFile(copyPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := fileprocessor.RepairRunningHeaders(copyPath); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	idempotent := sha256.Sum256(data) == sha256.Sum256(again)
	report := map[string]any{"file": output, "sha256": fmt.Sprintf("%x", sha256.Sum256(data)), "format_issues": format, "content_issues": content, "structure_issues": structure, "running_repair_idempotent": idempotent, "whole_document_accuracy_claim": false}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".verification.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("delivered file: format=%d content=%d structure=%d idempotent=%v", len(format), len(content), len(structure), idempotent)
	if len(format)+len(content)+len(structure) > 0 || !idempotent {
		t.Fatal("final document failed validation; see bound verification report")
	}
}
