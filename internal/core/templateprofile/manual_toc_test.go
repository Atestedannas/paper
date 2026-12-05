package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestManualTOCPageResultsDoNotSupplyHeadingOrCaptionRules(t *testing.T) {
	p := func(text, font, size string) string {
		return `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="` + font + `"/><w:sz w:val="` + size + `"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	cache := func(text string) string {
		return `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>` + text + `</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:tab/><w:t>1</w:t></w:r></w:p>`
	}
	body := p("目录", "黑体", "32") + cache("第1章 绪论") + cache("1.1.1 常见内容问题") +
		p("图清单", "黑体", "32") + cache("图 1.1 目录中的图题") +
		p("第1章 绪论", "黑体", "32") + p("1.1.1 常见内容问题", "黑体", "26") +
		p("这是真实正文段落，不应与前面目录的页码缓存混淆。", "宋体", "24")
	path := filepath.Join(t.TempDir(), "manual-toc.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := profile.Styles["heading_3"]
	if rule.SampleCount != 1 || rule.FontEastAsia != "黑体" || rule.FontSizeHalfPt != "26" {
		t.Errorf("heading3 font=%q size=%q samples=%d; want only actual heading", rule.FontEastAsia, rule.FontSizeHalfPt, rule.SampleCount)
	}
	if _, found := profile.Styles["figure_caption"]; found {
		t.Error("figure-list cached row became a caption format rule")
	}
	if rule := profile.Styles["toc_entry_3"]; rule.SampleCount != 1 || rule.FontSizeHalfPt != "24" {
		t.Errorf("manual TOC3 sample=%+v", rule)
	}
}

func TestManualTOCPlaceholdersRespectRomanPagesAndActualChapter(t *testing.T) {
	for _, page := range []string{"I", "iv"} {
		t.Run(page, func(t *testing.T) {
			p := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }
			body := p("摘要") + p("这是实际摘要内容，不能从目录追加第二份摘要样本。") + p("目录") + p("摘要 ******** "+page) + p("1 引言..........1") + p("1 “***”显著性标记的解释与比较2025") + p("这是真实研究的正文，不能因首章讨论星号而被丢弃。")
			path := filepath.Join(t.TempDir(), "roman-toc.docx")
			writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"abstract_cn", "abstract_body", "heading_1", "body"} {
				if rule := profile.Styles[key]; rule.SampleCount != 1 {
					t.Errorf("%s samples=%d, want one", key, rule.SampleCount)
				}
			}
		})
	}
}

func TestManualTOCPageProofRequiresVisibleRunTab(t *testing.T) {
	for _, tc := range []struct {
		xml  string
		want bool
	}{
		{`<w:p><w:pPr><w:tabs><w:tab w:val="right" w:pos="8000"/></w:tabs></w:pPr><w:r><w:t>章节1</w:t></w:r></w:p>`, false},
		{`<w:p><w:r><w:t>章节</w:t><w:tab/><w:t>iv</w:t></w:r></w:p>`, true},
		{`<w:p><w:r><w:t>章节</w:t><w:tab/><w:t>1 需要说明</w:t></w:r></w:p>`, false},
	} {
		if got := hasManualTOCPageResult(paragraph{XML: tc.xml}); got != tc.want {
			t.Errorf("visible TOC page(%s)=%t", tc.xml, got)
		}
	}
}
