package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMixedBodyRepairsExplicitBaseFormatPreservingEmphasis(t *testing.T) {
	profile := mixedBodyTestProfile()
	const emphasis = `<w:i/><w:b/><w:color w:val="FF0000"/><w:u w:val="single"/><w:vertAlign w:val="superscript"/><w:strike/>`
	body := `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr>` + emphasis + `<w:rFonts w:ascii="Calibri" w:hint="eastAsia" w:cs="Arial"/><w:sz w:val="20"/></w:rPr><w:t>x</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>=1 中文</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := mixedBodyTestRoles()
	if count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(mixed body) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, marker := range []string{`<w:i/>`, `<w:b/>`, `<w:color w:val="FF0000"/>`, `<w:u w:val="single"/>`, `<w:vertAlign w:val="superscript"/>`, `<w:strike/>`, `w:ascii="Times New Roman"`, `w:eastAsia="宋体"`, `w:line="360"`, `w:hint="eastAsia"`, `w:cs="Arial"`} {
		if !strings.Contains(got, marker) {
			t.Errorf("ApplyRoleFormatPlan(mixed body) XML missing %s: %s", marker, got)
		}
	}
	if paragraphPlainText(got) != "x=1 中文" {
		t.Errorf("ApplyRoleFormatPlan(mixed body) text=%q, want x=1 中文", paragraphPlainText(got))
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(mixed body) = %v, %v, want no issues", issues, err)
	}
	if count, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 0 {
		t.Errorf("CheckRoleFormatPlan(mixed body) = %d, %v, want 0/nil", count, err)
	}
}

func TestMixedBodyComplexBoundariesPreserveOriginal(t *testing.T) {
	for _, boundary := range []string{`<w:bookmarkStart w:id="1" w:name="x"/>`, `<w:commentRangeStart w:id="1"/>`, `<w:fldChar w:fldCharType="begin"/>`, `<w:instrText>REF x</w:instrText>`, `<w:drawing/>`, `<w:ins w:id="1"/>`} {
		t.Run(boundary, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123">`+boundary+`<w:r><w:t>正文 x</w:t></w:r></w:p>`)
			before := readCQRWSTDocumentXML(t, path)
			if count, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || count != 0 {
				t.Errorf("ApplyRoleFormatPlan(boundary %s) = %d, %v, want preserved", boundary, count, err)
			}
			if got := readCQRWSTDocumentXML(t, path); got != before {
				t.Errorf("ApplyRoleFormatPlan(boundary %s) changed protected XML", boundary)
			}
			issues, err := ValidateRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles())
			verified := VerifiedFormatPlan(BuildRoleFormatPlan(mixedBodyTestProfile(), mixedBodyTestRoles()), issues)
			if len(verified[0].ReviewProperties) == 0 || verified[0].Reason == "resolved_properties_applied" {
				t.Error("unsafe mixed paragraph reported as resolved")
			}
			if err != nil || len(issues) == 0 {
				t.Errorf("ValidateRoleFormatPlan(boundary %s) = %v, %v, want review evidence", boundary, issues, err)
			}
		})
	}
}

func mixedBodyTestProfile() *templateprofile.Profile {
	return &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		FontEastAsia: "宋体", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman", FontSizeHalfPt: "24", Line: "360", LineRule: "auto", BoldSet: true, ItalicSet: true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement: 正文中文宋体"},
			"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement: 正文西文字体Times New Roman"},
			"FontHAnsi":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement: 正文西文字体Times New Roman"},
			"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement: 正文小四号"},
			"Line":           {Value: "360", State: "resolved", Source: "explicit_requirement: 正文1.5倍行距"},
			"LineRule":       {Value: "auto", State: "resolved", Source: "explicit_requirement: 正文1.5倍行距"},
		},
	}}}
}

func mixedBodyTestRoles() []roleclassify.Assignment {
	return []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "body", Confidence: .55, ReviewReason: "mixed_body_emphasis_preserve_original"}}
}

func TestMixedBodyRequiresExplicitCurrentTemplateEvidence(t *testing.T) {
	profile := mixedBodyTestProfile()
	profile.Styles["body"] = templateprofile.StyleRule{FontEastAsia: "宋体", FontSizeHalfPt: "24"}
	plan := BuildRoleFormatPlan(profile, mixedBodyTestRoles())
	if plan[0].Apply || plan[0].PreserveRunSemantics {
		t.Errorf("sample-only template authorized mixed repair: %+v", plan[0])
	}
	roles := mixedBodyTestRoles()
	roles[0].ReviewReason = "missing_or_ambiguous_target_preserve_original"
	if plan := BuildRoleFormatPlan(mixedBodyTestProfile(), roles); plan[0].Apply {
		t.Error("ambiguous identity authorized repair")
	}
}

func TestMixedBodyHandlesUnresolvedStyleAndHyperlinkTabSafely(t *testing.T) {
	profile := mixedBodyTestProfile()
	body := `<w:p w14:paraId="ABC124"><w:pPr><w:pStyle w:val="MissingStyle"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>重点</w:t><w:tab/></w:r><w:hyperlink r:id="rId9"><w:r><w:rPr><w:u w:val="single"/><w:rFonts w:ascii="Calibri"/></w:rPr><w:t>https://example.edu</w:t></w:r></w:hyperlink></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{
		NodeID:       "p:ABC124",
		Role:         "body",
		Confidence:   0.92,
		ReviewReason: "unresolved_body_style_preserve_original",
	}}
	if count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(unresolved style with hyperlink/tab) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, marker := range []string{`<w:b/>`, `<w:u w:val="single"/>`, `<w:tab/>`, `<w:hyperlink r:id="rId9">`, `w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:line="360"`} {
		if !strings.Contains(got, marker) {
			t.Errorf("missing expected marker %s in %s", marker, got)
		}
	}
	// 没有权威规则时，unresolved_body_style_preserve_original 必须继续保守跳过。
	sampleOnly := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontEastAsia: "宋体", FontSizeHalfPt: "24"}}}
	if plan := BuildRoleFormatPlan(sampleOnly, roles); plan[0].Apply || plan[0].PreserveRunSemantics {
		t.Errorf("sample-only template should not authorize unresolved body repair: %+v", plan[0])
	}
}

func TestMixedBodyRuleDoesNotDuplicateSupersededPartnerReview(t *testing.T) {
	rule := templateprofile.StyleRule{
		Label:          "body",
		FontEastAsia:   "宋体",
		FontSizeHalfPt: "24",
		FirstLineChars: "200",
		FirstLineTwips: "480",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {State: "resolved", Value: "宋体", Source: "explicit_requirement:正文小四宋体"},
			"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "explicit_requirement:正文小四宋体"},
			"FirstLineChars": {State: "resolved", Value: "200", Source: "direct_paragraph"},
			"FirstLineTwips": {State: "observed", Value: "480", Source: "superseded_by_FirstLineChars"},
		},
	}

	mixed := mixedBodyRule(rule)
	if mixed.FirstLineTwips != "" {
		t.Fatalf("expected superseded FirstLineTwips cleared, got %q", mixed.FirstLineTwips)
	}
	exec, blocked := templateprofile.ExecutableStyle(mixed)
	if exec.FirstLineChars != "" || exec.FirstLineTwips != "" {
		t.Fatalf("expected both FirstLineChars and FirstLineTwips cleared in executable style, got %q / %q", exec.FirstLineChars, exec.FirstLineTwips)
	}
	hasChars, hasTwips := false, false
	for _, b := range blocked {
		if b == "FirstLineChars" {
			hasChars = true
		}
		if b == "FirstLineTwips" {
			hasTwips = true
		}
	}
	if !hasChars || hasTwips {
		t.Fatalf("blocked = %v, want FirstLineChars blocked without duplicate FirstLineTwips", blocked)
	}
}
