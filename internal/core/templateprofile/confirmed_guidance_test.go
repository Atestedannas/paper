package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractConfirmedChineseInstructionContinuations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chinese-guide.docx")
	var body strings.Builder
	for _, text := range []string{"排版说明", "三、正文内容", "正文采用宋体小四号。", "行距固定值20磅。", "首行缩进两个字符。", "1 绪论"} {
		body.WriteString(`<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`)
	}
	body.WriteString(`<w:p><w:pPr><w:spacing w:line="240" w:lineRule="auto"/><w:ind w:firstLineChars="0"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>这是实际的正文样例，说明段落的行距和缩进要求不应被遗漏。</w:t></w:r></w:p>`)
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["body"]
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.Line != "400" || got.LineRule != "exact" || got.FirstLineChars != "200" {
		t.Errorf("Extract(confirmed Chinese guide) = font:%q size:%q line:%q/%q firstLineChars:%q, want 宋体/24/400/exact/200", got.FontEastAsia, got.FontSizeHalfPt, got.Line, got.LineRule, got.FirstLineChars)
	}
}

func TestConfirmedInstructionGuidanceStopsAtActualBody(t *testing.T) {
	paras := []paragraph{{Text: "排版说明"}, {Text: "三、正文内容"}, {Text: "正文采用宋体小四号。"}, {Text: "行距固定值20磅。"}, {Text: "1 绪论"}, {Text: "正文采用黑体小三号，2倍行距。"}}
	got := confirmedInstructionGuidance(paras)
	var joined strings.Builder
	for _, p := range got {
		joined.WriteString(p.Text)
	}
	if !strings.Contains(joined.String(), "正文：行距固定值20磅。") || strings.Contains(joined.String(), "黑体") {
		t.Errorf("confirmedInstructionGuidance(guide then thesis) = %q, want scoped body continuation without thesis prose", joined.String())
	}
	if got := confirmedInstructionGuidance(paras[4:]); len(got) != 0 {
		t.Errorf("confirmedInstructionGuidance(thesis without guide heading) = %v, want no guidance", got)
	}
}

func TestConfirmedInstructionGuidanceDoesNotInheritBodyAcrossOtherRoles(t *testing.T) {
	for _, boundary := range []string{"图题采用五号宋体。", "四、注释", "脚注格式"} {
		t.Run(boundary, func(t *testing.T) {
			paras := []paragraph{{Text: "排版说明"}, {Text: "三、正文内容"}, {Text: "正文采用宋体小四号。"}, {Text: boundary}, {Text: "行距固定值18磅。"}}
			for _, p := range confirmedInstructionGuidance(paras) {
				if p.Text == "正文：行距固定值18磅。" {
					t.Errorf("confirmedInstructionGuidance(boundary=%q) = body continuation %q, want no body scope inherited across another role", boundary, p.Text)
				}
			}
		})
	}
}

func TestOptionalBodyBoldDoesNotBecomeMandatory(t *testing.T) {
	for _, text := range []string{"正文字体用宋体小四号，可加粗。", "正文字体用宋体小四号，建议加粗。", "正文字体用宋体小四号，加粗或不加粗。"} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{"body": {FontSizeHalfPt: "24", BoldSet: true}}}
			applyBodyRequirements(profile, []string{text})
			got := profile.Styles["body"]
			if got.Bold || !got.BoldSet || got.FontEastAsia != "宋体" {
				t.Errorf("applyBodyRequirements(%q) = bold:%t/%t font:%q, want unchanged false/true and confirmed 宋体", text, got.Bold, got.BoldSet, got.FontEastAsia)
			}
		})
	}
}

func TestBodyRequirementsDoNotReadFootnotePropertiesAsBody(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{"body": {FontSizeHalfPt: "24", BoldSet: true}}}
	text := "正文字体用宋体小四号，脚注字体用宋体小五号，行距固定值12磅。"
	applyBodyRequirements(profile, []string{text})
	got := profile.Styles["body"]
	if got.FontSizeHalfPt != "24" || got.Line != "" || len(profile.Conflicts) != 0 {
		t.Errorf("applyBodyRequirements(%q) = size:%q line:%q conflicts:%v, want size24/no body line/no conflicts", text, got.FontSizeHalfPt, got.Line, profile.Conflicts)
	}
}
