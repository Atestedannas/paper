package roleclassify

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestFreezePreservesKnownRoleButReviewsTextboxFormatting(t *testing.T) {
	nodes := []paperast.Node{{NodeID: "p:anchor", NodeType: "paragraph", Text: "摘要", SemanticRole: "abstract_title", Evidence: []string{"review:mixed_textbox_paragraph"}}}
	got := Freeze(nodes)
	if len(got) != 1 || got[0].Role != "abstract_title" || got[0].Trusted || got[0].ReviewReason != "mixed_textbox_paragraph_preserve_original" {
		t.Fatalf("Freeze(textbox anchor) = %+v, want abstract title with explicit formatting review", got)
	}
}

func TestModelCannotOverrideProtectedTemplateNote(t *testing.T) {
	nodes := []paperast.Node{{NodeID: "p:note", NodeType: "paragraph", Text: "摘要正文小四号宋体", SemanticRole: "template_note", Evidence: []string{"review:template_content"}}}
	if needsSemanticArbitration(nodes[0]) {
		t.Error("protected template note requested semantic arbitration")
	}
	got := Merge(nodes, []Assignment{{NodeID: "p:note", Role: "heading_1", Confidence: .99}}, .85)
	if got[0].SemanticRole != "template_note" || Freeze(got)[0].Trusted {
		t.Errorf("Merge(protected note)=%+v, want retained template note and formatting protection", got)
	}
}
