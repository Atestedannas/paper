package templateapply

import (
	"context"
	"strings"
	"testing"
)

func TestMixedBodyValidatorUsesOnlyApplicableFontSlots(t *testing.T) {
	for _, text := range []string{"纯中文与全角标点。", "中文 vue3、Nodejs、JavaScript。"} {
		t.Run(text, func(t *testing.T) {
			profile := mixedBodyTestProfile()
			rule := profile.Styles["body"]
			rule.FontHAnsi = "Times New Roman"
			profile.Styles["body"] = rule
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:r><w:rPr><w:i/><w:color w:val="FF0000"/><w:rFonts w:eastAsia="黑体" w:ascii="Calibri" w:hAnsi="Courier New"/></w:rPr><w:t>`+text+`</w:t></w:r></w:p>`)
			if _, err := ApplyRoleFormatPlan(t.Context(), path, profile, mixedBodyTestRoles()); err != nil {
				t.Fatal(err)
			}
			issues, err := ValidateRoleFormatPlan(t.Context(), path, profile, mixedBodyTestRoles())
			if err != nil || len(issues) != 0 {
				t.Errorf("ValidateRoleFormatPlan(repaired mixed body %q)=%v,%v, want only applicable fonts validated without filling unused slots", text, issues, err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, `w:hAnsi="Courier New"`) || !strings.Contains(got, `<w:i/>`) || !strings.Contains(got, `FF0000`) {
				t.Errorf("ApplyRoleFormatPlan(%q)=%s, want unused HAnsi and emphasis retained", text, got)
			}
		})
	}
}

func TestMixedBodyValidatorStillRejectsWrongApplicableHAnsi(t *testing.T) {
	profile := mixedBodyTestProfile()
	rule := profile.Styles["body"]
	rule.FontHAnsi = "Times New Roman"
	profile.Styles["body"] = rule
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:hAnsi="Courier New" w:ascii="Times New Roman" w:hint="default"/><w:sz w:val="24"/></w:rPr><w:t>中文 café —</w:t></w:r></w:p>`)
	issues, err := ValidateRoleFormatPlan(t.Context(), path, profile, mixedBodyTestRoles())
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range issues {
		if issue.Property == "font.hAnsi" {
			return
		}
	}
	t.Errorf("ValidateRoleFormatPlan(café/em dash in Courier New)=%v, want actual HAnsi mismatch retained", issues)
}

func TestMixedBodyValidatorCannotHideChineseFontBehindTNRException(t *testing.T) {
	profile := mixedBodyTestProfile()
	rule := profile.Styles["body"]
	rule.FontASCII, rule.FontHAnsi = "", ""
	profile.Styles["body"] = rule
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:r><w:rPr><w:rFonts w:eastAsia="Times New Roman" w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="24"/></w:rPr><w:t>中文内容必须使用宋体。</w:t></w:r></w:p>`)
	issues, err := ValidateRoleFormatPlan(t.Context(), path, profile, mixedBodyTestRoles())
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range issues {
		if issue.Property == "font.eastAsia" {
			return
		}
	}
	t.Errorf("ValidateRoleFormatPlan(Chinese routed through TNR exception)=%v, want visible Chinese-font requirement retained", issues)
}

func TestMixedBodySectionCannotBypassProtectedBoundaries(t *testing.T) {
	for _, properties := range []string{
		`<w:spacing><w:sectPr/></w:spacing>`,
		`<w:rPr><w:sectPr/></w:rPr>`,
		`<w:sectPr><w:sectPrChange w:id="1"/></w:sectPr>`,
		`<w:sectPr><w:fldChar w:fldCharType="begin"/></w:sectPr>`,
		`<w:sectPr><w:r><w:t>hidden run</w:t></w:r></w:sectPr>`,
		`<w:sectPr><x:pgMar xmlns:x="urn:foreign"/></w:sectPr>`,
		`<w:sectPr/><w:sectPr/>`,
	} {
		t.Run(properties, func(t *testing.T) {
			raw := `<w:p w14:paraId="ABC123"><w:pPr>` + properties + `</w:pPr><w:r><w:t>正文与 English 需要保留。</w:t></w:r></w:p>`
			path := writeCQRWSTDocx(t, raw)
			before := readCQRWSTDocumentXML(t, path)
			if changed, err := ApplyRoleFormatPlan(t.Context(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changed != 0 {
				t.Errorf("ApplyRoleFormatPlan(unsupported section %s)=%d,%v, want unchanged", properties, changed, err)
			}
			if got := readCQRWSTDocumentXML(t, path); got != before {
				t.Errorf("ApplyRoleFormatPlan(unsupported section %s) changed XML", properties)
			}
			issues, err := ValidateRoleFormatPlan(t.Context(), path, mixedBodyTestProfile(), mixedBodyTestRoles())
			if err != nil || len(issues) == 0 {
				t.Errorf("ValidateRoleFormatPlan(unsupported section %s)=%v,%v, want explicit review", properties, issues, err)
			}
		})
	}
}

func TestMixedBodyParagraphWithSectionKeepsSectionAndRepairsText(t *testing.T) {
	const section = `<w:sectPr><w:headerReference w:type="default" r:id="rId55"/><w:footerReference w:type="first" r:id="rId58"/><w:type w:val="nextPage"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1418" w:right="1418" w:bottom="1418" w:left="1418"/><w:pgNumType w:fmt="decimal"/></w:sectPr>`
	const emphasis = `<w:i/><w:u w:val="single"/>`
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240"/>`+section+`</w:pPr><w:r><w:rPr>`+emphasis+`<w:rFonts w:ascii="Calibri" w:eastAsia="黑体"/></w:rPr><w:t>本章开发环境使用 Vscode、NodeJs 16、Vue 3.X。</w:t></w:r></w:p>`)
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(plain mixed runs with actual section)=%d,%v, want one repaired paragraph", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, section) || !strings.Contains(got, `<w:i/>`) || !strings.Contains(got, `<w:u w:val="single"/>`) || !strings.Contains(got, `w:ascii="Times New Roman"`) || !strings.Contains(got, `w:eastAsia="宋体"`) {
		t.Errorf("ApplyRoleFormatPlan(section host)=%s, want byte-identical section/emphasis and repaired fonts", got)
	}
	if issues, err := ValidateRoleFormatPlan(t.Context(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(repaired section host)=%v,%v, want no issues", issues, err)
	}
	if changes, err := CheckRoleFormatPlan(t.Context(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changes != 0 {
		t.Errorf("CheckRoleFormatPlan(repaired section host)=%d,%v, want stable no-op", changes, err)
	}
}
