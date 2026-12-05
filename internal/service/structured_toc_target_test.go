package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/compliance"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestStructuredComplianceUsesLinkedChapterTarget(t *testing.T) {
	actual := templateprofile.StyleRule{FontASCII: "Arial", FontSizeHalfPt: "24"}
	ast := paperast.Snapshot{Nodes: []paperast.Node{{
		NodeID: "p:4DC182BD", Text: "Summary and Prospect53", SemanticRole: "toc_entry", LogicalLevel: 1,
		TOCTarget:      &paperast.TOCTargetRelation{Anchor: "_Toc168528809", NodeID: "p:467BFCC1", SemanticRole: "heading", LogicalLevel: 1, SectionID: "body", State: "resolved", ScopeID: "toc:field:1", Evidence: []string{"review:toc_title_translation_unverified"}},
		EffectiveStyle: &actual,
	}}}
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{
		"toc_entry":         {FontASCII: "Times New Roman", FontSizeHalfPt: "20"},
		"toc_entry_chapter": {FontASCII: "Arial", FontSizeHalfPt: "24"},
	}}
	got := EvaluateStructuredCompliance("linked-chapter", ast, rules, nil)
	if len(got) != 1 || got[0].Decision != compliance.Pass {
		t.Errorf("EvaluateStructuredCompliance(Summary and Prospect -> body heading_1) = %+v, want one chapter-rule pass", got)
	}
}
