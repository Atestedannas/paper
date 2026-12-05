package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMissingTOCLevelUsesOnlyExplicitUniformFontRequirements(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": {
		FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Alignment: "center", LeftChars: "400", Bold: true, BoldSet: true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {State: "resolved", Value: "宋体", Source: "explicit_requirement: 目次页字体用小四号宋体"},
			"FontASCII":      {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为Times New Roman"},
			"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "explicit_requirement: 目次页字体用小四号宋体"},
		},
	}}}
	assignment := roleclassify.Assignment{NodeID: "p:toc", Role: "toc_entry", LogicalLevel: 2, Text: "1.1 课题背景1", Trusted: true, Confidence: 1}
	plan := BuildRoleFormatPlan(profile, []roleclassify.Assignment{assignment})
	if len(plan) != 1 || !plan[0].Apply || plan[0].RuleKey != "toc_entry_2" {
		t.Fatalf("BuildRoleFormatPlan(explicit uniform TOC fonts) = %+v, want level2 font repair", plan)
	}
	rule, ok := RoleStyleRequirementForKey(profile, "toc_entry_2")
	if !ok || rule.FontEastAsia != "宋体" || rule.FontASCII != "Times New Roman" || rule.FontSizeHalfPt != "24" || rule.Alignment != "" || rule.LeftChars != "" || rule.BoldSet {
		t.Errorf("RoleStyleRequirementForKey(level2) = %+v found:%t, want only explicit uniform fonts without first-level geometry/emphasis", rule, ok)
	}
	body := `<w:p w14:paraId="toc"><w:pPr><w:ind w:leftChars="200"/></w:pPr><w:hyperlink w:anchor="section"><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Arial"/><w:sz w:val="32"/></w:rPr><w:t>1.1 课题背景</w:t></w:r></w:hyperlink><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGEREF section</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, []roleclassify.Assignment{assignment}); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, token := range []string{`w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `<w:sz w:val="24"/>`, `<w:ind w:leftChars="200"/>`, `<w:hyperlink w:anchor="section">`, `<w:instrText>PAGEREF section</w:instrText>`} {
		if !strings.Contains(got, token) {
			t.Errorf("ApplyRoleFormatPlan(level2 fonts) missing %s", token)
		}
	}
	if strings.Contains(got, `w:jc w:val="center"`) || strings.Contains(got, `w:leftChars="400"`) {
		t.Error("ApplyRoleFormatPlan(level2 fonts) copied first-level geometry, want original indent/alignment")
	}
}

func TestMissingTOCLevelDoesNotExtrapolateSampleOrDefaults(t *testing.T) {
	for _, source := range []string{"", "template_samples", "document_defaults"} {
		profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": {FontSizeHalfPt: "24", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontSizeHalfPt": {State: "resolved", Value: "24", Source: source}}}}}
		if rule, ok := RoleStyleRequirementForKey(profile, "toc_entry_2"); ok {
			t.Errorf("RoleStyleRequirementForKey(sample/default %q) = %+v, want no level extrapolation", source, rule)
		}
	}
}
