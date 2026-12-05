package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

const namedBodyFontNote = "中文字体为小四号宋体，英文及数字字体为小四号Times New Roman，当中文字体为黑体时，适配的西文字体为Arial（或Helvetica），正文行距为1.5倍，段落首行缩进2字符。"

func namedBodyNoteFixture(t *testing.T, heading, note string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "body-font-note.docx")
	paragraph := func(line, font, size, text string) string {
		return `<w:p><w:pPr><w:spacing w:line="` + line + `" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="` + font + `" w:ascii="Calibri"/><w:sz w:val="` + size + `"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := paragraph("240", "黑体", "32", "第1章 绪论") + paragraph("240", "宋体", "20", "这是第一个可见正文样例，需要从明确说明中确定正确的排版要求。") +
		paragraph("480", "宋体", "28", "这是第二个可见正文样例，其行距与第一个样例不同。") + paragraph("240", "黑体", "44", heading) + paragraph("240", "黑体", "44", note)
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
	return path
}

func TestExtractExplicitBodyFontNoteWithoutPlaceholders(t *testing.T) {
	path := namedBodyNoteFixture(t, "字体设置", namedBodyFontNote)
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	rule, blocked := ExecutableStyle(profile.Styles["body"])
	if rule.FontEastAsia != "宋体" || rule.FontASCII != "Times New Roman" || rule.FontHAnsi != "Times New Roman" || rule.FontSizeHalfPt != "24" || rule.Line != "360" || rule.LineRule != "auto" || rule.FirstLineChars != "200" || rule.FirstLineTwips != "" {
		t.Errorf("Extract(named body note) = fonts:%q/%q/%q size:%q line:%q/%q indent:%q/%q blocked:%v, want 宋体/TNR/TNR/24, line360auto, indent200chars without twips", rule.FontEastAsia, rule.FontASCII, rule.FontHAnsi, rule.FontSizeHalfPt, rule.Line, rule.LineRule, rule.FirstLineChars, rule.FirstLineTwips, blocked)
	}
	if source := rule.PropertyEvidence["Line"].Source; !strings.Contains(source, "正文行距为1.5倍") {
		t.Errorf("Extract(named body note) line source=%q, want actual requirement", source)
	}
	if rule.FontASCII == "Arial" || profile.Styles["heading_1"].FontSizeHalfPt == "24" {
		t.Error("body note applied conditional Arial or changed chapter typography")
	}
}

func TestBodyFontNoteRequiresLocalSettingsHeading(t *testing.T) {
	for _, heading := range []string{"字体设置实验", "实验结果", "字体设置示例"} {
		profile, err := Extract(namedBodyNoteFixture(t, heading, namedBodyFontNote))
		if err != nil {
			t.Fatal(err)
		}
		rule, _ := ExecutableStyle(profile.Styles["body"])
		if strings.HasPrefix(rule.PropertyEvidence["Line"].Source, "explicit_requirement:") {
			t.Errorf("Extract(%q) promoted body note outside confirmed font settings", heading)
		}
	}
}
