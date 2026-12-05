package paperast

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCNumberRepairRequiresIndependentSourceEvidence(t *testing.T) {
	entry := Node{NodeID: "p:ABC123", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: "1.5 Conclusion", HyperlinkAnchors: []string{"target"}, Evidence: []string{"ooxml:toc_field_result"}}
	target := Node{NodeID: "p:ABC456", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", Confidence: .99, Text: "本章小结（Conclusion）", BookmarkNames: []string{"target"}, Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "2.3", NumID: 22, Level: 1}}
	for _, mode := range []string{"valid", "missing field", "unresolved counter", "wrong title", "duplicate target", "wrong role", "manual double numbering", "correct number"} {
		t.Run(mode, func(t *testing.T) {
			a, b := entry, target
			label := *target.Numbering
			b.Numbering = &label
			nodes := []Node{a, b}
			switch mode {
			case "missing field":
				nodes[0].Evidence = nil
			case "unresolved counter":
				label.State = "unresolved"
			case "wrong title":
				nodes[0].TOCLinkText = "1.5 Changed content"
			case "duplicate target":
				nodes = append(nodes, b)
			case "wrong role":
				nodes[1].SemanticRole = "body_paragraph"
			case "manual double numbering":
				nodes[1].Text = "2.3 Conclusion"
			case "correct number":
				nodes[0].TOCLinkText = "2.3 Conclusion"
			}
			got := PlanTOCNumberRepairs(nodes)
			want := 0
			if mode == "valid" {
				want = 1
			}
			if len(got) != want {
				t.Errorf("PlanTOCNumberRepairs(%s)=%+v, want %d", mode, got, want)
			}
		})
	}
	issues := ValidateLinkedTOC([]Node{entry, target})
	if len(issues) != 1 || issues[0].Kind != "toc_number_target_mismatch" {
		t.Errorf("ValidateLinkedTOC(native numbering)=%v, want one source-number mismatch", issues)
	}
}
