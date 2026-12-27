package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestEnsureSectionsHaveTemplatePageSetup(t *testing.T) {
	pageSetup := templateprofile.PageSetupRule{
		PageWidthTwips:    "11906",
		PageHeightTwips:   "16838",
		MarginTopTwips:    "1418",
		MarginBottomTwips: "1134",
		MarginLeftTwips:   "1418",
		MarginRightTwips:  "1134",
		HeaderMarginTwips: "851",
		FooterMarginTwips: "992",
	}
	docXML := `<w:document><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:t>正文</w:t></w:r></w:p>` +
		`<w:sectPr/>` +
		`</w:body></w:document>`

	got, changed := ensureSectionsHaveTemplatePageSetup(docXML, pageSetup)
	if changed != 2 {
		t.Fatalf("changed = %d, want 2", changed)
	}
	if strings.Count(got, `w:top="1418"`) != 2 || strings.Count(got, `w:header="851"`) != 2 || strings.Count(got, `w:footer="992"`) != 2 {
		t.Fatalf("expected all sections synced with template pgMar: %s", got)
	}
	if _, again := ensureSectionsHaveTemplatePageSetup(got, pageSetup); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestApplyBodySnapToGridOffOnlyWhenExactLineRule(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="B1"><w:r><w:t>正文段落</w:t></w:r></w:p>` +
		`<w:p w14:paraId="C1"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>func main() {}</w:t></w:r></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`</w:body></w:document>`
	roles := []roleclassify.Assignment{
		{NodeID: "p:B1", Role: "body", Index: 0, Trusted: true},
		{NodeID: "p:C1", Role: "body", Index: 1, Trusted: true},
	}

	autoProfile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {Line: "360", LineRule: "auto"}}}
	if _, changed := applyBodySnapToGridOffInDocumentXML(docXML, autoProfile, roles); changed != 0 {
		t.Fatalf("auto lineRule should not inject snapToGrid=0, got %d", changed)
	}

	exactProfile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {Line: "400", LineRule: "exact"}}}
	got, changed := applyBodySnapToGridOffInDocumentXML(docXML, exactProfile, roles)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only B1)", changed)
	}
	if !strings.Contains(got, `<w:snapToGrid w:val="0"/>`) || strings.Count(got, `<w:snapToGrid`) != 1 {
		t.Fatalf("expected snapToGrid=0 only on body B1: %s", got)
	}
	if _, again := applyBodySnapToGridOffInDocumentXML(got, exactProfile, roles); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestSyncSettingsXMLForTemplateOddEvenAndUpdateFields(t *testing.T) {
	base := `<?xml version="1.0" encoding="UTF-8"?><w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:evenAndOddHeaders/></w:settings>`

	uniform := &templateprofile.Profile{RulePack: templateprofile.RulePack{HeaderPolicy: "uniform"}}
	gotUniform, changed := syncSettingsXMLForTemplate(base, uniform)
	if !changed || strings.Contains(gotUniform, "evenAndOddHeaders") || !strings.Contains(gotUniform, `<w:updateFields w:val="true"/>`) {
		t.Fatalf("uniform sync failed: changed=%v xml=%s", changed, gotUniform)
	}
	if _, again := syncSettingsXMLForTemplate(gotUniform, uniform); again {
		t.Fatalf("expected uniform settings sync idempotent")
	}

	oddEven := &templateprofile.Profile{RulePack: templateprofile.RulePack{HeaderPolicy: "odd_even"}}
	gotOddEven, changed2 := syncSettingsXMLForTemplate(gotUniform, oddEven)
	if !changed2 || !strings.Contains(gotOddEven, `<w:evenAndOddHeaders/>`) || !strings.Contains(gotOddEven, `<w:updateFields w:val="true"/>`) {
		t.Fatalf("odd_even sync failed: changed=%v xml=%s", changed2, gotOddEven)
	}
}

func TestSanitizeDocDefaultsFontsInStylesXMLPreservesPPrDefault(t *testing.T) {
	pPrDefault := `<w:pPrDefault><w:pPr><w:spacing w:after="160" w:line="259" w:lineRule="auto"/></w:pPr></w:pPrDefault>`
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:asciiTheme="minorHAnsi" w:eastAsia="等线" w:eastAsiaTheme="minorEastAsia" w:hAnsi="Calibri" w:hAnsiTheme="minorHAnsi"/></w:rPr></w:rPrDefault>` + pPrDefault + `</w:docDefaults>` +
		`</w:styles>`
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman"},
		},
	}

	got, changed := sanitizeDocDefaultsFontsInStylesXML(stylesXML, profile)
	if !changed {
		t.Fatalf("expected docDefaults fonts cleaned")
	}
	for _, want := range []string{`w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:hAnsi="Times New Roman"`, pPrDefault} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, gone := range []string{`Calibri`, `等线`, `asciiTheme`, `eastAsiaTheme`, `hAnsiTheme`} {
		if strings.Contains(got, gone) {
			t.Errorf("placeholder %q still present in %s", gone, got)
		}
	}
	if _, again := sanitizeDocDefaultsFontsInStylesXML(got, profile); again {
		t.Fatalf("expected docDefaults sanitization idempotent")
	}
}
