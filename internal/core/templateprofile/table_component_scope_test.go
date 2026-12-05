package templateprofile

import (
	"slices"
	"strings"
	"testing"
)

const archivedTableComponentFont = "表格一般由表、表题、表注构成。文字中文采用宋体，英文和阿拉伯数字采用Times New Roman体，字号11pt。"

func TestTableComponentFontDefinitionIncludesCaptionWithoutCellSpacing(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: archivedTableComponentFont}, {Text: archivedTableCaptionParagraph}}, nil)
	rule, blocked := ExecutableStyle(profile.Styles["table_caption"])
	if rule.FontEastAsia != "宋体" || rule.FontASCII != "Times New Roman" || rule.FontHAnsi != "Times New Roman" || rule.FontSizeHalfPt != "22" || !rule.Bold || rule.BeforeTwips != "120" || rule.AfterTwips != "0" || len(blocked) != 0 {
		t.Errorf("applyNormativeLayout(table components then caption clause) = %+v blocked:%v, want 宋体/TNR/22/bold/120/0 without blocks", rule, blocked)
	}
	for _, property := range []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontSizeHalfPt"} {
		if got := rule.PropertyEvidence[property].Source; !strings.Contains(got, archivedTableComponentFont) {
			t.Errorf("applyNormativeLayout(table components).%s.Source = %q, want full original paragraph %q", property, got, archivedTableComponentFont)
		}
	}
	for _, role := range []string{"body", "figure_caption", "figure_caption_cn", "figure_caption_en"} {
		if got := profile.Styles[role]; got.FontSizeHalfPt != "" || got.FontEastAsia != "" {
			t.Errorf("applyNormativeLayout(table components).Styles[%q] = %+v, want no unrelated font rule", role, got)
		}
	}
}

func TestTableComponentFontScopeRequiresItsCompleteSameParagraphDefinition(t *testing.T) {
	for _, paragraphs := range [][]paragraph{
		{{Text: "表格一般由表、表注构成。文字中文采用宋体，英文和阿拉伯数字采用Times New Roman体，字号11pt。"}},
		{{Text: "表格一般由表、表题构成。文字中文采用宋体，英文和阿拉伯数字采用Times New Roman体，字号11pt。"}},
		{{Text: "表格一般由表、表题、表注构成。文字说明了本章研究结果。字号11pt。"}},
		{{Text: "表格一般由表、表题、表注构成。图题采用宋体11pt。"}},
		{{Text: "表格一般由表、表题、表注构成。表单元格中的文字采用宋体，字号11pt。"}},
		{{Text: "表格一般由表、表题、表注构成。"}, {Text: "文字中文采用宋体，英文和阿拉伯数字采用Times New Roman体，字号11pt。"}},
		{{Text: "表格一般由表、表题、表注构成。文字中文采用宋体，表内文字字号11pt。"}},
		{{Text: "表格一般由表、表题、表注构成。文字中文采用宋体，段前3磅，段后3磅，字号11pt。"}},
	} {
		profile := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(profile, paragraphs, nil)
		rule, _ := ExecutableStyle(profile.Styles["table_caption"])
		if rule.FontSizeHalfPt != "" || rule.BeforeTwips != "" || rule.AfterTwips != "" {
			t.Errorf("applyNormativeLayout(%+v).table_caption = %+v, want no inferred size or cell spacing", paragraphs, rule)
		}
	}
}

func TestTableComponentFontScopeRetainsOptionalAndConflictingSizes(t *testing.T) {
	for _, instruction := range []string{
		strings.Replace(archivedTableComponentFont, "字号11pt", "字号可采用11pt", 1),
		strings.Replace(archivedTableComponentFont, "字号11pt", "字号11至12pt", 1),
	} {
		profile := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(profile, []paragraph{{Text: instruction}}, nil)
		rule, blocked := ExecutableStyle(profile.Styles["table_caption"])
		if rule.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
			t.Errorf("applyNormativeLayout(%q).table_caption = %+v blocked:%v, want size blocked", instruction, rule, blocked)
		}
	}
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: archivedTableComponentFont}, {Text: strings.Replace(archivedTableComponentFont, "11pt", "12pt", 1)}}, nil)
	rule, blocked := ExecutableStyle(profile.Styles["table_caption"])
	if rule.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
		t.Errorf("applyNormativeLayout(conflicting component font sizes) = %+v blocked:%v, want size blocked", rule, blocked)
	}
}
