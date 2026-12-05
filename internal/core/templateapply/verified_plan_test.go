package templateapply

import "testing"

func TestVerifiedPlanDoesNotClearReviewOrConfirmContent(t *testing.T) {
	input := []FormatPlanItem{
		{NodeID: "p:ok", Role: "abstract_en", RuleKey: "abstract_en", Apply: true},
		{NodeID: "p:review", Apply: true, ReviewProperties: []string{"FontCS"}, Reason: "unresolved_properties_preserved"},
		{NodeID: "p:protected", Reason: "protected_template_or_frontmatter_preserve_original"},
		{NodeID: "p:failed", Apply: true},
	}
	got := VerifiedFormatPlan(input, []RolePlanValidationIssue{{NodeID: "P:FAILED"}})
	if got[0].Role != "abstract_en_title" || got[0].Reason != "resolved_properties_applied" {
		t.Errorf("verified title=%+v, want dedicated title and verified reason", got[0])
	}
	if len(got[1].ReviewProperties) != 1 || got[1].Reason != input[1].Reason || got[2].Reason != input[2].Reason || got[3].Reason == "resolved_properties_applied" {
		t.Errorf("VerifiedFormatPlan=%+v, want unresolved/protected/failed preserved", got)
	}
	if input[0].Reason != "" || input[0].Role != "abstract_en" {
		t.Errorf("report projection mutated original plan: %+v", input)
	}
}
