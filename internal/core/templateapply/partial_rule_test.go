package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestPartialRuleRepairsCertainPropertiesAndPreservesLine(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"references": {
		ReviewRequired: true, FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", BoldSet: true, Alignment: "both", Line: "999",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{"Line": {State: "conflicting_samples"}, "LineRule": {State: "conflicting_samples"}},
	}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "references", Trusted: true}}
	plan := BuildRoleFormatPlan(profile, assignments)
	if len(plan) != 1 || !plan[0].Apply || len(plan[0].ReviewProperties) != 2 {
		t.Fatalf("partial plan=%#v, want apply and two review properties", plan)
	}
	raw := `<w:document><w:body><w:p w14:paraId="ABCD"><w:pPr><w:spacing w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>[1] Reference</w:t></w:r></w:p></w:body></w:document>`
	got, _ := applyRoleFormatPlanToDocumentXML(raw, profile, assignments)
	for _, want := range []string{`w:line="360"`, `w:lineRule="auto"`, `w:sz w:val="21"`, `w:ascii="Times New Roman"`, `w:jc w:val="both"`, `w:b w:val="false"`} {
		if !strings.Contains(got, want) {
			t.Errorf("partial output missing %s: %s", want, got)
		}
	}
	if _, count := applyRoleFormatPlanToDocumentXML(got, profile, assignments); count != 0 {
		t.Errorf("second pass changes=%d, want 0", count)
	}
}

func TestPropertyConflictBlocksEvenWithoutAggregateReviewFlag(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"references": {
		FontSizeHalfPt: "21", Line: "400", LineRule: "exact",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{"Line": {State: "conflicting_samples"}},
	}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "references", Trusted: true}}
	plan := BuildRoleFormatPlan(profile, assignments)
	if len(plan) != 1 || !plan[0].Apply || len(plan[0].ReviewProperties) != 2 {
		t.Fatalf("BuildRoleFormatPlan(conflicting line) = %#v, want only spacing blocked", plan)
	}
	raw := `<w:document><w:body><w:p w14:paraId="ABCD"><w:pPr><w:spacing w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:t>[1] Reference</w:t></w:r></w:p></w:body></w:document>`
	got, _ := applyRoleFormatPlanToDocumentXML(raw, profile, assignments)
	if !strings.Contains(got, `w:line="360"`) || !strings.Contains(got, `w:lineRule="auto"`) || !strings.Contains(got, `w:sz w:val="21"`) {
		t.Fatalf("property conflict output=%s, want original 360/auto and repaired size 21", got)
	}
}

func TestHeadingPartialRepairPreservesInheritedConflictProperties(t *testing.T) {
	styles := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="StudentHeading"><w:rPr><w:b/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Heading1"><w:pPr><w:numPr><w:numId w:val="7"/></w:numPr></w:pPr><w:rPr><w:b w:val="false"/></w:rPr></w:style></w:styles>`
	file := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABCD"><w:pPr><w:pStyle w:val="StudentHeading"/></w:pPr><w:r><w:rPr><w:sz w:val="30"/></w:rPr><w:t>1 保留原继承格式</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": styles})
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {
		FontSizeHalfPt: "28", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"Bold": {State: "conflicting_samples"}},
	}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "heading_1", Trusted: true}}
	if _, err := ApplyRoleFormatPlan(context.Background(), file, profile, assignments); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, file)
	if !strings.Contains(got, `w:pStyle w:val="StudentHeading"`) || !strings.Contains(got, `w:sz w:val="28"`) || !strings.Contains(got, `w:outlineLvl w:val="0"`) {
		t.Fatalf("partial heading output = %s, want original inherited style, repaired size and structural outline", got)
	}
	if gotStyles := readCQRWSTEntry(t, file, "word/styles.xml"); gotStyles != styles {
		t.Errorf("partial heading repair changed shared styles: got %s, want %s", gotStyles, styles)
	}
	effective, err := templateprofile.ResolveDocumentEffectiveStyles(file)
	if err != nil {
		t.Fatal(err)
	}
	if !effective[0].BoldSet || !effective[0].Bold {
		t.Errorf("partial heading effective bold = %t (known %t), want original inherited true", effective[0].Bold, effective[0].BoldSet)
	}
}

func TestRunningFormattingPreservesFieldsAndUsesSeparateFontSlots(t *testing.T) {
	footer := `<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGE </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`
	file := writeCQRWSTDocxWithEntries(t, `<w:sectPr><w:footerReference w:type="default" r:id="f"/></w:sectPr>`, map[string]string{
		"word/footer1.xml": footer, "word/_rels/document.xml.rels": `<Relationships><Relationship Id="f" Target="footer1.xml" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer"/></Relationships>`,
	})
	p := &templateprofile.Profile{Footer: templateprofile.HeaderFooterRule{Exists: true, FontEastAsia: "宋体", FontAscii: "Times New Roman", FontSizeHalfPt: "21"}}
	count, err := ApplyTemplateProfileRunningFormatting(context.Background(), file, p)
	if err != nil || count != 1 {
		t.Fatalf("running apply=%d %v, want 1 nil", count, err)
	}
	got := readCQRWSTEntry(t, file, "word/footer1.xml")
	for _, want := range []string{`<w:instrText> PAGE </w:instrText>`, `w:fldCharType="begin"`, `w:fldCharType="end"`, `w:ascii="Times New Roman"`, `w:eastAsia="宋体"`, `w:sz w:val="21"`} {
		if !strings.Contains(got, want) {
			t.Errorf("footer missing %s: %s", want, got)
		}
	}
	count, err = ApplyTemplateProfileRunningFormatting(context.Background(), file, p)
	if err != nil || count != 0 {
		t.Errorf("second running apply=%d %v, want 0 nil", count, err)
	}
}

func TestHeadingRepairDoesNotIntroduceMissingStyle(t *testing.T) {
	styles := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="StudentHeading"><w:rPr><w:b/></w:rPr></w:style></w:styles>`
	file := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABCD"><w:pPr><w:pStyle w:val="StudentHeading"/></w:pPr><w:r><w:t>1 Introduction</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": styles})
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "28", BoldSet: true, ItalicSet: true}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "heading_1", Trusted: true}}
	if _, err := ApplyRoleFormatPlan(context.Background(), file, profile, assignments); err != nil {
		t.Fatal(err)
	}
	issues, err := ValidateRoleFormatPlan(context.Background(), file, profile, assignments)
	if err != nil || len(issues) != 0 {
		t.Fatalf("repaired heading validation=%v error=%v, want no issues", issues, err)
	}
	if got := readCQRWSTDocumentXML(t, file); !strings.Contains(got, `w:pStyle w:val="StudentHeading"`) {
		t.Errorf("heading output=%s, want original style reference", got)
	}
}

func TestHeadingRepairPreservesInheritedNumberingAndSharedStyles(t *testing.T) {
	styles := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Heading1"><w:pPr><w:numPr><w:numId w:val="7"/></w:numPr></w:pPr></w:style></w:styles>`
	file := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABCD"><w:pPr><w:pStyle w:val="Heading1"/><w:numPr><w:numId w:val="7"/></w:numPr></w:pPr><w:r><w:t>Introduction</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": styles})
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "28"}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "heading_1", Trusted: true}}
	if _, err := ApplyRoleFormatPlan(context.Background(), file, profile, assignments); err != nil {
		t.Fatal(err)
	}
	if got := readCQRWSTEntry(t, file, "word/styles.xml"); got != styles {
		t.Errorf("shared styles changed: got %s, want %s", got, styles)
	}
	if got := readCQRWSTDocumentXML(t, file); !strings.Contains(got, `w:numId w:val="7"`) {
		t.Errorf("lost source numbering: %s", got)
	}
}
