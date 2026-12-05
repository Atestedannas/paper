package templateapply

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFormulaPartialSpacingRulePreservesMathRunsAndOtherParagraphProperties(t *testing.T) {
	const math = `<m:oMathPara><m:oMath><m:r><m:rPr><m:sty m:val="i"/></m:rPr><m:t>x=1</m:t></m:r></m:oMath></m:oMathPara>`
	const number = `<w:r><w:rPr><w:i/><w:sz w:val="28"/></w:rPr><w:t>(2.1)</w:t></w:r>`
	const inline = `<w:p w14:paraId="ABC124"><w:pPr><w:spacing w:before="0" w:after="0"/></w:pPr><w:r><w:t>普通正文包含行内数学变量。</w:t></w:r><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath></w:p>`
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"formula": {
		BeforeTwips: "120", AfterTwips: "120",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"BeforeTwips": {State: "resolved", Value: "120", Source: "explicit_requirement"},
			"AfterTwips":  {State: "resolved", Value: "120", Source: "explicit_requirement"},
			"Line":        {State: "unresolved", Source: "adaptive line"},
			"LineRule":    {State: "unresolved", Source: "adaptive line"},
			"Alignment":   {State: "unresolved", Source: "alignment alternatives"},
		},
	}}}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr><w:jc w:val="left"/><w:ind w:firstLineChars="200"/><w:spacing w:before="0" w:after="0" w:line="600" w:lineRule="atLeast"/><w:rPr><w:b/></w:rPr></w:pPr>`+math+number+`</w:p>`+inline)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "formula", Trusted: true}, {NodeID: "p:ABC124", Role: "body", Trusted: true}}
	plan := BuildRoleFormatPlan(profile, roles)
	if len(plan) != 2 || !plan[0].Apply || plan[0].Reason != "unresolved_properties_preserved" || !slices.Contains(plan[0].ReviewProperties, "Alignment") || plan[1].Apply {
		t.Fatalf("BuildRoleFormatPlan(partial formula spacing) = %+v, want executable formula spacing with alignment review and body untouched", plan)
	}
	changed, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(partial formula spacing) = %d, %v, want 1/nil", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, unchanged := range []string{math, number, inline, `<w:jc w:val="left"/>`, `<w:ind w:firstLineChars="200"/>`, `<w:rPr><w:b/></w:rPr>`, `w:line="600"`, `w:lineRule="atLeast"`} {
		if !strings.Contains(got, unchanged) {
			t.Errorf("ApplyRoleFormatPlan(partial formula spacing) XML = %s, want unchanged %q", got, unchanged)
		}
	}
	for _, spacing := range []string{`w:before="120"`, `w:after="120"`} {
		if !strings.Contains(got, spacing) {
			t.Errorf("ApplyRoleFormatPlan(partial formula spacing) XML = %s, want %s", got, spacing)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(partial formula spacing) = %v, %v, want no resolved-property violations", issues, err)
	}
}
