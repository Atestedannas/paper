package humanset

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateExampleDataset(t *testing.T) {
	dir := filepath.Join("testdata", "example")
	summary, err := ValidateDataset(dir)
	if err != nil {
		t.Fatalf("ValidateDataset(example) failed: %v", err)
	}
	if !summary.ExampleOnly || summary.AnnotationStatus != StatusExampleNotCounted {
		t.Fatalf("summary = %#v, want ExampleOnly=true", summary)
	}
	if summary.DevDocs != 1 || summary.HeldOutDocs != 1 {
		t.Fatalf("dev=%d heldout=%d, want 1 and 1", summary.DevDocs, summary.HeldOutDocs)
	}
	if len(summary.IneligibleCategories) != 0 {
		t.Fatalf("ineligible categories = %v, want empty", summary.IneligibleCategories)
	}
	for _, cat := range AllCategories {
		res, ok := summary.AgreementByCategory[cat]
		if !ok || res.Pairs == 0 || !res.MeetsThreshold {
			t.Fatalf("category %s summary = %#v, want positive pairs and meets_threshold=true", cat, res)
		}
	}
}

func TestValidateDatasetRejectsViolations(t *testing.T) {
	t.Run("学校跨dev和heldout泄漏", func(t *testing.T) {
		dir := copyExampleDataset(t)
		m, err := LoadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Documents[1].SchoolID = m.Documents[0].SchoolID
		writeJSONFile(t, filepath.Join(dir, "manifest.json"), m)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "school_id") {
			t.Fatalf("got err=%v, want school_id leakage error", err)
		}
	})

	t.Run("模板跨dev和heldout泄漏", func(t *testing.T) {
		dir := copyExampleDataset(t)
		m, err := LoadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Documents[1].TemplateID = m.Documents[0].TemplateID
		writeJSONFile(t, filepath.Join(dir, "manifest.json"), m)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "template_id") {
			t.Fatalf("got err=%v, want template_id leakage error", err)
		}
	})

	t.Run("标注员A与B重复", func(t *testing.T) {
		dir := copyExampleDataset(t)
		m, err := LoadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Documents[0].AnnotatorB = "  alice "
		writeJSONFile(t, filepath.Join(dir, "manifest.json"), m)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "distinct") {
			t.Fatalf("got err=%v, want distinct participants error", err)
		}
	})

	t.Run("裁决人与标注员重复", func(t *testing.T) {
		dir := copyExampleDataset(t)
		m, err := LoadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Documents[0].Adjudicator = m.Documents[0].AnnotatorA
		writeJSONFile(t, filepath.Join(dir, "manifest.json"), m)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "distinct") {
			t.Fatalf("got err=%v, want distinct participants error", err)
		}
	})

	t.Run("缺少裁决文件", func(t *testing.T) {
		dir := copyExampleDataset(t)
		if err := os.Remove(filepath.Join(dir, "annotations", "example-dev-01", "adjudicated.json")); err != nil {
			t.Fatal(err)
		}
		if _, err := ValidateDataset(dir); err == nil {
			t.Fatal("expected error when adjudicated.json is missing")
		}
	})

	t.Run("留出集文件被篡改破坏冻结哈希", func(t *testing.T) {
		dir := copyExampleDataset(t)
		heldAdj := filepath.Join(dir, "annotations", "example-heldout-01", "adjudicated.json")
		ann, err := LoadAnnotation(heldAdj)
		if err != nil {
			t.Fatal(err)
		}
		ann.Nodes[0].EvidenceNote = "tampered note"
		writeJSONFile(t, heldAdj, ann)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "frozen heldout") {
			t.Fatalf("got err=%v, want frozen heldout hash mismatch", err)
		}
	})

	t.Run("未知JSON字段", func(t *testing.T) {
		dir := copyExampleDataset(t)
		p := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		modified := strings.Replace(string(raw), `"spec_version"`, `"unexpected_field": 1, "spec_version"`, 1)
		if err := os.WriteFile(p, []byte(modified), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("got err=%v, want unknown field error", err)
		}
	})

	t.Run("非法角色名", func(t *testing.T) {
		dir := copyExampleDataset(t)
		p := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
		ann, err := LoadAnnotation(p)
		if err != nil {
			t.Fatal(err)
		}
		ann.Nodes[0].Role = "invented_role"
		writeJSONFile(t, p, ann)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "invalid role") {
			t.Fatalf("got err=%v, want invalid role error", err)
		}
	})

	t.Run("源DOCX中不存在的NodeID", func(t *testing.T) {
		dir := copyExampleDataset(t)
		p := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
		ann, err := LoadAnnotation(p)
		if err != nil {
			t.Fatal(err)
		}
		ann.Nodes[0].NodeID = "p:NONEXISTENT"
		writeJSONFile(t, p, ann)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "not found in source.docx") {
			t.Fatalf("got err=%v, want missing node_id error", err)
		}
	})

	t.Run("缺少evidence_note", func(t *testing.T) {
		dir := copyExampleDataset(t)
		p := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
		ann, err := LoadAnnotation(p)
		if err != nil {
			t.Fatal(err)
		}
		ann.Nodes[0].EvidenceNote = "   "
		writeJSONFile(t, p, ann)
		if _, err := ValidateDataset(dir); err == nil || !strings.Contains(err.Error(), "evidence_note") {
			t.Fatalf("got err=%v, want missing evidence_note error", err)
		}
	})

	t.Run("类别κ低于门槛被标记为不可用", func(t *testing.T) {
		dir := copyExampleDataset(t)
		p := filepath.Join(dir, "annotations", "example-dev-01", "annotator-b.json")
		ann, err := LoadAnnotation(p)
		if err != nil {
			t.Fatal(err)
		}
		// 翻转大部分 node 角色制造低 κ
		for i := range ann.Nodes {
			ann.Nodes[i].Role = "unknown"
		}
		writeJSONFile(t, p, ann)
		summary, err := ValidateDataset(dir)
		if err != nil {
			t.Fatalf("ValidateDataset failed: %v", err)
		}
		found := false
		for _, cat := range summary.IneligibleCategories {
			if cat == "role" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected 'role' in ineligible_categories, got %v", summary.IneligibleCategories)
		}
	})
}

func copyExampleDataset(t *testing.T) string {
	t.Helper()
	srcRoot := filepath.Join("testdata", "example")
	dstRoot := t.TempDir()
	err := filepath.Walk(srcRoot, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dstRoot, rel)
		if info.IsDir() {
			return os.MkdirAll(dstPath, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		t.Fatalf("copy example dataset: %v", err)
	}
	return dstRoot
}

func writeJSONFile(t *testing.T, path string, value any) string {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}
