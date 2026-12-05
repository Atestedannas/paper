package templatecontract

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestSampleNodeSeparatesSectionBodies(t *testing.T) {
	nodes := []paperast.Node{
		{NodeID: "cover", NodeType: "paragraph", Text: "cover", SemanticRole: "body_paragraph", SectionID: "cover"},
		{NodeID: "cn", NodeType: "paragraph", Text: "摘要", SemanticRole: "abstract_cn"},
		{NodeID: "abstract_body", NodeType: "paragraph", Text: "摘要内容", SemanticRole: "body_paragraph", SectionID: "abstract"},
		{NodeID: "en", NodeType: "paragraph", Text: "Abstract", SemanticRole: "abstract_en"},
		{NodeID: "abstract_en_body", NodeType: "paragraph", Text: "Abstract text", SemanticRole: "body_paragraph", SectionID: "abstract"},
		{NodeID: "note", NodeType: "paragraph", SourcePart: "word/footnotes.xml", Text: "note", SemanticRole: "body_paragraph", SectionID: "body"},
		{NodeID: "body", NodeType: "paragraph", Text: "实际正文", SemanticRole: "body_paragraph", SectionID: "body"},
		{NodeID: "acknowledgements_body", NodeType: "paragraph", Text: "感谢", SemanticRole: "acknowledgements"},
	}
	for _, role := range []string{"body", "abstract_body", "abstract_en_body", "acknowledgements_body"} {
		node, ok := sampleNode(role, nodes)
		if !ok || node.NodeID != role {
			t.Errorf("sampleNode(%q) = %q, %v; want matching section", role, node.NodeID, ok)
		}
	}
}

func TestLineSpacingEvidencePreservesUnits(t *testing.T) {
	for _, tc := range []struct {
		rule, line, property, unit string
		want                       float64
	}{
		{"auto", "360", "line_spacing_multiple", "multiple", 1.5},
		{"", "240", "line_spacing_multiple", "multiple", 1},
		{"exact", "360", "line_spacing_pt", "pt", 18},
		{"atLeast", "400", "line_spacing_pt", "pt", 20},
	} {
		style := templateprofile.StyleRule{Line: tc.line, LineRule: tc.rule}
		items := roleEvidence("body", style, paperast.Node{}, nil, nil)
		found := false
		for _, item := range items {
			if item.EvidenceID == "ev:ooxml:line" {
				found = true
				if item.Property != tc.property || item.Unit != tc.unit || item.Normalized != tc.want {
					t.Errorf("line evidence for %q = %#v, want %s=%v %s", tc.rule, item, tc.property, tc.want, tc.unit)
				}
			}
		}
		if !found {
			t.Errorf("missing line evidence for %q", tc.rule)
		}
	}
	if got := candidateConflict(templateprofile.StyleRule{Line: "360", LineRule: "auto"}, evidence.CandidateRule{Constraints: map[string]any{"line_spacing_pt": float64(18)}}); got == "" {
		t.Error("automatic 1.5-line spacing accepted as fixed 18pt")
	}
}
