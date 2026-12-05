package templateapply

import (
	"context"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCompiledRulesSurviveDOCXWriteAndIndependentRead(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr><w:pageBreakBefore w:val="false"/><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="36"/></w:rPr><w:t>正文内容。</w:t></w:r></w:p>`)
	base := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontEastAsia: "宋体"}}}
	request := evidence.Request{Task: "compile_format_rule", Subject: evidence.Subject{CandidateRole: "body"}, Evidence: []evidence.Item{{EvidenceID: "template:p:7"}}}
	candidate := evidence.CandidateRule{RuleID: "body-rule", Role: "body", Confidence: .99, SourceEvidenceIDs: []string{"template:p:7"}, Constraints: map[string]any{"size_pt": 12.0, "bold": false, "first_line_chars": 0.0, "page_break_before": true}}
	rules, err := templatecontract.ApplyCandidateRule(templatecontract.Build(base), request, candidate)
	if err != nil {
		t.Fatal(err)
	}
	profile := templatecontract.ExecutionProfile(base, rules)
	assignments := []roleclassify.Assignment{{NodeID: "P:ABC123", Role: "body", Trusted: true, Index: 0}}
	issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
	if err != nil {
		t.Fatal(err)
	}
	foundPagination := false
	for _, issue := range issues {
		foundPagination = foundPagination || issue.Property == "pageBreakBefore"
	}
	if !foundPagination {
		t.Fatalf("explicit false pagination issues = %#v, want pageBreakBefore failure", issues)
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatal(err)
	}
	styles, err := templateprofile.ResolveDocumentEffectiveStyles(path)
	if err != nil {
		t.Fatal(err)
	}
	actual := styles[0]
	if actual.FontSizeHalfPt != "24" || !actual.BoldSet || actual.Bold || actual.FirstLineChars != "0" {
		t.Fatalf("independent DOCX read = %#v, want 24 halfpoints, bold=false, indent=0", actual)
	}
	issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
	if err != nil || len(issues) != 0 {
		t.Fatalf("final validation = %#v, %v, want no issues", issues, err)
	}
}
