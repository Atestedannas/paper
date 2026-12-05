package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const positionOnlyTableCaption = `<w:p w14:paraId="ABC123"><w:pPr><w:keepNext w:val="0"/><w:spacing w:before="60" w:line="360" w:lineRule="auto"/><w:jc w:val="right"/></w:pPr><w:bookmarkStart w:id="4" w:name="original_table"/><w:r><w:rPr><w:rFonts w:eastAsia="楷体" w:ascii="Arial"/><w:sz w:val="28"/><w:i/></w:rPr><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> SEQ Table </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>Table 2-2 Working states</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:bookmarkEnd w:id="4"/></w:p>`
const positionOnlyTable = `<w:tbl><w:tblPr/><w:tblGrid><w:gridCol w:w="7000"/></w:tblGrid><w:tr><w:tc><w:tcPr/><w:p><w:r><w:rPr><w:rFonts w:ascii="Courier New"/><w:sz w:val="18"/></w:rPr><w:t>unchanged data &lt; 10</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`

func positionOnlyCaptionDocument(body string) string {
	return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `</w:body></w:document>`
}

func TestPositionOnlyCaptionBindingDoesNotRequireExecutableFontRule(t *testing.T) {
	for _, tc := range []struct {
		name   string
		styles map[string]templateprofile.StyleRule
	}{
		{name: "missing font rule"},
		{name: "placement-only style", styles: map[string]templateprofile.StyleRule{"table_caption": {Label: "table_caption", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"CaptionPosition": {State: "resolved", Value: "above", Source: "explicit_layout_requirement: 表题置于表的上方"}}}}},
		{name: "unresolved font rule", styles: map[string]templateprofile.StyleRule{"table_caption": {Label: "table_caption", FontEastAsia: "宋体", ReviewRequired: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: "above"}, Styles: tc.styles}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "table_caption", Text: "Table 2-2 Working states", Trusted: true, Index: 0}}
			if plan := BuildRoleFormatPlan(profile, assignments); len(plan) != 1 || plan[0].Apply {
				t.Fatalf("BuildRoleFormatPlan(%s) = %+v, want format rule still unexecuted", tc.name, plan)
			}
			original := positionOnlyCaptionDocument(positionOnlyTableCaption + positionOnlyTable)
			got, changed := applyRoleFormatPlanToDocumentXML(original, profile, assignments)
			want := strings.Replace(original, `<w:keepNext w:val="0"/>`, `<w:keepNext/>`, 1)
			if got != want || changed != 1 {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s) changed=%d XML=%s, want one keepNext-only edit %s", tc.name, changed, got, want)
			}
			observations, err := InspectCaptionBindings(got, profile, assignments)
			if err != nil || len(observations) != 1 || observations[0].Verification != "pass" {
				t.Errorf("InspectCaptionBindings(%s saved) = %+v/%v, want observed direct binding pass", tc.name, observations, err)
			}
			if again, n := applyRoleFormatPlanToDocumentXML(got, profile, assignments); n != 0 || again != got {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s second pass) = %d, want unchanged", tc.name, n)
			}
		})
	}
}

func TestPositionOnlyCaptionBindingHonorsTrustAndObjectBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, role, reason, position, between, target string
		trusted                                       bool
	}{
		{name: "untrusted", role: "table_caption", position: "above", target: positionOnlyTable},
		{name: "translation", role: "table_caption", reason: "translation_contract_missing_preserve_original", trusted: true, position: "above", target: positionOnlyTable},
		{name: "unknown role", role: "unknown", trusted: true, position: "above", target: positionOnlyTable},
		{name: "unknown container boundary", role: "table_caption", trusted: true, position: "above", between: `<w:customXml><w:p/></w:customXml>`, target: positionOnlyTable},
		{name: "blank boundary", role: "table_caption", trusted: true, position: "above", between: `<w:p/>`, target: positionOnlyTable},
		{name: "wrong object", role: "table_caption", trusted: true, position: "above", target: `<w:p><w:r><w:drawing/></w:r></w:p>`},
		{name: "floating table", role: "table_caption", trusted: true, position: "above", target: strings.Replace(positionOnlyTable, `<w:tblPr/>`, `<w:tblPr><w:tblpPr w:vertAnchor="page"/></w:tblPr>`, 1)},
		{name: "unconfigured position", role: "table_caption", trusted: true, target: positionOnlyTable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: tc.position}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: tc.role, Text: "Table 2-2 Working states", Trusted: tc.trusted, ReviewReason: tc.reason, Index: 0}}
			original := positionOnlyCaptionDocument(positionOnlyTableCaption + tc.between + tc.target)
			if got, changed := applyRoleFormatPlanToDocumentXML(original, profile, assignments); got != original || changed != 0 {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s) changed=%d XML=%s, want original bytes", tc.name, changed, got)
			}
		})
	}
}

func TestPositionOnlyCaptionBindingSavedValidationDoesNotSkipMissingKeepNext(t *testing.T) {
	ctx := context.Background()
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: "above"}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "table_caption", Text: "Table 2-2 Working states", Trusted: true, Index: 0}}
	original := positionOnlyCaptionDocument(positionOnlyTableCaption + positionOnlyTable)
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": original, "customXml/keep.xml": `<data>unchanged</data>`})
	before, err := ValidateRoleFormatPlan(ctx, path, profile, assignments)
	if err != nil || len(before) != 1 || before[0].Property != "keepNext" {
		t.Errorf("ValidateRoleFormatPlan(position only before) = %+v/%v, want missing keepNext", before, err)
	}
	if count, err := ApplyRoleFormatPlan(ctx, path, profile, assignments); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(position only) = %d/%v, want 1/nil", count, err)
	}
	if got := readCQRWSTDocumentXML(t, path); got != strings.Replace(original, `<w:keepNext w:val="0"/>`, `<w:keepNext/>`, 1) {
		t.Errorf("ApplyRoleFormatPlan(position only saved) XML = %s, want keepNext-only change", got)
	}
	if issues, err := ValidateRoleFormatPlan(ctx, path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(position only saved) = %+v/%v, want none/nil", issues, err)
	}
	if count, err := CheckRoleFormatPlan(ctx, path, profile, assignments); err != nil || count != 0 {
		t.Errorf("CheckRoleFormatPlan(position only saved) = %d/%v, want 0/nil", count, err)
	}
	if got := readCQRWSTEntry(t, path, "customXml/keep.xml"); got != `<data>unchanged</data>` {
		t.Errorf("ApplyRoleFormatPlan(position only) unrelated part = %q, want unchanged", got)
	}
}

func TestCaptionBindingValidationRequiresDirectKeepNextDespiteInheritedTrue(t *testing.T) {
	for _, executableStyle := range []bool{false, true} {
		t.Run(map[bool]string{false: "position only", true: "with paragraph rule"}[executableStyle], func(t *testing.T) {
			ctx := context.Background()
			caption := strings.Replace(positionOnlyTableCaption, `<w:keepNext w:val="0"/>`, `<w:pStyle w:val="InheritedBinding"/>`, 1)
			original := positionOnlyCaptionDocument(caption + positionOnlyTable)
			path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
				"word/document.xml": original,
				"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="InheritedBinding"><w:name w:val="InheritedBinding"/><w:pPr><w:keepNext/></w:pPr></w:style></w:styles>`,
			})
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: "above"}}
			if executableStyle {
				profile.Styles = map[string]templateprofile.StyleRule{"table_caption": {Alignment: "right"}}
			}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "table_caption", Text: "Table 2-2 Working states", Trusted: true, Index: 0}}
			observations, err := InspectCaptionBindings(original, profile, assignments)
			if err != nil || len(observations) != 1 || observations[0].Verification != "fail" {
				t.Fatalf("InspectCaptionBindings(inherited true) = %+v/%v, want missing direct binding failure", observations, err)
			}
			if issues, err := ValidateRoleFormatPlan(ctx, path, profile, assignments); err != nil || len(issues) != 1 || issues[0].Property != "keepNext" {
				t.Errorf("ValidateRoleFormatPlan(inherited true without direct binding) = %+v/%v, want one direct keepNext issue", issues, err)
			}
			if count, err := ApplyRoleFormatPlan(ctx, path, profile, assignments); err != nil || count != 1 {
				t.Fatalf("ApplyRoleFormatPlan(inherited true) = %d/%v, want one direct binding edit", count, err)
			}
			if issues, err := ValidateRoleFormatPlan(ctx, path, profile, assignments); err != nil || len(issues) != 0 {
				t.Errorf("ValidateRoleFormatPlan(saved direct binding) = %+v/%v, want no issues", issues, err)
			}
		})
	}
}
