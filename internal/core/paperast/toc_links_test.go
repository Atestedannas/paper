package paperast

import "testing"

func TestManualTOCRequiresUniqueStructuralTarget(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		nodes := []Node{
			{NodeID: "toc", SectionID: "toc", SemanticRole: "toc_entry", Text: "Methods......7"},
			{NodeID: "linked", SectionID: "toc", Text: "Methods7", HyperlinkAnchors: []string{"target"}, TOCLinkText: "Methods"},
			{NodeID: "body", SectionID: "body", SemanticRole: "heading", LogicalLevel: 2, Confidence: .99, Text: "Methods", BookmarkNames: []string{"target"}},
		}
		if duplicate {
			nodes = append(nodes, nodes[2])
		}
		snapshot := Snapshot{Nodes: nodes}
		resolveLinkedTOCLevels(&snapshot, nil)
		want := 2
		if duplicate {
			want = 0
		}
		for _, i := range []int{0, 1} {
			if got := snapshot.Nodes[i].LogicalLevel; got != want {
				t.Errorf("duplicate=%v node=%d level=%d want %d", duplicate, i, got, want)
			}
		}
	}
}
