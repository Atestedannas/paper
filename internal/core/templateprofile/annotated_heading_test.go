package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestAnnotatedTemplateHeadingsKeepAbstractAndBodySamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "annotated-template.docx")
	paragraph := func(text, props string) string {
		return `<w:p><w:pPr>` + props + `</w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := paragraph("中文摘要（是对论文中心思想的概括，需要对论文的主要内容进行介绍）", "") +
		paragraph("这是模板中真实的中文摘要正文样例。", `<w:spacing w:line="400" w:lineRule="exact"/>`) +
		paragraph("Abstract", "") + paragraph("This is the English abstract sample.", "") +
		paragraph("引言（主要包括四个部分）", "") +
		paragraph("这是模板中真实的正文样例，不能作为英文摘要样例。", `<w:spacing w:line="440" w:lineRule="exact"/>`)
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document><w:body>` + body + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := profile.Styles["abstract_body"].Line; got != "400" {
		t.Errorf("Extract(annotated abstract).Line=%q, want 400 without later English reset", got)
	}
	if got := profile.Styles["body"].Line; got != "440" {
		t.Errorf("Extract(annotated introduction).body.Line=%q, want 440", got)
	}
}

func TestTemplateHeadingNotesDoNotStripResearchText(t *testing.T) {
	for _, text := range []string{"中文摘要方法的研究", "目录结构研究", "引言（模型的历史背景）", "正文中的中文摘要（需要修改）", "引言（注意力机制的发展背景）", "引言（需要层次理论）", "目录（注意力网络的层次结构）"} {
		if got := templateHeadingText(text); got != text {
			t.Errorf("templateHeadingText(%q)=%q, want original research text", text, got)
		}
	}
	if got := classifyParagraph("目 录（注意只有一级标题和二级标题，不能出现三级标题）"); got != "toc_title" {
		t.Errorf("classifyParagraph(annotated TOC)=%s, want toc_title", got)
	}
}
