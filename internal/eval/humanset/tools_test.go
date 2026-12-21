package humanset

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildBlankAnnotationSkeletonContainsNoPredictions(t *testing.T) {
	srcPath := filepath.Join("testdata", "example", "docs", "example-dev-01", "source.docx")
	skel, previews, err := BuildBlankAnnotationSkeleton(srcPath, "example-dev-01", "Alice", "annotator_a", "2026-12-13")
	if err != nil {
		t.Fatalf("BuildBlankAnnotationSkeleton failed: %v", err)
	}
	if len(skel.Nodes) == 0 || len(skel.Nodes) != len(previews) {
		t.Fatalf("nodes=%d previews=%d, want equal and > 0", len(skel.Nodes), len(previews))
	}

	sourceIDs, err := extractSourceNodeIDs(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range skel.Nodes {
		if !sourceIDs[n.NodeID] {
			t.Fatalf("skeleton node %s missing from source.docx", n.NodeID)
		}
		if n.Role != "" || n.Apply != nil || n.EvidenceNote != "" {
			t.Fatalf("node %d must be blank, got %#v", i, n)
		}
	}
	if skel.Rules == nil || skel.Output == nil || skel.Protected == nil ||
		skel.Page == nil || skel.Table == nil || skel.HeaderFooter == nil || skel.TOC == nil {
		t.Fatal("skeleton category slices must be initialized non-nil empty slices")
	}

	encoded, err := json.MarshalIndent(skel, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var decoded AnnotationFile
	if err := decodeStrictJSON(encoded, &decoded); err != nil {
		t.Fatalf("decodeStrictJSON(skeleton) failed: %v", err)
	}

	md := RenderNodeIndexMarkdown("example-dev-01", previews)
	for _, forbidden := range []string{"heading_1", "abstract_title", "cover_title", "abstract_body"} {
		if strings.Contains(md, forbidden) {
			t.Fatalf("node-index markdown leaked predicted role %q", forbidden)
		}
	}
}

func TestWriteDocAnnotationSkeletonRespectsOverwriteFlag(t *testing.T) {
	dir := copyExampleDataset(t)
	// 删除已有标注 JSON 模拟首次生成
	annDir := filepath.Join(dir, "annotations", "example-dev-01")
	if err := os.RemoveAll(annDir); err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	doc := m.Documents[0]

	worksheet, err := WriteDocAnnotationSkeleton(dir, doc, "2026-12-13", false)
	if err != nil {
		t.Fatalf("first WriteDocAnnotationSkeleton failed: %v", err)
	}
	if _, err := os.Stat(worksheet); err != nil {
		t.Fatalf("worksheet missing: %v", err)
	}
	for _, p := range []string{doc.Annotations.AnnotatorA, doc.Annotations.AnnotatorB, doc.Annotations.Adjudicated} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
			t.Fatalf("missing generated skeleton %s: %v", p, err)
		}
	}

	if _, err := WriteDocAnnotationSkeleton(dir, doc, "2026-12-13", false); err == nil {
		t.Fatal("expected overwrite protection error when overwrite=false")
	}
	if _, err := WriteDocAnnotationSkeleton(dir, doc, "2026-12-13", true); err != nil {
		t.Fatalf("WriteDocAnnotationSkeleton(overwrite=true) failed: %v", err)
	}
}

func TestFreezeManifestHashesPassesValidation(t *testing.T) {
	dir := copyExampleDataset(t)
	m, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range m.Documents {
		m.Documents[i].SourceSHA256 = ""
		m.Documents[i].TemplateSHA256 = ""
	}
	m.HeldOutFilesSHA256 = map[string]string{}
	writeJSONFile(t, filepath.Join(dir, "manifest.json"), m)

	if _, err := ValidateDataset(dir); err == nil {
		t.Fatal("expected ValidateDataset to fail before FreezeManifestHashes")
	}
	if _, err := FreezeManifestHashes(dir); err != nil {
		t.Fatalf("FreezeManifestHashes failed: %v", err)
	}
	if _, err := ValidateDataset(dir); err != nil {
		t.Fatalf("ValidateDataset failed after FreezeManifestHashes: %v", err)
	}
}

func TestInspectTemplateDOCXAndChecklist(t *testing.T) {
	tmplPath := filepath.Join("testdata", "example", "docs", "example-dev-01", "template.docx")
	item, err := InspectTemplateDOCX("example-school-a", "example-tmpl-a", tmplPath)
	if err != nil {
		t.Fatalf("InspectTemplateDOCX failed: %v", err)
	}
	if item.SHA256 == "" || item.ParagraphCount == 0 || item.PageSections == 0 {
		t.Fatalf("unexpected template inventory stats: %#v", item)
	}
	md := RenderTemplateChecklistMarkdown([]TemplateInventoryItem{item})
	for _, required := range []string{"example-school-a", "page", "table", "header_footer", "toc", "nodes", "rules", "output"} {
		if !strings.Contains(md, required) {
			t.Fatalf("checklist missing %q", required)
		}
	}
}
