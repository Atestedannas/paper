package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNumberingInstanceOverrideSurvivesTemplateRepair(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 Introduction</w:t></w:r></w:p>`)
	pkg, err := ooxmlpkg.Open(template)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Set("word/styles.xml", []byte(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:numPr><w:numId w:val="22"/></w:numPr></w:pPr></w:style></w:styles>`))
	pkg.Set("word/numbering.xml", []byte(`<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="9"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/><w:pPr><w:ind w:left="400"/></w:pPr></w:lvl></w:abstractNum><w:num w:numId="22"><w:abstractNumId w:val="9"/><w:lvlOverride w:ilvl="0"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/><w:pPr><w:ind w:left="900"/></w:pPr></w:lvl></w:lvlOverride></w:num></w:numbering>`))
	if err := pkg.Write(template); err != nil {
		t.Fatal(err)
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	target := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr><w:ind w:left="120"/></w:pPr><w:r><w:t>1 Student title</w:t></w:r></w:p>`)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Index: 0, Role: "heading_1", Text: "1 Student title", Trusted: true, Confidence: 1}}
	if changed, err := ApplyRoleFormatPlan(context.Background(), target, profile, roles); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(override)=%d, %v, want 1/nil", changed, err)
	}
	got := readCQRWSTDocumentXML(t, target)
	if !strings.Contains(got, `w:left="900"`) || !strings.Contains(got, `<w:numId w:val="3"/>`) || strings.Contains(got, `<w:numId w:val="22"/>`) {
		t.Errorf("saved override repair=%s, want left900 and original numId3", got)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), target, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(override)=%v, %v, want no issues", issues, err)
	}
	if changed, err := CheckRoleFormatPlan(context.Background(), target, profile, roles); err != nil || changed != 0 {
		t.Errorf("CheckRoleFormatPlan(override second pass)=%d, %v, want 0/nil", changed, err)
	}
}
