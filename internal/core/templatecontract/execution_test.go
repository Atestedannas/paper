package templatecontract

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCompiledCandidateEntersExecutionProfileAndPlan(t *testing.T) {
	base := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontEastAsia: "黑体"}}, HeaderEven: templateprofile.HeaderFooterRule{Text: "学校"}}
	rules := Build(base)
	request := evidence.Request{Task: "compile_format_rule", Subject: evidence.Subject{CandidateRole: "heading_1"}, Evidence: []evidence.Item{{EvidenceID: "template:p:7"}}}
	candidate := evidence.CandidateRule{RuleID: "heading-rule", Role: "heading_1", Confidence: .99, SourceEvidenceIDs: []string{"template:p:7"}, Constraints: map[string]any{"size_pt": 16.0, "bold": false, "first_line_chars": 0.0, "page_break_before": true}}
	rules, err := ApplyCandidateRule(rules, request, candidate)
	if err != nil {
		t.Fatal(err)
	}
	profile := ExecutionProfile(base, rules)
	style := profile.Styles["heading_1"]
	if style.FontSizeHalfPt != "32" || !style.BoldSet || style.Bold || style.FirstLineChars != "0" {
		t.Fatalf("compiled execution style = %#v, want 32 halfpoints, explicit false bold, zero indent", style)
	}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:1234", Role: "heading_1", Trusted: true}})
	if len(plan) != 1 || plan[0].Flow == nil || !plan[0].Flow.PageBreakBefore {
		t.Fatalf("compiled plan = %#v, want heading pagination", plan)
	}
	if base.Styles["heading_1"].FontSizeHalfPt != "" || profile.HeaderEven.Text != "学校" {
		t.Fatal("compilation mutated original profile or discarded package metadata")
	}
	profile.Styles["heading_1"] = templateprofile.StyleRule{}
	if rules.Styles["heading_1"].FontSizeHalfPt != "32" {
		t.Fatal("execution and rule maps share mutable storage")
	}
}

func TestCandidateConflictCoversBoldAndIndent(t *testing.T) {
	style := templateprofile.StyleRule{Bold: true, BoldSet: true, FirstLineChars: "200"}
	for _, constraints := range []map[string]any{{"bold": false}, {"first_line_chars": 0.0}} {
		if got := candidateConflict(style, evidence.CandidateRule{Constraints: constraints}); got == "" {
			t.Fatalf("candidateConflict(%v) empty, want conflict", constraints)
		}
	}
}
