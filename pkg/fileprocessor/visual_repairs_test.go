package fileprocessor

import (
	"path/filepath"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestApplyVisualRepairsTargetsParagraphByNodeID(t *testing.T) {
	doc := document.New()
	doc.AddParagraph().AddRun().AddText("first")
	doc.AddParagraph().AddRun().AddText("second")
	corrections := []map[string]interface{}{{
		"visual_repairs": []map[string]interface{}{{
			"node_id": "para-1",
			"action":  "set_paragraph_alignment",
			"value":   "center",
		}},
	}}
	if got := applyVisualRepairs(doc, corrections); got != 1 {
		t.Fatalf("applied = %d, want 1", got)
	}
	if got := doc.Paragraphs()[1].Properties().X().Jc.ValAttr; got != wml.ST_JcCenter {
		t.Fatalf("alignment = %v, want center", got)
	}
}

func TestApplyVisualRepairsTargetsStableASTNodeID(t *testing.T) {
	doc := document.New()
	doc.AddParagraph().AddRun().AddText("first")
	doc.AddParagraph().AddRun().AddText("second")
	corrections := []map[string]interface{}{{"visual_repairs": []map[string]interface{}{{
		"node_id": "p:bf1cc09a037f:001", "action": "set_paragraph_alignment", "value": "center",
	}}}}
	if got := applyVisualRepairsWithIndexes(doc, corrections, map[string]int{"p:bf1cc09a037f:001": 1}); got != 1 {
		t.Fatalf("applied = %d, want 1", got)
	}
	if got := doc.Paragraphs()[1].Properties().X().Jc.ValAttr; got != wml.ST_JcCenter {
		t.Fatalf("alignment = %v, want center", got)
	}
}

func TestApplyVisualRepairsToFileTargetsExtractedStableNodeID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "paper.docx")
	doc := document.New()
	doc.AddParagraph().AddRun().AddText("first")
	doc.AddParagraph().AddRun().AddText("second")
	if err := doc.SaveToFile(path); err != nil {
		t.Fatal(err)
	}
	doc.Close()

	ast, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	var nodeID string
	for _, node := range ast.Nodes {
		if node.Text == "second" {
			nodeID = node.NodeID
			break
		}
	}
	if nodeID == "" {
		t.Fatal("stable AST node ID for second paragraph not found")
	}
	if applied, err := ApplyVisualRepairsToFile(path, []map[string]interface{}{{
		"node_id": nodeID, "action": "set_paragraph_alignment", "value": "center",
	}}); err != nil || applied != 1 {
		t.Fatalf("applied=%d err=%v", applied, err)
	}
	updated, err := document.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer updated.Close()
	if got := updated.Paragraphs()[1].Properties().X().Jc.ValAttr; got != wml.ST_JcCenter {
		t.Fatalf("alignment = %v, want center", got)
	}
}
