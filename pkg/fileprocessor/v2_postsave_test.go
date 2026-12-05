package fileprocessor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/measurement"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestPatchHeaderNormalizationPreservesTemplateHeader(t *testing.T) {
	const headerText = "重庆人文科技学院2026届护理学专业本科毕业论文"
	inputPath := writeTinyDocxFixture(t, t.TempDir(), "input.docx", map[string]string{
		"word/header1.xml": `<w:hdr><w:p><w:r><w:t>` + headerText + `；毕业设计（论文）（设计）</w:t></w:r></w:p></w:hdr>`,
	})
	raw, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatal(err)
	}

	patched, err := patchHeaderNormalization(raw)
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(t.TempDir(), "output.docx")
	if err := os.WriteFile(outputPath, patched, 0o600); err != nil {
		t.Fatal(err)
	}

	headerXML := string(readTinyDocxEntries(t, outputPath)["word/header1.xml"])
	if !strings.Contains(headerXML, headerText) {
		t.Fatalf("template-derived header was changed: %s", headerXML)
	}
	if strings.Contains(headerXML, "毕业设计（论文）（设计）") {
		t.Fatalf("duplicate suffix was not normalized: %s", headerXML)
	}
}

func TestPostSavePatchesPreserveTemplateParagraphStyles(t *testing.T) {
	path := writeTinyDocxFixture(t, t.TempDir(), "output.docx", map[string]string{
		"word/document.xml": `<w:document><w:body>` +
			`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>致谢</w:t></w:r></w:p>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>[1] 文献</w:t></w:r></w:p>` +
			`</w:body></w:document>`,
		"word/styles.xml": `<w:styles><w:style w:styleId="Normal"><w:rPr><w:sz w:val="24"/></w:rPr></w:style></w:styles>`,
	})
	before := readTinyDocxEntries(t, path)

	NewEnhancedProcessor().applyPostSavePatches(path, "")

	after := readTinyDocxEntries(t, path)
	if !tinyDocxEntriesEqual(before, after) {
		t.Fatal("post-save patches changed template-derived paragraph styles")
	}
}

func TestApplyHeaderFooterCreatesReferencedTemplateHeader(t *testing.T) {
	doc := document.New()
	defer doc.Close()

	processor := NewEnhancedProcessor()
	rules := map[string]interface{}{
		"header": map[string]interface{}{"content": "模板页眉"},
	}
	specs := map[string]ParagraphFormatSpec{
		"header": {
			FontEastAsia:   "仿宋",
			FontSizeHalfPt: 18,
			AlignmentSet:   true,
			Alignment:      wml.ST_JcCenter,
		},
	}

	if err := processor.applyHeaderFooter(doc, rules, specs); err != nil {
		t.Fatal(err)
	}
	if !documentHasUsableHeader(doc) {
		t.Fatal("template header was not created")
	}
	if !headerFooterMatchesSpec(doc, specs["header"], true) {
		t.Fatal("template header style was not applied")
	}

	hasHeaderReference := false
	for _, ref := range doc.BodySection().X().EG_HdrFtrReferences {
		if ref.HeaderReference != nil {
			hasHeaderReference = true
			break
		}
	}
	if !hasHeaderReference {
		t.Fatal("created header is not referenced by the document section")
	}
}

func TestFormatRuleEngineTemplateRuleDoesNotInheritFallback(t *testing.T) {
	engine := &FormatRuleEngine{
		compiled: map[string]ParagraphFormatSpec{
			"heading_1": {
				FontEastAsia:   "宋体",
				FontSizeHalfPt: 36,
				AlignmentSet:   true,
				Alignment:      wml.ST_JcCenter,
			},
		},
		defaults: defaultParagraphFormatSpecs(),
	}

	spec, ok := engine.GetRule("heading_1")
	if !ok {
		t.Fatal("compiled template rule was not returned")
	}
	if spec.FontEastAsia != "宋体" || spec.FontSizeHalfPt != 36 || spec.Bold {
		t.Fatalf("hardcoded fallback contaminated template rule: %#v", spec)
	}
	if spec.SpaceBefore != 0 || spec.SpaceAfter != 0 || spec.FirstLineIndent != 0 {
		t.Fatalf("fallback paragraph spacing contaminated template rule: %#v", spec)
	}
}

func TestApplySpecPreservesSpacingAndIndentAbsentFromTemplate(t *testing.T) {
	doc := document.New()
	defer doc.Close()

	paragraph := doc.AddParagraph()
	paragraph.AddRun().AddText("正文")
	paragraph.Properties().Spacing().SetBefore(240 * measurement.Twips)
	paragraph.Properties().Spacing().SetAfter(240 * measurement.Twips)
	paragraph.Properties().SetFirstLineIndent(480 * measurement.Twips)

	NewAIFormatApplier(NewEnhancedProcessor()).ApplySpecToPara(paragraph, ParagraphFormatSpec{
		FontEastAsia:   "宋体",
		FontSizeHalfPt: 24,
	})

	pPr := paragraph.X().PPr
	if pPr.Spacing == nil || pPr.Spacing.BeforeAttr == nil || pPr.Spacing.AfterAttr == nil {
		t.Fatalf("student paragraph spacing was cleared: %#v", pPr.Spacing)
	}
	if pPr.Ind == nil || pPr.Ind.FirstLineAttr == nil {
		t.Fatalf("student first-line indent was cleared: %#v", pPr.Ind)
	}
}

func TestVerifyDOCXContentPreservedRejectsTextChanges(t *testing.T) {
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "source.docx")
	outputPath := filepath.Join(dir, "output.docx")
	for path, text := range map[string]string{
		sourcePath: "same thesis text",
		outputPath: "changed thesis text",
	} {
		doc := document.New()
		doc.AddParagraph().AddRun().AddText(text)
		if err := doc.SaveToFile(path); err != nil {
			doc.Close()
			t.Fatal(err)
		}
		doc.Close()
	}
	processor := NewEnhancedProcessor()
	source, err := captureDOCXContent(processor, sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyDOCXContentPreserved(processor, source, sourcePath); err != nil {
		t.Fatalf("unchanged document rejected: %v", err)
	}
	if err := verifyDOCXContentPreserved(processor, source, outputPath); err == nil {
		t.Fatal("changed document passed content preservation check")
	}
}

func TestPatchPageMarginsUsesExactTemplateTwips(t *testing.T) {
	got := patchPgMarAttrs(
		`w:top="1417" w:right="1134" w:bottom="1133" w:left="1417" w:header="850" w:footer="991" w:gutter="0"`,
		&templateprofile.PageSetupRule{
			MarginTopTwips: "1418", MarginRightTwips: "1418",
			MarginBottomTwips: "1418", MarginLeftTwips: "1418",
			HeaderMarginTwips: "851", FooterMarginTwips: "992",
		},
	)
	for _, expected := range []string{
		`w:top="1418"`, `w:right="1418"`, `w:bottom="1418"`,
		`w:left="1418"`, `w:header="851"`, `w:footer="992"`, `w:gutter="0"`,
	} {
		if !strings.Contains(got, expected) {
			t.Fatalf("missing %s in %s", expected, got)
		}
	}
}

func TestPatchPageMarginsUpdatesParagraphAndBodySections(t *testing.T) {
	path := writeTinyDocxFixture(t, t.TempDir(), "sections.docx", map[string]string{
		"word/document.xml": `<w:document><w:body>` +
			`<w:p><w:pPr><w:sectPr><w:pgMar w:top="1417" w:right="1417" w:bottom="1417" w:left="1417" w:header="850" w:footer="991"/></w:sectPr></w:pPr></w:p>` +
			`<w:sectPr><w:pgMar w:top="1417" w:right="1417" w:bottom="1417" w:left="1417" w:header="850" w:footer="991"/></w:sectPr>` +
			`</w:body></w:document>`,
	})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	patched, err := patchBodySectPrMarginsFromBytes(raw, &templateprofile.PageSetupRule{
		MarginTopTwips: "1418", MarginRightTwips: "1418",
		MarginBottomTwips: "1418", MarginLeftTwips: "1418",
		HeaderMarginTwips: "851", FooterMarginTwips: "992",
	})
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "patched.docx")
	if err := os.WriteFile(output, patched, 0o600); err != nil {
		t.Fatal(err)
	}
	xml := string(readTinyDocxEntries(t, output)["word/document.xml"])
	if strings.Count(xml, `w:top="1418"`) != 2 || strings.Contains(xml, `w:top="1417"`) {
		t.Fatalf("not all section margins were patched: %s", xml)
	}
}

func TestApplyProfilePageSetupUpdatesEverySection(t *testing.T) {
	doc := document.New()
	sectionParagraph := doc.AddParagraph()
	sectionParagraph.X().PPr = wml.NewCT_PPr()
	sectionParagraph.X().PPr.SectPr = wml.NewCT_SectPr()

	profile := &templateprofile.Profile{PageSetup: templateprofile.PageSetupRule{
		PageWidthTwips: "15840", PageHeightTwips: "12240", Orientation: "landscape",
		MarginTopTwips: "1001", MarginRightTwips: "1002",
		MarginBottomTwips: "1003", MarginLeftTwips: "1004",
		HeaderMarginTwips: "1005", FooterMarginTwips: "1006",
	}}
	ApplyProfilePageMargins(doc, profile)

	for index, section := range []*wml.CT_SectPr{doc.BodySection().X(), sectionParagraph.X().PPr.SectPr} {
		if section.PgSz == nil || section.PgSz.WAttr == nil || section.PgSz.HAttr == nil ||
			*section.PgSz.WAttr.ST_UnsignedDecimalNumber != 15840 ||
			*section.PgSz.HAttr.ST_UnsignedDecimalNumber != 12240 ||
			section.PgSz.OrientAttr != wml.ST_PageOrientationLandscape {
			t.Fatalf("section %d page size mismatch: %#v", index, section.PgSz)
		}
		if section.PgMar == nil ||
			*section.PgMar.TopAttr.Int64 != 1001 ||
			*section.PgMar.RightAttr.ST_UnsignedDecimalNumber != 1002 ||
			*section.PgMar.BottomAttr.Int64 != 1003 ||
			*section.PgMar.LeftAttr.ST_UnsignedDecimalNumber != 1004 ||
			*section.PgMar.HeaderAttr.ST_UnsignedDecimalNumber != 1005 ||
			*section.PgMar.FooterAttr.ST_UnsignedDecimalNumber != 1006 {
			t.Fatalf("section %d margins mismatch: %#v", index, section.PgMar)
		}
	}
}
