package templateprofile

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const archivedChineseFigureInstruction = "图题置于图的下方。若有英文图题，另起一行置于中文图题下方。中文图题采用宋体（英文采用Times New Roman体）11pt，加粗，居中书写，单倍行距，段前6磅，段后0磅，图序与图名之间空一个汉字符，图名末尾不可加标点。"

func TestChineseCaptionInstructionKeepsLanguageAndObjectScope(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{
		{Text: "图内文字采用宋体9~10.5pt。"},
		{Text: archivedChineseFigureInstruction},
		{Text: "关于图注。图注采用宋体11pt，单倍行距，段前6磅，段后0磅。"},
		{Text: "表单元格中的文字，单倍行距，段前3磅，段后3磅。"},
	}, nil)
	assertChineseFigureInstruction(t, profile)
	for _, key := range []string{"body", "table_caption", "figure_caption_en"} {
		if rule := profile.Styles[key]; rule.FontSizeHalfPt != "" || rule.BeforeTwips != "" || rule.BoldSet {
			t.Errorf("applyNormativeLayout(scoped Chinese caption) %s = %+v, want no inferred requirement", key, rule)
		}
	}
	if rule := profile.Styles["figure_caption"]; rule.FontSizeHalfPt != "" || rule.BoldSet {
		t.Errorf("applyNormativeLayout(Chinese-only instruction) generic = %+v, want placement evidence only", rule)
	}
}

func assertChineseFigureInstruction(t *testing.T, profile *Profile) {
	t.Helper()
	rule, blocked := ExecutableStyle(profile.Styles["figure_caption_cn"])
	if rule.FontEastAsia != "宋体" || rule.FontASCII != "Times New Roman" || rule.FontHAnsi != "Times New Roman" || rule.FontSizeHalfPt != "22" || !rule.BoldSet || !rule.Bold || rule.Alignment != "center" || rule.Line != "240" || rule.LineRule != "auto" || rule.BeforeTwips != "120" || rule.AfterTwips != "0" || len(blocked) != 0 {
		t.Errorf("Chinese caption instruction = font:%q/%q/%q size:%q bold:%v/%v align:%q line:%q/%q spacing:%q/%q blocked:%v, want 宋体/TNR/TNR/22/bold/center/240auto/120/0 with no blocks", rule.FontEastAsia, rule.FontASCII, rule.FontHAnsi, rule.FontSizeHalfPt, rule.Bold, rule.BoldSet, rule.Alignment, rule.Line, rule.LineRule, rule.BeforeTwips, rule.AfterTwips, blocked)
	}
	if profile.RulePack.FigureCaptionPosition != "below" || profile.Styles["figure_caption"].PropertyEvidence["CaptionPosition"].Source == "" {
		t.Errorf("Chinese caption instruction placement = %q/%+v, want below with evidence", profile.RulePack.FigureCaptionPosition, profile.Styles["figure_caption"].PropertyEvidence)
	}
	if !strings.Contains(rule.PropertyEvidence["FontSizeHalfPt"].Source, "11pt") {
		t.Errorf("Chinese caption size source = %q, want original 11pt wording", rule.PropertyEvidence["FontSizeHalfPt"].Source)
	}
}

func TestCaptionPointSizesAreExactAndNotParagraphSpacing(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"中文图题采用宋体11.5pt。", "23"},
		{"中文图题采用宋体10.500磅。", "21"},
		{"中文图题采用11磅宋体。", "22"},
		{"中文图题字号为10.5磅。", "21"},
		{"中文图题采用宋体，段前6磅。", ""},
		{"中文图题采用1.5倍行距且段前6磅。", ""},
		{"中文图题采用20磅行距。", ""},
		{"中文图题采用宋体11行距固定20磅。", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: tc.text}}, nil)
			if got := profile.Styles["figure_caption_cn"].FontSizeHalfPt; got != tc.want {
				t.Errorf("applyNormativeLayout(%q) size = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

func TestCaptionPointSizesDoNotPromoteAmbiguity(t *testing.T) {
	for _, text := range []string{
		"中文图题采用宋体11.25pt。", "中文图题采用宋体11.00000000000000001pt。", "中文图题采用宋体11至12pt。", "中文图题采用宋体11pt或12pt。",
		"中文图题可采用宋体11pt。", "中文图题不应采用宋体11pt。", "中文图题采用宋体11pt和12pt。",
	} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			rule, blocked := ExecutableStyle(profile.Styles["figure_caption_cn"])
			if rule.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
				t.Errorf("applyNormativeLayout(%q) size = %q blocked:%v, want unresolved size", text, rule.FontSizeHalfPt, blocked)
			}
		})
	}
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "中文图题采用宋体11pt。"}, {Text: "中文图题采用宋体12pt。"}}, nil)
	if rule, blocked := ExecutableStyle(profile.Styles["figure_caption_cn"]); rule.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
		t.Errorf("applyNormativeLayout(conflicting caption sizes) = %+v blocked:%v, want size blocked", rule, blocked)
	}
	for _, bounded := range []string{"中文图题采用不小于12pt。", "中文图题采用至少12pt。", "中文图题采用宋体不小于12pt。", "中文图题采用12pt以上。"} {
		profile := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(profile, []paragraph{{Text: "中文图题采用宋体11pt。"}, {Text: bounded}}, nil)
		if rule, blocked := ExecutableStyle(profile.Styles["figure_caption_cn"]); rule.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
			t.Errorf("applyNormativeLayout(11pt then %q) = size:%q blocked:%v, want no retained exact size", bounded, rule.FontSizeHalfPt, blocked)
		}
	}
}

func TestCaptionSingleSpacingDoesNotReadNearbyPointMeasurements(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "中文图题采用宋体，段前6磅，段后0磅，行距固定值22磅。"}}, nil)
	rule := profile.Styles["figure_caption_cn"]
	if rule.FontSizeHalfPt != "" || rule.BeforeTwips != "120" || rule.AfterTwips != "0" || rule.Line != "440" {
		t.Errorf("applyNormativeLayout(caption gaps and line) = %+v, want no inferred font size and before120/after0/line440", rule)
	}
	for _, text := range []string{"图题置于图的下方。", "表题置于表的上方。"} {
		for _, marker := range []string{"可", "不得", "不应"} {
			profile := &Profile{Styles: map[string]StyleRule{}}
			optional := strings.Replace(text, "置于", marker+"置于", 1)
			applyNormativeLayout(profile, []paragraph{{Text: optional}}, nil)
			if profile.RulePack.FigureCaptionPosition != "" || profile.RulePack.TableCaptionPosition != "" {
				t.Errorf("applyNormativeLayout(%q) position = %+v, want no exact placement", optional, profile.RulePack)
			}
		}
	}
}

func TestCaptionLanguageStyleKeepsCommonRequirementsAndSpecificBlocks(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "图题采用五号宋体，居中，段前6磅。中文图题采用宋体11pt。英文图题字号可采用12pt。"}}, nil)
	common := profile.Styles["figure_caption"]
	cn := CaptionLanguageStyle(common, profile.Styles["figure_caption_cn"], "figure_caption_cn")
	if cn.FontSizeHalfPt != "22" || cn.Alignment != "center" || cn.BeforeTwips != "120" || cn.PropertyEvidence["Alignment"].Source != common.PropertyEvidence["Alignment"].Source {
		t.Errorf("CaptionLanguageStyle(common, cn) = %+v, want specific22/common center120 with original evidence", cn)
	}
	en, blocked := ExecutableStyle(CaptionLanguageStyle(common, profile.Styles["figure_caption_en"], "figure_caption_en"))
	if en.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") || en.Alignment != "center" {
		t.Errorf("CaptionLanguageStyle(common, optional en size) = %+v blocked:%v, want size blocked and common center", en, blocked)
	}
	sample := StyleRule{FontSizeHalfPt: "40", PropertyEvidence: map[string]PropertyEvidence{"FontSizeHalfPt": {State: "resolved", Value: "40", Source: "document_defaults"}}}
	if got := CaptionLanguageStyle(sample, StyleRule{}, "figure_caption_cn"); got.FontSizeHalfPt != "" {
		t.Errorf("CaptionLanguageStyle(default font sample) size = %q, want no inferred value", got.FontSizeHalfPt)
	}
	common.BeforeLines = "50"
	common.PropertyEvidence["BeforeLines"] = PropertyEvidence{State: "resolved", Value: "50", Source: "explicit_requirement: 图题段前0.5行"}
	specific := StyleRule{BeforeTwips: "120", PropertyEvidence: map[string]PropertyEvidence{"BeforeTwips": {State: "resolved", Value: "120", Source: "explicit_requirement: 中文图题段前6磅"}}}
	if got := CaptionLanguageStyle(common, specific, "figure_caption_cn"); got.BeforeLines != "" || got.BeforeTwips != "120" {
		t.Errorf("CaptionLanguageStyle(specific point gap, common line gap) = %+v, want only specific120twips", got)
	}
}

func TestExtractArchivedChineseCaptionRequirements(t *testing.T) {
	path := os.Getenv("PAPER_USTC_CAPTION_TEMPLATE")
	if path == "" {
		t.Skip("set PAPER_USTC_CAPTION_TEMPLATE to the archived source DOCX")
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(%q) error = %v, want nil", path, err)
	}
	assertChineseFigureInstruction(t, profile)
}
