package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// With the optional visual service disabled there is no rendered evidence at
// all. That absence must not downgrade a document whose deterministic OOXML
// properties are compliant, or every offline job becomes manual_review.
func TestRuleAuditDoesNotRequireOptionalVisualService(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontSizeHalfPt: "24"}}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:ABCD", Role: "body", Trusted: true}})
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{{
		NodeID: "P:ABCD", SourcePart: "word/document.xml", Text: "正文内容",
		SemanticRole: "body_paragraph", EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: "24"},
	}}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "", nil)
	if audit.VisualStatus != "unavailable" {
		t.Fatalf("VisualStatus = %q, want unavailable", audit.VisualStatus)
	}
	if audit.NeedsReview {
		t.Fatalf("missing optional visual service forced review: %#v", audit.Entries)
	}
}
