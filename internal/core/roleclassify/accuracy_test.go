package roleclassify

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestBackMatterOrderPreservesSectionFormatting(t *testing.T) {
	for _, order := range [][]string{
		{"acknowledgements", "references", "appendix"},
		{"appendix", "acknowledgements", "references"},
		{"references", "appendix", "acknowledgements"},
	} {
		var nodes []paperast.Node
		for _, role := range order {
			nodes = append(nodes,
				paperast.Node{NodeID: role + "_title", NodeType: "paragraph", SemanticRole: role + "_title", Confidence: .95},
				paperast.Node{NodeID: role, NodeType: "paragraph", SemanticRole: "body_paragraph", Confidence: .6})
		}
		assignments := Freeze(EnforceDocumentTree(nodes))
		if len(assignments) != len(nodes) {
			t.Fatalf("order %v produced %d assignments, want %d", order, len(assignments), len(nodes))
		}
		for _, a := range assignments {
			if a.Role != a.NodeID {
				t.Errorf("order %v: %s got role %s", order, a.NodeID, a.Role)
			}
		}
	}
}

func TestFreezeExcludesFootnotesEvenWithBodySection(t *testing.T) {
	got := Freeze([]paperast.Node{{NodeID: "note", NodeType: "paragraph", SourcePart: "word/footnotes.xml", SemanticRole: "body_paragraph", SectionID: "body"}})
	if len(got) != 0 {
		t.Fatalf("Freeze(footnote) = %#v, want no body formatting", got)
	}
}
