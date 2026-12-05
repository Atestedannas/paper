package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTeachingHeadingsAndTextboxNotesDoNotSupplyBodyRules(t *testing.T) {
	p := func(text, font, size string) string {
		return `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="` + font + `"/><w:sz w:val="` + size + `"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	note := `<w:r><w:drawing><w:txbxContent>` + p("首行缩进2字符", "黑体", "36") + `</w:txbxContent></w:drawing></w:r>`
	body := p("摘要", "黑体", "30") + p("这是摘要的实际内容，用于保持样例边界。", "宋体", "24") +
		p("目录（黑体小3，居中）", "黑体", "30") + p("一、 引言..........1", "黑体", "30") +
		p("（三） ****************.. 3", "宋体", "20") +
		p("一级标题（黑体小3，顶格）", "黑体", "30") + p("1.三级标题1（黑体小4，缩进两格）", "黑体", "24") +
		`<w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:firstLineChars="200"/></w:pPr>` + note +
		`<w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>正文内容是真实示例句子，不能因为旁边的文本框注释而被排除。</w:t></w:r></w:p>` +
		p("参考文献（黑体小3，居中）", "黑体", "30") + p("[1] 作者.参考文献条目[J].", "宋体", "21") +
		p("致谢（黑体小3，居中）", "黑体", "30") + p("致谢内容也不应进入正文规则的样本池。", "宋体", "36")
	path := filepath.Join(t.TempDir(), "sample-boundaries.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := profile.Styles["body"]
	if rule.SampleCount != 1 || rule.FontEastAsia != "宋体" || rule.FontSizeHalfPt != "24" || rule.FirstLineChars != "200" {
		t.Fatalf("body samples=%d font=%q size=%q indent=%q; want only the actual body paragraph", rule.SampleCount, rule.FontEastAsia, rule.FontSizeHalfPt, rule.FirstLineChars)
	}
	for _, source := range rule.Sources {
		if !strings.HasPrefix(source.Text, "正文内容") {
			t.Errorf("non-body sample %q", source.Text)
		}
	}
	if rule := profile.Styles["heading_3"]; rule.SampleCount != 1 || rule.FontEastAsia != "黑体" || rule.FontSizeHalfPt != "24" {
		t.Errorf("explicit third-level sample not recovered: %+v", rule)
	}
	for _, key := range []string{"toc_title", "references_title", "acknowledgements_title"} {
		if _, found := profile.Styles[key]; !found {
			t.Errorf("missing annotated section boundary %s", key)
		}
	}
}

func TestVisibleBodyTextRemainsASampleBesideShapes(t *testing.T) {
	for _, kind := range []string{"drawing", "pict"} {
		t.Run(kind, func(t *testing.T) {
			doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:` + kind + `><w:txbxContent><w:p><w:r><w:t>字号说明</w:t></w:r></w:p></w:txbxContent></w:` + kind + `></w:r><w:r><w:t>这是一段实际正文，旁边文本框只是格式说明。</w:t></w:r></w:p></w:body></w:document>`
			paras := collectParagraphs(doc)
			if len(paras) != 1 || !isBodyStyleCandidate(paras[0]) || paras[0].InstructionText != "字号说明" {
				t.Fatalf("textbox body sample=%+v, want one body with separate note", paras)
			}
		})
	}
	image := paragraph{Text: "这是一段带有实际图像的正文内容，段落里的可见文字仍有明确格式。", XML: `<w:p><w:r><w:drawing><a:blip r:embed="image"/></w:drawing></w:r></w:p>`}
	if !isBodyStyleCandidate(image) {
		t.Error("visible prose was rejected only because an inline drawing shares its paragraph")
	}
	image.Text = ""
	if isBodyStyleCandidate(image) {
		t.Error("image-only paragraph became a body style sample")
	}
}

func TestExplicitTemplateLevelLabelsDoNotRewriteResearchHeadings(t *testing.T) {
	for _, text := range []string{"三级标题的自动识别研究", "1.三级标题的自动识别研究", "一级标题（模型的历史背景）"} {
		if got := templateSampleHeadingLevel(text); got != 0 {
			t.Errorf("%q inferred teaching level %d", text, got)
		}
	}
}

func TestParseRejectsProfileWithOldSampleSelection(t *testing.T) {
	for _, version := range []string{"template-profile-v10", "template-profile-v11", "template-profile-v12", "template-profile-v13", "template-profile-v14", "template-profile-v18", "template-profile-v19", "template-profile-v20", "template-profile-v21", "template-profile-v22", "template-profile-v23", "template-profile-v24"} {
		if _, err := Parse(`{"version":"` + version + `","styles":{},"sections":{"abstract_en":{"blank_paragraphs_before":16}}}`); err == nil {
			t.Errorf("Parse(%s) accepted old sample/padding evidence, want rejection", version)
		}
	}
}
