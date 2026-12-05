package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBodyParagraphAlignmentInstructionRequiresExistingBodySubject(t *testing.T) {
	for _, tc := range []struct{ name, guide, want string }{
		{"body two-end alignment", "正文采用小四号宋体，英文和数字字体为 Times New Roman。段落两端对齐。", "both"},
		{"body left alignment", "正文采用小四号宋体。段落左对齐。", "left"},
		{"body right alignment", "正文采用小四号宋体。段落右对齐。", "right"},
		{"body centered", "正文采用小四号宋体。段落居中。", "center"},
		{"no subject", "段落两端对齐。", "left"},
		{"unknown subject breaks body scope", "正文采用小四号宋体。封面标题采用大号字体。段落两端对齐。", "left"},
		{"different role does not authorize body", "图题采用五号宋体。段落两端对齐。", "left"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "school.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>排版说明</w:t></w:r></w:p><w:p><w:r><w:t>` + tc.guide + `</w:t></w:r></w:p>` +
					`<w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Normal"/><w:jc w:val="left"/></w:pPr><w:r><w:t>Ordinary body text with a deliberately different alignment.</w:t></w:r></w:p></w:body></w:document>`,
				"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			body := profile.Styles["body"]
			if body.Alignment != tc.want {
				t.Errorf("Extract(%s) body alignment = %q, want %q", tc.name, body.Alignment, tc.want)
			}
			positive := strings.HasPrefix(tc.name, "body ")
			evidence := body.PropertyEvidence["Alignment"]
			explicit := evidence.State == "resolved" && strings.HasPrefix(evidence.Source, "explicit_requirement:")
			if explicit != positive {
				t.Errorf("Extract(%s) body alignment evidence = %+v, want explicit=%t", tc.name, evidence, positive)
			}
		})
	}
}
