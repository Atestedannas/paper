package templateprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectiveBoldInheritanceAndRunScope(t *testing.T) {
	styles := `<w:styles><w:style w:type="paragraph" w:default="1" w:styleId="Normal"/>` +
		`<w:style w:type="paragraph" w:styleId="Bold"><w:basedOn w:val="Normal"/><w:rPr><w:b/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Toggle"><w:basedOn w:val="Bold"/><w:rPr><w:b/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Inherit"><w:basedOn w:val="Bold"/></w:style>` +
		`<w:style w:type="character" w:styleId="Emphasis"><w:rPr><w:b/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Cycle"><w:basedOn w:val="Cycle"/></w:style></w:styles>`
	defs := parseStyleDefinitions(styles)
	run := func(props, text string) string {
		return `<w:r><w:rPr>` + props + `</w:rPr><w:t>` + text + `</w:t></w:r>`
	}
	for _, tt := range []struct {
		name, ppr, runs string
		bold, known     bool
	}{
		{"default off", "", run("", "普通正文"), false, true},
		{"paragraph mark", `<w:rPr><w:b/></w:rPr>`, run("", "普通正文"), false, true},
		{"complex bold alone", "", run(`<w:bCs/>`, "普通正文Latin"), false, true},
		{"forced complex script", "", run(`<w:bCs/><w:cs/>`, "普通正文"), true, true},
		{"inherited bold", `<w:pStyle w:val="Inherit"/>`, run("", "正文"), true, true},
		{"style toggle", `<w:pStyle w:val="Toggle"/>`, run("", "正文"), false, true},
		{"direct false", `<w:pStyle w:val="Bold"/>`, run(`<w:b w:val="0"/>`, "正文"), false, true},
		{"direct on", "", run(`<w:b/>`, "正文"), true, true},
		{"character style", "", run(`<w:rStyle w:val="Emphasis"/>`, "正文"), true, true},
		{"mixed emphasis", "", run("", "普通文字") + run(`<w:b/>`, "强调"), false, false},
		{"split runs", "", run("", "普通") + run("", "文字"), false, true},
		{"missing style", `<w:pStyle w:val="missing"/>`, run("", "正文"), false, false},
		{"cyclic style", `<w:pStyle w:val="Cycle"/>`, run("", "正文"), false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := `<w:p><w:pPr>` + tt.ppr + `</w:pPr>` + tt.runs + `</w:p>`
			bold, known, reason := resolveParagraphBold(raw, defs)
			if bold != tt.bold || known != tt.known {
				t.Fatalf("resolveParagraphBold(%s) = (%t,%t,%s), want (%t,%t)", tt.name, bold, known, reason, tt.bold, tt.known)
			}
		})
	}
}

func TestReadBoldPropertiesUsesExactXMLNames(t *testing.T) {
	for _, raw := range []string{`<w:rPr><w:bdr/><w:br/></w:rPr>`, `<w:pPr><w:rPr><w:b/></w:rPr></w:pPr>`} {
		p, ok := readBoldProperties(raw)
		if !ok || p.b != nil {
			t.Fatalf("readBoldProperties(%s) = %#v,%t, want no text bold declaration", raw, p, ok)
		}
	}
	p, ok := readBoldProperties(`<x:rPr xmlns:x="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><x:b x:val="off"/></x:rPr>`)
	if !ok || p.b == nil || *p.b {
		t.Fatalf("readBoldProperties(alternate prefix) = %#v,%t, want explicit off", p, ok)
	}
}

func writeBodyEvidenceFixture(t *testing.T, instruction string) string {
	t.Helper()
	p := func(text, props string) string {
		return `<w:p><w:r><w:rPr><w:sz w:val="24"/>` + props + `</w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	doc := p("1 绪论", `<w:b/>`)
	for i := 0; i < 24; i++ {
		doc += p("这是未直接声明加粗的正常正文示例，用于验证实际格式继承。", "")
	}
	doc += p("正文详细格式要求（用时请删除此注）", `<w:b/>`) + p("三、正文内容", `<w:b/>`) + p(instruction, `<w:b/>`)
	for i := 0; i < 13; i++ {
		doc += p("1. 纸张：A4。边距：上、下均按学校要求设置。", `<w:b/>`)
	}
	doc += p("参考文献", `<w:b/>`)
	path := filepath.Join(t.TempDir(), "template.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + doc + `</w:body></w:document>`})
	return path
}

func TestExtractBodyExcludesInstructionsAndResolvesImplicitOff(t *testing.T) {
	profile, err := Extract(writeBodyEvidenceFixture(t, "1. 字体用宋体小四号。"))
	if err != nil {
		t.Fatal(err)
	}
	body := profile.Styles["body"]
	if body.Bold || !body.BoldSet || body.SampleCount != 24 {
		t.Fatalf("Extract body = %#v, want 24 nonbold resolved examples", body)
	}
	if len(profile.ExcludedSamples) != 16 {
		t.Fatalf("excluded samples = %d, want 16", len(profile.ExcludedSamples))
	}
	for _, source := range body.Sources {
		if source.EffectiveBold == nil || *source.EffectiveBold {
			t.Fatalf("source = %#v, want explicit effective false evidence", source)
		}
	}
}

func TestExtractStopsOnExplicitBodyRequirementConflict(t *testing.T) {
	profile, err := Extract(writeBodyEvidenceFixture(t, "1. 字体用宋体小四号，正文加粗。"))
	if err == nil || profile == nil || len(profile.Conflicts) != 1 || profile.Styles["body"].BoldSet {
		t.Fatalf("Extract conflict = %#v,%v, want conflict error and no executable bold", profile, err)
	}
}

func TestBodySampleDisagreementDoesNotAuthorizeUniformChange(t *testing.T) {
	samples := []StyleRule{{Bold: true, BoldSet: true}, {Bold: true, BoldSet: true}, {Bold: true, BoldSet: true}, {Bold: false, BoldSet: true}}
	got := aggregateStyleRules("body", samples)
	if got.Bold || got.BoldSet {
		t.Fatalf("aggregateStyleRules(body, mixed evidence) = %#v, want unresolved", got)
	}
}

func TestUnresolvedBodySampleCannotBeOutvoted(t *testing.T) {
	got := aggregateStyleRules("body", []StyleRule{
		{BoldSet: true, Bold: false, BoldEvidence: "resolved_run_styles"},
		{BoldSet: false, BoldEvidence: "unresolved_paragraph_style:missing"},
	})
	if got.BoldSet || !strings.HasPrefix(got.BoldEvidence, "unresolved_body_sample:") {
		t.Fatalf("aggregateStyleRules(unresolved sample) = %#v, want no executable bold", got)
	}
}

func TestTableTextCannotBecomeBodyStyleSample(t *testing.T) {
	paras := collectParagraphs(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl><w:tr><w:tc><w:p><w:r><w:t>这是表格里面的一段较长的文字，不能成为正文样本。</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`)
	if len(paras) != 1 || !paras[0].InTable || isBodyStyleCandidate(paras[0]) {
		t.Fatalf("table paragraphs=%#v, want table metadata and no body sample", paras)
	}
}

func TestInlineAbstractBoldResolutionKeepsContentSeparate(t *testing.T) {
	raw := `<w:p><w:r><w:rPr><w:b/></w:rPr><w:t>Abstract:</w:t></w:r><w:r><w:t>Ordinary abstract content.</w:t></w:r></w:p>`
	bold, known, _ := resolveParagraphBold(inlineLabelContent(raw), parseStyleDefinitions(""))
	if bold || !known {
		t.Fatalf("inline abstract content bold=(%t,%t), want (false,true)", bold, known)
	}
	ordinary := strings.Replace(raw, "Abstract:", "强调内容", 1)
	if inlineLabelContent(ordinary) != ordinary {
		t.Fatal("inlineLabelContent removed ordinary emphasis")
	}
}

func TestBoldDefaultsAndHistoricalProperties(t *testing.T) {
	defs := parseStyleDefinitions(`<w:styles><w:docDefaults><w:rPrDefault><w:rPr><w:b/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`)
	raw := `<w:p><w:r><w:t>继承默认加粗</w:t></w:r></w:p>`
	bold, known, _ := resolveParagraphBold(raw, defs)
	if !bold || !known {
		t.Fatalf("default bold=(%t,%t), want (true,true)", bold, known)
	}
	p, ok := readBoldProperties(`<w:rPr><w:rPrChange><w:rPr><w:b/></w:rPr></w:rPrChange></w:rPr>`)
	if !ok || p.b != nil {
		t.Fatalf("historical bold=%#v,%t, want no current declaration", p, ok)
	}
}

func TestInstructionWordsInThesisProseAreNotExcluded(t *testing.T) {
	paras := []paragraph{{Text: "本文研究论文格式要求对文档识别系统的影响，并进行实验。"}, {Text: "纸张：A4 是本实验使用的纸张类型。"}}
	excluded, _ := templateInstructionParagraphs(paras)
	if len(excluded) != 0 {
		t.Fatalf("instruction classification = %v, want no prose excluded", excluded)
	}
}

func TestInstructionPreambleEndsAtActualIntroduction(t *testing.T) {
	paras := []paragraph{{Text: "排版说明"}, {Text: "三、正文内容"}, {Text: "字体用宋体小四号。"}, {Text: "1 绪论"}, {Text: "这是实际论文正文示例，应继续参与正文规则提取。"}}
	excluded, _ := templateInstructionParagraphs(paras)
	if !excluded[0] || !excluded[2] || excluded[3] || excluded[4] {
		t.Fatalf("instruction scope=%v, want only preamble excluded", excluded)
	}
}

func TestInstructionSectionRetainsCaptionExample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "caption-example.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>正文详细格式要求（用时请删除此注）</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>图表要求使用以下编号格式及示例。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>表1.1 统计结果示例</w:t></w:r></w:p>` +
		`</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := profile.Styles["table_caption"]; got.FontSizeHalfPt != "21" {
		t.Fatalf("caption example=%#v, want size21", got)
	}
	if got := profile.Styles["body"]; got.SampleCount != 0 {
		t.Fatalf("body=%#v, want no instruction samples", got)
	}
}

func TestRealHumanitiesTemplateBodyBold(t *testing.T) {
	path := filepath.Join("..", "..", "..", "uploads", "templates", "3a9f23d3-b8b6-4ec8-afd8-de169387fcf0", "template.docx")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("local reported template not available")
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	body := profile.Styles["body"]
	if body.Bold || !body.BoldSet {
		t.Fatalf("real template body = %#v, want resolved nonbold", body)
	}
	for _, source := range body.Sources {
		if strings.Contains(source.Text, "纸张") || strings.Contains(source.Text, "一级标题：") {
			t.Fatalf("instruction leaked into body: %#v", source)
		}
	}
	t.Logf("body samples=%d, excluded=%d, bold evidence=%s", body.SampleCount, len(profile.ExcludedSamples), body.BoldEvidence)
}
