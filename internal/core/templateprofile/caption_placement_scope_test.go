package templateprofile

import (
	"slices"
	"testing"
)

const archivedTableCaptionParagraph = "表单元格中的文字，单倍行距，段前3磅，段后3磅。表序与表名合称表题，表序与表名之间空一个汉字符，表名末尾不可加标点。例如：“表2.1  实验方式”，“表2.1”是表序，是“第二章第1个表”的序号，依次类推。表题置于表的上方，加粗，居中书写，单倍行距，段前6磅，段后0磅。若有英文表题，另起一行置于中文表题下方。"

func TestCaptionPlacementClauseEstablishesFormattingScope(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: archivedTableCaptionParagraph}}, nil)
	rule, blocked := ExecutableStyle(profile.Styles["table_caption"])
	if !rule.BoldSet || !rule.Bold || rule.Alignment != "center" || rule.Line != "240" || rule.LineRule != "auto" || rule.BeforeTwips != "120" || rule.AfterTwips != "0" || len(blocked) != 0 {
		t.Errorf("applyNormativeLayout(archived table-caption paragraph) = %+v blocked:%v, want bold/center/240auto/before120/after0 without blocks", rule, blocked)
	}
	if rule.FontSizeHalfPt != "" || rule.FontEastAsia != "" {
		t.Errorf("applyNormativeLayout(archived table-caption paragraph) font = %q/%q, want no inferred size/font", rule.FontSizeHalfPt, rule.FontEastAsia)
	}
	for _, role := range []string{"body", "figure_caption", "figure_caption_cn", "figure_caption_en"} {
		if got := profile.Styles[role]; got.BoldSet || got.Line != "" || got.BeforeTwips != "" {
			t.Errorf("applyNormativeLayout(archived table-caption paragraph).Styles[%q] = %+v, want no unrelated format", role, got)
		}
	}
}

func TestCaptionPlacementContinuationHonorsUncertaintyAndSubjectBoundaries(t *testing.T) {
	for _, text := range []string{
		"表题可置于表的上方，加粗，单倍行距，段前6磅。",
		"表题不得置于表的上方，加粗，单倍行距，段前6磅。",
		"若有表题，置于表的上方，加粗，单倍行距，段前6磅。",
		"表题置于表的上方时，加粗，单倍行距，段前6磅。",
		"表题置于图的上方，加粗，单倍行距，段前6磅。",
		"表题置于表的上方。表单元格中的文字，加粗，单倍行距，段前3磅。",
		"表题置于表的上方。表注采用宋体，加粗，单倍行距，段前3磅。",
		"正文置于表的上方，加粗，单倍行距，段前6磅。",
	} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			for _, role := range []string{"table_caption", "body"} {
				rule, _ := ExecutableStyle(profile.Styles[role])
				if rule.BoldSet || rule.Line != "" || rule.BeforeTwips != "" {
					t.Errorf("applyNormativeLayout(%q).Styles[%q] = %+v, want no executable continuation format", text, role, rule)
				}
			}
		})
	}
}

func TestCaptionPlacementContinuationKeepsExplicitConflicts(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "表题置于表的上方，加粗。"}, {Text: "表题不加粗。"}}, nil)
	rule, blocked := ExecutableStyle(profile.Styles["table_caption"])
	if rule.BoldSet || !slices.Contains(blocked, "Bold") {
		t.Errorf("applyNormativeLayout(conflicting caption bold) = %+v blocked:%v, want Bold blocked", rule, blocked)
	}
}
