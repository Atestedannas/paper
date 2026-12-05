package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMixedBodyExplicitChineseRequirementDoesNotAuthorizeSampledLatinOrIndent(t *testing.T) {
	profile := extractMixedBodyScopeTemplate(t)
	const originalProperties = `<w:ind w:firstLineChars="0" w:firstLine="0"/>`
	const localFont = `<w:rFonts w:ascii="Courier New" w:hAnsi="Courier New" w:cs="Arial" w:hint="eastAsia"/>`
	body := `<w:p w14:paraId="ABCD0123"><w:pPr><w:jc w:val="right"/><w:spacing w:line="240" w:lineRule="auto"/>` + originalProperties + `</w:pPr><w:r><w:rPr><w:rFonts w:ascii="Arial" w:hAnsi="Arial" w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>正文 SNS </w:t></w:r><w:r><w:rPr>` + localFont + `<w:b/><w:i/><w:sz w:val="20"/></w:rPr><w:t>local</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := mixedBodyScopeRoles()
	if count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(Chinese-only requirement, mixed Latin) = %d, %v, want 1, nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, preserved := range []string{`w:ascii="Arial"`, `w:hAnsi="Arial"`, `w:ascii="Courier New"`, `w:hAnsi="Courier New"`, `w:cs="Arial"`, `w:hint="eastAsia"`, `<w:b/>`, `<w:i/>`, originalProperties, `<w:jc w:val="right"/>`} {
		if !strings.Contains(got, preserved) {
			t.Errorf("ApplyRoleFormatPlan(Chinese-only requirement) = %s, want original %s retained", got, preserved)
		}
	}
	for _, repaired := range []string{`w:eastAsia="宋体"`, `w:sz w:val="24"`, `w:line="400"`, `w:lineRule="exact"`} {
		if !strings.Contains(got, repaired) {
			t.Errorf("ApplyRoleFormatPlan(Chinese-only requirement) = %s, want explicitly authorized %s", got, repaired)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(authorized subset) = %v, %v, want no mismatches of authorized properties", issues, err)
	}
	plan := VerifiedFormatPlan(BuildRoleFormatPlan(profile, roles), nil)
	if len(plan) != 1 || !plan[0].PreserveRunSemantics || plan[0].Reason == "resolved_properties_applied" {
		t.Errorf("VerifiedFormatPlan(Chinese-only requirement) = %+v, want unresolved sampled properties retained for review", plan)
	}
	for _, property := range []string{"FontASCII", "FontHAnsi", "Alignment", "FirstLineChars", "FirstLineTwips"} {
		if !containsScopeProperty(plan[0].ReviewProperties, property) {
			t.Errorf("BuildRoleFormatPlan(Chinese-only requirement).ReviewProperties = %v, want %s", plan[0].ReviewProperties, property)
		}
	}
	if profile.Styles["body"].PropertyEvidence["FontASCII"].Source != "document_defaults" {
		t.Error("ApplyRoleFormatPlan(Chinese-only requirement) mutated the original template evidence")
	}
}

func TestMixedBodySpacingRequiresBothExplicitLineAndMode(t *testing.T) {
	for _, tc := range []struct {
		name, lineSource, modeSource string
		omitMode                     bool
		wantLine, wantMode           string
	}{
		{"only line explicit", "explicit_requirement: 固定行距20磅", "direct_paragraph", false, "240", "auto"},
		{"only mode explicit", "direct_paragraph", "explicit_requirement: 固定行距", false, "240", "auto"},
		{"mode missing", "explicit_requirement: 行距20磅", "", true, "240", "auto"},
		{"both explicit", "explicit_requirement: 固定行距20磅", "explicit_requirement: 固定行距20磅", false, "400", "exact"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := extractMixedBodyScopeTemplate(t)
			rule := profile.Styles["body"]
			rule.PropertyEvidence["Line"] = templateprofile.PropertyEvidence{State: "resolved", Value: "400", Source: tc.lineSource}
			rule.PropertyEvidence["LineRule"] = templateprofile.PropertyEvidence{State: "resolved", Value: "exact", Source: tc.modeSource}
			if tc.omitMode {
				rule.LineRule = ""
				delete(rule.PropertyEvidence, "LineRule")
			}
			profile.Styles["body"] = rule
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABCD0123"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>正文 local</w:t></w:r></w:p>`)
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, mixedBodyScopeRoles()); err != nil {
				t.Fatal(err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, `w:line="`+tc.wantLine+`"`) || !strings.Contains(got, `w:lineRule="`+tc.wantMode+`"`) {
				t.Errorf("ApplyRoleFormatPlan(%s) = %s, want spacing %s/%s", tc.name, got, tc.wantLine, tc.wantMode)
			}
		})
	}
}

func TestMixedBodyIndentCannotBorrowSampledPrecedencePartner(t *testing.T) {
	for _, tc := range []struct {
		name, charsSource, twipsSource string
		wantChars, wantTwips           string
	}{
		{"only character count explicit", "explicit_requirement: 正文首行缩进两个字符", "direct_paragraph", "0", "0"},
		{"only point count explicit", "direct_paragraph", "explicit_requirement: 正文首行缩进24磅", "0", "0"},
		{"both explicit", "explicit_requirement: 正文首行缩进两个字符", "explicit_requirement: 正文首行缩进24磅", "200", "480"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := extractMixedBodyScopeTemplate(t)
			rule := profile.Styles["body"]
			rule.PropertyEvidence["FirstLineChars"] = templateprofile.PropertyEvidence{State: "resolved", Value: "200", Source: tc.charsSource}
			rule.PropertyEvidence["FirstLineTwips"] = templateprofile.PropertyEvidence{State: "resolved", Value: "480", Source: tc.twipsSource}
			profile.Styles["body"] = rule
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABCD0123"><w:pPr><w:ind w:firstLineChars="0" w:firstLine="0"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>正文 local</w:t></w:r></w:p>`)
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, mixedBodyScopeRoles()); err != nil {
				t.Fatal(err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, `w:firstLineChars="`+tc.wantChars+`"`) || !strings.Contains(got, `w:firstLine="`+tc.wantTwips+`"`) {
				t.Errorf("ApplyRoleFormatPlan(%s) = %s, want first-line %s characters/%s twips", tc.name, got, tc.wantChars, tc.wantTwips)
			}
		})
	}
}

func extractMixedBodyScopeTemplate(t *testing.T) *templateprofile.Profile {
	t.Helper()
	const styles = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:pPr><w:jc w:val="both"/></w:pPr></w:style></w:styles>`
	template := writeCQRWSTDocxWithEntries(t, `<w:p><w:r><w:t>排版说明</w:t></w:r></w:p><w:p><w:r><w:t>正文采用小四号宋体，行距固定值20磅。</w:t></w:r></w:p><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr><w:r><w:t>这是正文样例，仅用于展示中文 English 内容；没有任何普通正文西文字体或首行缩进的明确要求。</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": styles})
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	rule := profile.Styles["body"]
	if rule.FontASCII != "Times New Roman" || rule.FirstLineChars != "200" || rule.PropertyEvidence["FontASCII"].Source != "document_defaults" || !strings.HasPrefix(rule.PropertyEvidence["FontEastAsia"].Source, "explicit_requirement:") {
		t.Fatalf("Extract(Chinese-only requirement, sampled body) body = %+v, want explicit EastAsia and sampled/default Latin/indent", rule)
	}
	return profile
}

func mixedBodyScopeRoles() []roleclassify.Assignment {
	return []roleclassify.Assignment{{NodeID: "p:ABCD0123", Role: "body", Confidence: .55, ReviewReason: "mixed_body_formatting_preserve_original"}}
}

func containsScopeProperty(properties []string, want string) bool {
	for _, property := range properties {
		if property == want {
			return true
		}
	}
	return false
}
