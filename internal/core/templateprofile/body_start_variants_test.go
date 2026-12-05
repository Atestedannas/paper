package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBodyStartVariantsDoNotLoseTemplateBody(t *testing.T) {
	for _, title := range []string{"引言", "绪论", "前言", "Introduction", "1. 研究背景", "1． 研究背景", "1、 研究背景"} {
		t.Run(title, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "template.docx")
			writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>目录</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:r><w:t>引言1</w:t></w:r></w:p>` +
				`<w:p><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>` + title + `</w:t></w:r></w:p>` +
				`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>` + strings.Repeat("正文文字", 12) + `</w:t></w:r></w:p>` +
				`<w:p><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>2. 研究方法</w:t></w:r></w:p>` +
				`</w:body></w:document>`, "word/styles.xml": `<w:styles><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/><w:rPr><w:sz w:val="20"/></w:rPr></w:style></w:styles>`})
			p, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			if body := p.Styles["body"]; body.FontSizeHalfPt != "24" || body.FontEastAsia != "宋体" || body.SampleCount != 1 {
				t.Errorf("Extract(start=%q) body=%+v, want one Song/24 sample", title, body)
			}
			if heading := p.Styles["heading_1"]; heading.FontSizeHalfPt != "32" || heading.SampleCount != 2 {
				t.Errorf("Extract(start=%q) heading=%+v, want two size32 samples without TOC", title, heading)
			}
		})
	}
}

func TestBodyStartVariantsRejectProseAndTOC(t *testing.T) {
	for _, text := range []string{"引言1", "引言……1", "引言是论文的开头部分。", "1.2 研究背景", "1. 研究发现，结果如下。", "1. 5 kg", "1. kg 试剂"} {
		if IsBodyStartParagraph(text) {
			t.Errorf("IsBodyStartParagraph(%q)=true, want false", text)
		}
	}
}
