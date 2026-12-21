package humanset

import (
	"bytes"
	"encoding/csv"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiffAnnotationFilesAcrossCategoriesAndApply(t *testing.T) {
	dir := copyExampleDataset(t)
	annAPath := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
	annBPath := filepath.Join(dir, "annotations", "example-dev-01", "annotator-b.json")

	// 示例集初始 A/B 应当完全一致
	diffs, err := DiffAnnotationFiles(annAPath, annBPath)
	if err != nil {
		t.Fatalf("DiffAnnotationFiles(identical) failed: %v", err)
	}
	if len(diffs) != 0 {
		t.Fatalf("expected 0 diffs on identical example annotations, got %#v", diffs)
	}

	// 修改 B：1 条节点角色分歧 + 1 条 apply 布尔分歧 + 1 条 table 类型分歧 + 1 条 page 缺失
	annB, err := LoadAnnotation(annBPath)
	if err != nil {
		t.Fatal(err)
	}
	applyFalse := false
	annB.Nodes[0].Role = "title"
	annB.Nodes[1].Apply = &applyFalse
	annB.Table[0].Kind = "layout_table"
	annB.Page = annB.Page[:len(annB.Page)-1]
	writeJSONFile(t, annBPath, annB)

	diffs, err = DiffAnnotationFiles(annAPath, annBPath)
	if err != nil {
		t.Fatalf("DiffAnnotationFiles(modified) failed: %v", err)
	}
	if len(diffs) != 4 {
		t.Fatalf("expected 4 diffs, got %d: %#v", len(diffs), diffs)
	}

	csvBytes, err := RenderDisagreementsCSV(diffs)
	if err != nil {
		t.Fatalf("RenderDisagreementsCSV failed: %v", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("CSV rows = %d, want 5 (1 header + 4 diffs)", len(rows))
	}
	joined := string(csvBytes)
	for _, want := range []string{"role", "role_apply", "table", "page", "<missing>"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("disagreements CSV missing %q", want)
		}
	}
}

func TestDiffAnnotationFilesRejectsDocIDMismatch(t *testing.T) {
	dir := filepath.Join("testdata", "example")
	annA := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
	annB := filepath.Join(dir, "annotations", "example-heldout-01", "annotator-b.json")
	if _, err := DiffAnnotationFiles(annA, annB); err == nil || !strings.Contains(err.Error(), "doc_id mismatch") {
		t.Fatalf("got err=%v, want doc_id mismatch", err)
	}
}
