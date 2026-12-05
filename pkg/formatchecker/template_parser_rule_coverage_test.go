package formatchecker

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTemplateParserClassifiesExtendedRuleCategories(t *testing.T) {
	parser := NewTemplateParser()
	cases := []struct {
		style string
		text  string
		want  string
	}{
		{"Heading 5", "1.1.1.1.1 标题", "heading5"},
		{"TOC 4", "1.1.1.1 标题 9", "toc4"},
		{"", "图1.1 示例", "figure_caption"},
		{"", "表2-3 示例", "table_caption"},
		{"", "注：数据来源", "table_note"},
		{"", "致谢", "acknowledgements_title"},
		{"", "附录 A", "appendix_title"},
	}
	for _, tc := range cases {
		if got := parser.classifyParagraphCategory(tc.style, tc.text, 10, 100, nil); got != tc.want {
			t.Fatalf("classify(%q, %q) = %q, want %q", tc.style, tc.text, got, tc.want)
		}
	}
}

func TestTemplateParserKeepsSectionContentAndKeywordContent(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	for _, text := range []string{
		"摘要", "这是中文摘要正文，内容足够长，用于验证标题后的段落仍归入摘要正文。",
		"关键词：格式；解析", "致谢", "这是致谢正文，内容足够长，用于验证状态不会丢失。",
		"附录 A", "这是附录正文，内容足够长，用于验证附录正文规则。",
	} {
		doc.AddParagraph().AddRun().AddText(text)
	}

	classified := NewTemplateParser().classifyParagraphs(doc.Paragraphs(), nil, nil)
	for _, key := range []string{"abstract", "keywords_content", "acknowledgements", "appendix"} {
		if len(classified[key]) == 0 {
			t.Fatalf("missing classified category %q: %#v", key, classified)
		}
	}
}

func TestSectionFormatRulesReplaceMisclassifiedSample(t *testing.T) {
	rules := map[string]interface{}{
		"abstract": map[string]interface{}{
			"content": map[string]interface{}{"font_name": "黑体", "color": "#FF0000"},
		},
	}
	applySectionFormatRules(rules, templateprofile.SectionFormatMap{
		"abstract_body": {FontASCII: "宋体", FontSizeHalfPt: "24"},
	})
	content := rules["abstract"].(map[string]interface{})["content"].(map[string]interface{})
	if content["font_name"] != "宋体" || content["font_size_pt"] != float64(12) {
		t.Fatalf("abstract content = %#v", content)
	}
	if _, exists := content["color"]; exists {
		t.Fatalf("misclassified color survived section override: %#v", content)
	}
}

func TestTemplateParserExtractsPackageOnlyRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "template.docx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	part, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body>
<w:p><w:pPr><w:sectPr><w:pgNumType w:fmt="lowerRoman"/></w:sectPr></w:pPr></w:p>
<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:drawing/></w:r></w:p>
<w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr></w:r><m:oMath><m:r><m:t>x=1</m:t></m:r></m:oMath></w:p>
<w:sectPr><w:pgNumType w:fmt="decimal"/></w:sectPr></w:body></w:document>`))
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	rules := map[string]interface{}{}
	NewTemplateParser().extractPackageStructuralRules(path, nil, rules)
	pageNumber := rules["page_number"].(map[string]interface{})
	if pageNumber["front_format"] != "lowerroman" || pageNumber["body_format"] != "decimal" {
		t.Fatalf("page number formats = %#v", pageNumber)
	}
	figures := rules["figures"].(map[string]interface{})
	if figures["image"].(map[string]interface{})["alignment"] != "center" {
		t.Fatalf("image rules = %#v", figures)
	}
	formula := rules["formula"].(map[string]interface{})
	if formula["font_name"] != "宋体" || formula["font_name_latin"] != "Times New Roman" || formula["font_size_pt"] != float64(12) {
		t.Fatalf("formula rules = %#v", formula)
	}
}
