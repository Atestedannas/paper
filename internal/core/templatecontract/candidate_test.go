package templatecontract

import (
	"github.com/paper-format-checker/backend/internal/core/evidence"
	"testing"
)

func TestApplyCandidateRuleUsesOnlyValidatedEvidence(t *testing.T) {
	rules := Build(nil)
	request := evidence.Request{Task: "compile_format_rule", Subject: evidence.Subject{CandidateRole: "heading_1"}, Evidence: []evidence.Item{{EvidenceID: "ev:1"}}}
	candidate := evidence.CandidateRule{RuleID: "CQIE.H1", Role: "heading_1", Confidence: .98, SourceEvidenceIDs: []string{"ev:1"}, Constraints: map[string]any{"font": map[string]any{"east_asia": "黑体"}, "size_pt": 16.0, "alignment": "center"}}
	got, err := ApplyCandidateRule(rules, request, candidate)
	if err != nil || got.Styles["heading_1"].FontSizeHalfPt != "32" || got.Styles["heading_1"].FontEastAsia != "黑体" {
		t.Fatalf("ApplyCandidateRule() = %#v, %v", got.Styles["heading_1"], err)
	}
	candidate.SourceEvidenceIDs = []string{"fake"}
	if _, err := ApplyCandidateRule(rules, request, candidate); err == nil {
		t.Fatal("uncited candidate was applied")
	}
}
