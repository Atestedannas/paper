package fileprocessor

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/pkg/aiclassifier"
)

func TestFormatRuleEnginePriority(t *testing.T) {
	engine := &FormatRuleEngine{
		processor: NewEnhancedProcessor(),
		defaults: map[string]ParagraphFormatSpec{
			"heading_1": {FontEastAsia: "默认", FontSizeHalfPt: 24, Bold: true},
		},
		namedStyles: map[string]ParagraphFormatSpec{
			"heading_1": {FontEastAsia: "命名样式", FontSizeHalfPt: 28, Bold: true},
		},
		compiled: map[string]ParagraphFormatSpec{
			"heading_1": {FontEastAsia: "模板采样", FontSizeHalfPt: 30, Bold: true},
		},
		userOverrides: map[string]interface{}{
			"headings": map[string]interface{}{
				"level1": map[string]interface{}{"font_name": "用户覆盖", "font_size_pt": 16.0, "bold": false},
			},
		},
	}

	spec, ok := engine.GetRule("heading_1")
	if !ok {
		t.Fatal("expected heading_1 rule")
	}
	if spec.FontEastAsia != "用户覆盖" || spec.FontSizeHalfPt != 32 || spec.Bold {
		t.Fatalf("unexpected merged rule: %#v", spec)
	}
}

func TestCompiledSamplingOverridesNamedStyle(t *testing.T) {
	engine := &FormatRuleEngine{
		defaults: map[string]ParagraphFormatSpec{
			"heading_1": {FontEastAsia: "default", FontSizeHalfPt: 24},
		},
		namedStyles: map[string]ParagraphFormatSpec{
			"heading_1": {FontEastAsia: "named", FontSizeHalfPt: 28},
		},
		compiled: map[string]ParagraphFormatSpec{
			"heading_1": {FontEastAsia: "sampled", FontSizeHalfPt: 30},
		},
	}

	spec, ok := engine.GetRule("heading_1")
	if !ok || spec.FontEastAsia != "sampled" || spec.FontSizeHalfPt != 30 {
		t.Fatalf("direct template sampling must override inherited named style: %#v", spec)
	}
}

func TestTemplateStyleExtractorExpandsFullBasedOnChain(t *testing.T) {
	dir := t.TempDir()
	templatePath := filepath.Join(dir, "deep-styles.docx")
	doc := document.New()
	parentID := ""
	for level := 0; level < 8; level++ {
		styleID := fmt.Sprintf("DeepStyle%d", level)
		style := doc.Styles.AddStyle(styleID, wml.ST_StyleTypeParagraph, false)
		if level == 7 {
			style.SetName("heading 1")
		} else {
			style.SetName(styleID)
		}
		if parentID != "" {
			style.SetBasedOn(parentID)
		}
		if level == 0 {
			style.X().RPr = wml.NewCT_RPr()
			style.X().RPr.RFonts = wml.NewCT_Fonts()
			style.X().RPr.RFonts.EastAsiaAttr = stringPtr("InheritedFont")
			size := uint64(36)
			style.X().RPr.Sz = wml.NewCT_HpsMeasure()
			style.X().RPr.Sz.ValAttr.ST_UnsignedDecimalNumber = &size
		}
		if level == 7 {
			style.X().PPr = wml.NewCT_PPrGeneral()
			style.X().PPr.Jc = wml.NewCT_Jc()
			style.X().PPr.Jc.ValAttr = wml.ST_JcCenter
		}
		parentID = styleID
	}
	if err := doc.SaveToFile(templatePath); err != nil {
		t.Fatal(err)
	}
	doc.Close()

	specs, err := NewTemplateStyleExtractor().ExtractFromTemplate(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs["heading_1"]
	if spec.FontEastAsia != "InheritedFont" || spec.FontSizeHalfPt != 36 ||
		!spec.AlignmentSet || spec.Alignment != wml.ST_JcCenter {
		t.Fatalf("basedOn chain was not fully expanded: %#v", spec)
	}
}

func TestFormatPlannerRespectsDependencies(t *testing.T) {
	plan, err := NewFormatPlanner().Plan()
	if err != nil {
		t.Fatal(err)
	}
	position := map[FormatStep]int{}
	for index, step := range plan {
		position[step] = index
	}
	for step, dependencies := range map[FormatStep][]FormatStep{
		FormatStepHeaderFooter: {FormatStepPageSetup},
		FormatStepParagraphs:   {FormatStepClassify},
		FormatStepPageBreaks:   {FormatStepParagraphs},
		FormatStepTables:       {FormatStepParagraphs},
		FormatStepVerify:       {FormatStepHeaderFooter, FormatStepPageBreaks, FormatStepTables},
	} {
		for _, dependency := range dependencies {
			if position[dependency] >= position[step] {
				t.Fatalf("%s must run before %s: %v", dependency, step, plan)
			}
		}
	}
}

func TestRepairAgentRunsVerifyRepairLoop(t *testing.T) {
	doc := document.New()
	para := doc.AddParagraph()
	run := para.AddRun()
	run.AddText("这是用于验证修复代理的正文段落，包含足够文本以稳定识别为论文正文。")
	run.X().RPr = wml.NewCT_RPr()
	run.X().RPr.RFonts = wml.NewCT_Fonts()
	run.X().RPr.RFonts.EastAsiaAttr = stringPtr("仿宋")
	run.X().RPr.RFonts.AsciiAttr = stringPtr("Arial")
	wrongSize := uint64(20)
	run.X().RPr.Sz = wml.NewCT_HpsMeasure()
	run.X().RPr.Sz.ValAttr.ST_UnsignedDecimalNumber = &wrongSize
	para.X().PPr = wml.NewCT_PPr()
	para.X().PPr.Jc = wml.NewCT_Jc()
	para.X().PPr.Jc.ValAttr = wml.ST_JcLeft

	specs := map[string]ParagraphFormatSpec{
		"body": {
			FontEastAsia: "宋体", FontAscii: "Times New Roman", FontSizeHalfPt: 24,
			AlignmentSet: true, Alignment: wml.ST_JcBoth, SampleCount: 3,
		},
	}
	result := NewRepairAgent(NewEnhancedProcessor(), 3).Run(doc, specs)
	if result.TotalFixes == 0 || result.FinalDiffs != 0 || result.NeedsManualReview {
		t.Fatalf("unexpected repair result: %#v", result)
	}
}

func TestHeaderFooterProfileFeedsRuleEngine(t *testing.T) {
	spec, ok := headerFooterFormatSpec(templateprofile.HeaderFooterRule{
		Exists: true, FontEastAsia: "仿宋", FontSizeHalfPt: "18",
	})
	if !ok || spec.FontEastAsia != "仿宋" || spec.FontSizeHalfPt != 18 {
		t.Fatalf("unexpected header spec: %#v", spec)
	}
}

func TestTemplateHeaderFormatFlowsThroughRuleEngineToOutput(t *testing.T) {
	dir := t.TempDir()
	templatePath := filepath.Join(dir, "template.docx")
	templateDoc := document.New()
	header := templateDoc.AddHeader()
	paragraph := header.AddParagraph()
	run := paragraph.AddRun()
	run.AddText("模板页眉")
	run.X().RPr = wml.NewCT_RPr()
	run.X().RPr.RFonts = wml.NewCT_Fonts()
	run.X().RPr.RFonts.EastAsiaAttr = stringPtr("仿宋")
	size := uint64(18)
	run.X().RPr.Sz = wml.NewCT_HpsMeasure()
	run.X().RPr.Sz.ValAttr.ST_UnsignedDecimalNumber = &size
	templateDoc.BodySection().SetHeader(header, wml.ST_HdrFtrDefault)
	if err := templateDoc.SaveToFile(templatePath); err != nil {
		t.Fatal(err)
	}
	templateDoc.Close()

	processor := NewEnhancedProcessor()
	engine, err := NewFormatRuleEngine(processor, templatePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	headerSpec, ok := engine.GetRule("header")
	if !ok || headerSpec.FontEastAsia != "仿宋" || headerSpec.FontSizeHalfPt != 18 {
		t.Fatalf("unexpected extracted header rule: %#v", headerSpec)
	}

	outputPath := filepath.Join(dir, "output.docx")
	outputDoc := document.New()
	rules := map[string]interface{}{"header": map[string]interface{}{"content": "输出页眉"}}
	locks, err := processor.applyTemplateFormatting(outputDoc, rules, engine.Rules())
	if err != nil {
		t.Fatal(err)
	}
	if !locks.IsLocked("header", len(outputDoc.Headers())) {
		t.Fatal("verified header format was not locked")
	}
	if err := outputDoc.SaveToFile(outputPath); err != nil {
		t.Fatal(err)
	}
	outputDoc.Close()

	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	headerXML, ok := pkg.Get("word/header1.xml")
	if !ok {
		t.Fatal("word/header1.xml missing")
	}
	xml := string(headerXML)
	if !strings.Contains(xml, `w:eastAsia="仿宋"`) || !strings.Contains(xml, `w:val="18"`) {
		t.Fatalf("template header style was not written to output: %s", xml)
	}
}

func TestFormatLockInvalidatesWhenClassificationCountChanges(t *testing.T) {
	locks := NewFormatLockManager()
	locks.Lock("body", 3)
	if !locks.IsLocked("body", 3) {
		t.Fatal("expected verified type to be locked")
	}
	if locks.IsLocked("body", 4) {
		t.Fatal("classification count change must invalidate lock")
	}
}

func TestLockedParagraphTypeSkipsLaterWriters(t *testing.T) {
	processor := NewEnhancedProcessor()
	doc := document.New()
	paragraph := doc.AddParagraph()
	paragraph.AddRun().AddText("locked body")
	classified := map[string][]document.Paragraph{"body": {paragraph}}
	locks := NewFormatLockManager()
	locks.Lock("body", 1)

	writes := NewAIFormatApplier(processor).Apply(classified, map[string]ParagraphFormatSpec{
		"body": {FontEastAsia: "ShouldNotBeWritten", FontSizeHalfPt: 40},
	}, lockedCategoryMap(locks, classified))
	if writes != 0 || extractParaFormatSpec(paragraph).FontEastAsia == "ShouldNotBeWritten" {
		t.Fatal("locked paragraph type was modified by a later writer")
	}
	if got := unlockedV2Paragraphs(locks, []V2ClassifiedPara{{Para: paragraph, Text: "locked body", Type: "body"}}); len(got) != 0 {
		t.Fatalf("V2 later writer received locked paragraphs: %#v", got)
	}
}

func TestRunPaperRealTemplateClosedLoop(t *testing.T) {
	t.Skip("legacy V2/CQRWST pipeline removed; the active Profile -> AST -> FormatPlan -> Apply -> Verify regression lives in internal/core/templateapply")

	dir := t.TempDir()
	paperPath := filepath.Join(dir, "user.docx")
	templatePath := filepath.Join(dir, "template.docx")
	copyFile(t, repoFixturePath(t, "uploads", "user.docx"), paperPath)
	copyFile(t, repoFixturePath(t, "uploads", "template.docx"), templatePath)

	processor := NewEnhancedProcessor()
	outputPath, err := NewV2FormatEngine(processor, templatePath).Process(context.Background(), paperPath)
	if err != nil {
		t.Fatal(err)
	}
	headerCount, footerCount, structureOK := verifyCopiedHeaderFooterStructure(templatePath, outputPath)
	if !structureOK {
		t.Fatal("real output header/footer structure differs from template")
	}
	if headerCount > 0 && !processor.formatLocks.IsLocked("header", headerCount) ||
		footerCount > 0 && !processor.formatLocks.IsLocked("footer", footerCount) {
		t.Fatal("verified header/footer package was not locked")
	}

	profile, err := templateprofile.Extract(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	documentXML := readDocxEntry(t, outputPath, "word/document.xml")
	sections := extractSectPrBlocks(documentXML)
	if len(sections) == 0 {
		t.Fatal("real output has no section properties")
	}
	wantPageSize := map[string]string{
		"w:w": profile.PageSetup.PageWidthTwips,
		"w:h": profile.PageSetup.PageHeightTwips,
	}
	wantMargins := map[string]string{
		"w:top":    profile.PageSetup.MarginTopTwips,
		"w:right":  profile.PageSetup.MarginRightTwips,
		"w:bottom": profile.PageSetup.MarginBottomTwips,
		"w:left":   profile.PageSetup.MarginLeftTwips,
		"w:header": profile.PageSetup.HeaderMarginTwips,
		"w:footer": profile.PageSetup.FooterMarginTwips,
	}
	assertAttributes := func(label, section, prefix string, expected map[string]string) {
		start := strings.Index(section, prefix)
		if start < 0 {
			t.Fatalf("%s is missing %s", label, prefix)
		}
		end := strings.Index(section[start:], ">")
		if end < 0 {
			t.Fatalf("%s has malformed %s", label, prefix)
		}
		tag := section[start : start+end+1]
		for attribute, want := range expected {
			if got := strictXMLAttributeValue(tag, attribute); got != want {
				t.Fatalf("%s %s differs from template: got %q want %q", label, attribute, got, want)
			}
		}
	}
	for index, section := range sections {
		label := fmt.Sprintf("section %d", index)
		assertAttributes(label, section, "<w:pgSz", wantPageSize)
		assertAttributes(label, section, "<w:pgMar", wantMargins)
	}

	// The legacy V2 output is patched as raw OOXML by the production workflow.
	// Reopening that intermediate with unioffice is not part of the contract;
	// use the content-equivalent source paragraphs to verify category locks.
	studentDoc, err := document.Open(paperPath)
	if err != nil {
		t.Fatal(err)
	}
	defer studentDoc.Close()
	classified := NewV2DeterministicClassifier(processor).Classify(BodyLevelParagraphsOnly(studentDoc))
	ruleEngine, err := NewFormatRuleEngine(processor, templatePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	paragraphsByType := v2ParagraphMap(classified)
	persistedDiffs := NewFormatVerifier(processor, nil).compareAllWithSpecs(
		paragraphsByType, templateProfileBackedSpecs(ruleEngine.Rules(), ruleEngine.Profile))
	counts := make(map[string]int)
	for _, paragraph := range classified {
		if paragraph.Text != "" {
			counts[paragraph.Type]++
		}
	}
	for _, category := range []string{
		"body", "heading_1", "heading_2", "heading_3", "heading_4",
		"references", "acknowledgements",
	} {
		if counts[category] > 0 && !processor.formatLocks.IsLocked(category, counts[category]) {
			categoryDiffs := make([]FormatDiff, 0)
			for _, diff := range persistedDiffs {
				if diff.Category == category {
					categoryDiffs = append(categoryDiffs, diff)
					if len(categoryDiffs) == 8 {
						break
					}
				}
			}
			t.Fatalf("real output category %s was not verified and locked (count=%d diffs=%#v)", category, counts[category], categoryDiffs)
		}
	}
}

type diagnosticClientStub struct {
	calls int
}

func (s *diagnosticClientStub) ChatCompletion(string) (string, error) {
	s.calls++
	return "模板字号已注入，但段落存在直接格式覆盖；重新应用确定性字号属性。", nil
}

func TestDiagnosticRepairAgentOnlyReturnsAnalysis(t *testing.T) {
	client := &diagnosticClientStub{}
	agent := &DiagnosticRepairAgent{client: client}
	result := agent.Diagnose(2, []FormatDiff{{Category: "body", Property: "font_size"}})
	if client.calls != 1 || len(result) != 1 {
		t.Fatalf("unexpected diagnostic result: calls=%d result=%v", client.calls, result)
	}
}

func TestLegacyFormatVerifierCannotReceiveDeepSeekClient(t *testing.T) {
	verifier := NewFormatVerifier(NewEnhancedProcessor(), &aiclassifier.DeepSeekWebClient{})
	if verifier.client != nil {
		t.Fatal("legacy verifier must not send paragraph snippets to DeepSeek")
	}
}
