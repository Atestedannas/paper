package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFormulaRulesModifyParagraphOnly(t *testing.T) {
	const math = `<m:oMathPara><m:oMath><m:r><m:rPr><m:sty m:val="i"/></m:rPr><m:t>x=1</m:t></m:r></m:oMath></m:oMathPara>`
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"formula": {Alignment: "center", FirstLineChars: "0", FontEastAsia: "宋体", FontSizeHalfPt: "24", Bold: true, BoldSet: true},
	}}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr><w:jc w:val="left"/></w:pPr>`+math+`<w:r><w:rPr><w:i/></w:rPr><w:t>(2.1)</w:t></w:r></w:p>`)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "formula", Trusted: true, Confidence: 1}}
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(formula) = %d, %v, want 1/nil", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, math) || !strings.Contains(got, `<w:r><w:rPr><w:i/></w:rPr><w:t>(2.1)</w:t></w:r>`) || !strings.Contains(got, `w:val="center"`) {
		t.Errorf("ApplyRoleFormatPlan(formula) XML=%s, want paragraph center with unchanged math and number runs", got)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(formula) = %v, %v, want no character-format requirements", issues, err)
	}
	if changed, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 0 {
		t.Errorf("CheckRoleFormatPlan(formula) = %d, %v, want 0/nil", changed, err)
	}
}

func TestFormulaWithoutTemplateRuleRemainsReview(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{}}
	for _, role := range []string{"formula", "formula_number"} {
		plan := BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "p:ABC123", Role: role, Trusted: true}})
		if len(plan) != 1 || plan[0].Apply || plan[0].Reason != "template_rule_missing_preserve_original" {
			t.Errorf("BuildRoleFormatPlan(no %s rule) = %+v, want no automatic repair", role, plan)
		}
	}
}
