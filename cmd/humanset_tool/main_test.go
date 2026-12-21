package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/eval/humanset"
)

func TestHumansetToolCLIWorkflow(t *testing.T) {
	tmpDir := t.TempDir()
	srcDOCX := filepath.Join("..", "..", "internal", "eval", "humanset", "testdata", "example", "docs", "example-dev-01", "source.docx")
	wsDir := filepath.Join(tmpDir, "ws")

	if err := runExportWorksheets([]string{"-source", srcDOCX, "-doc-id", "cli-doc", "-out-dir", wsDir}); err != nil {
		t.Fatalf("runExportWorksheets failed: %v", err)
	}
	for _, fn := range []string{"nodes.csv", "page.csv", "table.csv", "header_footer.csv", "toc.csv", "rule.csv", "output.csv", "protected_output.csv", "README-worksheets.md"} {
		if _, err := os.Stat(filepath.Join(wsDir, fn)); err != nil {
			t.Fatalf("missing worksheet %s: %v", fn, err)
		}
	}

	// 测试 skeleton + import-csv -category page + diff-annotations
	skelDir := filepath.Join(tmpDir, "ds")
	docRel := filepath.ToSlash(filepath.Join("docs", "cli-doc", "source.docx"))
	docDst := filepath.Join(skelDir, filepath.FromSlash(docRel))
	if err := os.MkdirAll(filepath.Dir(docDst), 0o755); err != nil {
		t.Fatal(err)
	}
	rawDocx, err := os.ReadFile(srcDOCX)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docDst, rawDocx, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runSkeleton([]string{"-dir", skelDir, "-doc-id", "cli-doc", "-source", docRel, "-date", "2026-12-15"}); err != nil {
		t.Fatalf("runSkeleton failed: %v", err)
	}

	annA := filepath.Join(skelDir, "annotations", "cli-doc", "annotator-a.json")
	annB := filepath.Join(skelDir, "annotations", "cli-doc", "annotator-b.json")
	pageA := filepath.Join(tmpDir, "pageA.csv")
	pageB := filepath.Join(tmpDir, "pageB.csv")
	if err := os.WriteFile(pageA, []byte("section_id,property,want,evidence_note\nsection:1,pgSz/@w,11906,A4宽\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pageB, []byte("section_id,property,want,evidence_note\nsection:1,pgSz/@w,12240,Letter宽\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runImportCSV([]string{"-category", "page", "-csv", pageA, "-out", annA}); err != nil {
		t.Fatalf("runImportCSV(page A) failed: %v", err)
	}
	if err := runImportCSV([]string{"-category", "page", "-csv", pageB, "-out", annB}); err != nil {
		t.Fatalf("runImportCSV(page B) failed: %v", err)
	}

	diffOut := filepath.Join(tmpDir, "diffs.csv")
	if err := runDiffAnnotations([]string{"-a", annA, "-b", annB, "-out", diffOut}); err != nil {
		t.Fatalf("runDiffAnnotations failed: %v", err)
	}
	diffRaw, err := os.ReadFile(diffOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diffRaw), "section:1|pgSz/@w") || !strings.Contains(string(diffRaw), "11906") || !strings.Contains(string(diffRaw), "12240") {
		t.Fatalf("unexpected diff CSV output:\n%s", string(diffRaw))
	}

	// 测试 export-records (dev)
	exampleDir := filepath.Join("..", "..", "internal", "eval", "humanset", "testdata", "example")
	recOut := filepath.Join(tmpDir, "dev.json")
	if err := runExportRecords([]string{"-dir", exampleDir, "-split", humanset.SplitDev, "-out", recOut}); err != nil {
		t.Fatalf("runExportRecords(dev) failed: %v", err)
	}
	if _, err := os.Stat(recOut); err != nil {
		t.Fatalf("missing exported dev records: %v", err)
	}
}
