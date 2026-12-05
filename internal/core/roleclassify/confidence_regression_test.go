package roleclassify

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestUncertainCandidateCannotBecomeTrustedOrOpenASection(t *testing.T) {
	nodes := []paperast.Node{
		{NodeID: "p:1", NodeType: "paragraph", SemanticRole: "body_paragraph", SectionID: "body", Confidence: .55},
		{NodeID: "p:2", NodeType: "paragraph", SemanticRole: "body_paragraph", SectionID: "body", Confidence: .55},
	}
	merged := Merge(nodes, []Assignment{{NodeID: "p:1", Role: "references_title", Confidence: .99, Evidence: []string{"deepseek_uncertainty:could be prose"}}}, .85)
	if merged[0].SemanticRole != "body_paragraph" || len(nodes[0].Evidence) != 0 {
		t.Fatalf("Merge(uncertain heading) = %#v, want original role and unmodified input", merged)
	}
	got := Freeze(merged)
	if len(got) != 2 || got[0].Trusted || got[0].ReviewReason == "" || !got[1].Trusted {
		t.Fatalf("Freeze(uncertain candidate) = %#v, want only disputed node reviewed", got)
	}
}

func TestAbstractBodyCandidateRetainsContentRole(t *testing.T) {
	for _, role := range []string{"abstract_body", "abstract_en_body"} {
		nodes := []paperast.Node{{NodeID: "p:1", NodeType: "paragraph", SemanticRole: "body_paragraph", SectionID: "abstract", Confidence: .55}}
		got := Freeze(EnforceDocumentTree(Merge(nodes, []Assignment{{NodeID: "p:1", Role: role, Confidence: .95}}, .85)))
		if len(got) != 1 || got[0].Role != role {
			t.Errorf("Merge/Freeze(%s) = %#v, want content role unchanged", role, got)
		}
	}
}

func TestUnknownRoleRemainsVisibleForReview(t *testing.T) {
	got := Freeze([]paperast.Node{{NodeID: "p:1", NodeType: "paragraph", SemanticRole: "unknown"}})
	if len(got) != 1 || got[0].ReviewReason == "" || got[0].Trusted {
		t.Fatalf("Freeze(unknown) = %#v, want explicit untrusted review assignment", got)
	}
}
