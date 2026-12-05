package templateapply

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestInlineMathBodyWritesOnlyParagraphProperties(t *testing.T) {
	const characterDefault = `<w:rPr><w:i/><w:bCs/><w:color w:val="FF0000"/></w:rPr>`
	const protected = `<w:r><w:rPr><w:i/><w:bCs/><w:rFonts w:ascii="Calibri"/><w:sz w:val="20"/></w:rPr><w:t>正文中的取值，</w:t></w:r><m:oMath><m:r><w:rPr><w:bCs/><w:sz w:val="20"/></w:rPr><m:rPr><m:sty m:val="i"/></m:rPr><m:t>x</m:t></m:r></m:oMath><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> REF target </w:instrText><w:fldChar w:fldCharType="separate"/><w:t>1</w:t><w:fldChar w:fldCharType="end"/></w:r>`
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		Alignment: "both", FirstLineChars: "200", Line: "360", LineRule: "auto", FontASCII: "Times New Roman", FontSizeHalfPt: "24", BoldSet: true, ItalicSet: true,
	}}}
	paragraph := `<w:p w14:paraId="ABC123"><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/>` + characterDefault + `</w:pPr>` + protected + `</w:p>`
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + paragraph + `</w:body></w:document>`})
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "body", Trusted: true, Confidence: .99, Evidence: []string{"ooxml:inline_math_body_prose"}}}
	plan := BuildRoleFormatPlan(profile, roles)
	if len(plan) != 1 || !plan[0].ParagraphOnly || !plan[0].Apply || !slices.Contains(plan[0].ReviewProperties, "runFormat") {
		t.Fatalf("BuildRoleFormatPlan(inline math body)=%+v, want executable paragraph-only plan with run format review", plan)
	}
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Formulas != 1 || before.Fields["REF target"] != 1 {
		t.Fatalf("CaptureStructure(inline math fixture) formulas/REF=%d/%d, want 1/1", before.Formulas, before.Fields["REF target"])
	}
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(inline math body)=%d,%v, want 1,nil", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, protected) || !strings.Contains(got, characterDefault) || !strings.Contains(got, `w:val="both"`) || !strings.Contains(got, `w:line="360"`) {
		t.Errorf("ApplyRoleFormatPlan(inline math body)=%s, want changed paragraph layout and byte-identical runs, math, fields and paragraph character defaults", got)
	}
	issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(inline math body)=%v,%v, want paragraph properties satisfied", issues, err)
	}
	verified := VerifiedFormatPlan(plan, issues)
	if !slices.Contains(verified[0].ReviewProperties, "runFormat") || verified[0].Reason == "resolved_properties_applied" {
		t.Errorf("VerifiedFormatPlan(inline math body)=%+v, want run properties still under review", verified[0])
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(inline math body)=%v, want none", issues)
	}
	if changed, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 0 {
		t.Errorf("CheckRoleFormatPlan(inline math body)=%d,%v, want 0,nil", changed, err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Set("word/document.xml", []byte(strings.Replace(got, `w:val="both"`, `w:val="right"`, 1)))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || len(issues) != 1 || issues[0].Property != "alignment" {
		t.Errorf("ValidateRoleFormatPlan(damaged inline paragraph alignment)=%v,%v, want alignment failure", issues, err)
	}
}

func TestInlineMathBodyDoesNotBypassMixedEmphasisReview(t *testing.T) {
	roles := mixedBodyTestRoles()
	roles[0].Evidence = []string{"ooxml:inline_math_body_prose"}
	plan := BuildRoleFormatPlan(mixedBodyTestProfile(), roles)
	if len(plan) != 1 || plan[0].Apply || plan[0].PreserveRunSemantics || plan[0].Reason != roles[0].ReviewReason {
		t.Fatalf("BuildRoleFormatPlan(mixed inline math)=%+v, want original emphasis review preserved", plan)
	}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:r><w:rPr><w:i/></w:rPr><w:t>已有局部强调，</w:t></w:r><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath><w:r><w:t>保留整段等待复核。</w:t></w:r></w:p>`)
	before := readCQRWSTDocumentXML(t, path)
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), roles); err != nil || changed != 0 {
		t.Errorf("ApplyRoleFormatPlan(mixed inline math)=%d,%v, want 0,nil", changed, err)
	}
	if got := readCQRWSTDocumentXML(t, path); got != before {
		t.Errorf("ApplyRoleFormatPlan(mixed inline math) changed protected paragraph: %s", got)
	}
}

func TestInlineMathBodyDoesNotExecuteCharacterOnlyRule(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontASCII: "Times New Roman", FontSizeHalfPt: "24", Bold: true, BoldSet: true}}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "body", Trusted: true, Evidence: []string{"ooxml:inline_math_body_prose"}}}
	plan := BuildRoleFormatPlan(profile, roles)
	if len(plan) != 1 || plan[0].Apply || !slices.Contains(plan[0].ReviewProperties, "runFormat") {
		t.Errorf("BuildRoleFormatPlan(character-only inline math rule)=%+v, want no writer and retained run format review", plan)
	}
}

func TestInlineMathBodyPreservesDefaultCharacterSpacing(t *testing.T) {
	const characterDefault = `<w:rPr><w:spacing w:val="20"/><w:i/></w:rPr>`
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {Line: "360", LineRule: "auto"}}}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr>`+characterDefault+`</w:pPr><w:r><w:t>正文中的变量，</w:t></w:r><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath><w:r><w:t>保留字符间距。</w:t></w:r></w:p>`)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "body", Trusted: true, Evidence: []string{"ooxml:inline_math_body_prose"}}}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, characterDefault) || !strings.Contains(got, `<w:spacing w:line="360" w:lineRule="auto"/>`) {
		t.Errorf("ApplyRoleFormatPlan(inline body with nested character spacing)=%s, want unchanged rPr and separate direct paragraph spacing", got)
	}
}
