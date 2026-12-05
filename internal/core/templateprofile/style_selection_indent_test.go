package templateprofile

import "testing"

func TestStyleSelectionGuideKeepsIndependentMandatoryIndent(t *testing.T) {
	text := "正文选用模板中的样式所定义的“正文”，每段落首行缩进2字；或者手动设置成每段落首行缩进2字，字体：宋体，字号：小四。"
	p := &Profile{Styles: map[string]StyleRule{"body": {ReviewRequired: true, PropertyEvidence: map[string]PropertyEvidence{
		"FirstLineChars": {State: "conflicting_samples", Source: "incompatible_template_units"},
		"FirstLineTwips": {State: "conflicting_samples", Source: "incompatible_template_units"},
		"WidowControl":   {State: "conflicting_samples", Source: "template_samples"},
	}}}}
	applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
	got, blocked := ExecutableStyle(p.Styles["body"])
	if got.FirstLineChars != "200" || got.FirstLineTwips != "" || len(blocked) != 1 || blocked[0] != "WidowControl" {
		t.Errorf("applyNormativeLayout(%q) = %+v, blocked=%v; want mandatory 200 chars-unit, no twips, widow conflict retained", text, got, blocked)
	}
}

func TestStyleSelectionDoesNotGuessIndentFromOptionalOrOtherSubject(t *testing.T) {
	for _, text := range []string{
		"正文选用模板中的样式所定义的“正文”，每段落首行缩进可采用2字。",
		"正文选用模板中的样式所定义的“正文”，图题首行缩进2字。",
		"正文选用模板中的样式所定义的“正文”；或者手动设置成每段落首行缩进2字。",
	} {
		p := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
		got, _ := ExecutableStyle(p.Styles["body"])
		if got.FirstLineChars != "" || got.FirstLineTwips != "" {
			t.Errorf("applyNormativeLayout(%q) = %+v; want no mandatory body indent", text, got)
		}
	}
}

func TestNormativeFirstIndentZeroAndFractionalCharacters(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"二级标题：小三号黑体，大纲级别2级，首行无缩进，段前1行。", "0"},
		{"正文首行缩进2.5字符。", "250"},
		{"正文首行缩进0.5个字符。", "50"},
		{"正文首行缩进两个字。", "200"},
	} {
		p := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(p, []paragraph{{Text: tc.text}}, nil)
		role := "body"
		if tc.want == "0" {
			role = "heading_2"
		}
		got, blocked := ExecutableStyle(p.Styles[role])
		if got.FirstLineChars != tc.want || got.FirstLineTwips != "" || got.HangingChars != "" || got.HangingTwips != "" || len(blocked) != 0 {
			t.Errorf("applyNormativeLayout(%q) = %+v, blocked=%v; want firstLineChars=%s without hanging or twips", tc.text, got, blocked, tc.want)
		}
	}
}

func TestOutlineContinuationDoesNotAdmitUnrelatedProse(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "二级标题采用小三号黑体，大纲级别2级的示例采用五号宋体，首行缩进2字。"}}, nil)
	got := p.Styles["heading_2"]
	if got.FontEastAsia != "黑体" || got.FontSizeHalfPt != "30" || got.FirstLineChars != "" {
		t.Errorf("applyNormativeLayout(outline example prose) = %+v; want original 黑体30, no inherited indent", got)
	}
}

func TestIndentRangeBlocksSampleInsteadOfKeepingExactIndent(t *testing.T) {
	for _, text := range []string{
		"正文采用小四号宋体，首行缩进1至2字符。",
		"正文采用小四号宋体，首行缩进1.5～2.5个字符。",
		"正文采用小四号宋体，首行缩进一至二字。",
		"正文首行缩进1至2字符采用小四号宋体。",
	} {
		p := &Profile{Styles: map[string]StyleRule{"body": {FirstLineChars: "400", FirstLineTwips: "960"}}}
		applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
		got, blocked := ExecutableStyle(p.Styles["body"])
		if got.FirstLineChars != "" || got.FirstLineTwips != "" || len(blocked) == 0 || got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" {
			t.Errorf("applyNormativeLayout(%q) = %+v, blocked=%v; want range blocked and independent 宋体24 preserved", text, got, blocked)
		}
	}
}

func TestRightIndentRangeDoesNotBlockFirstLineOrFont(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"body": {FirstLineChars: "200", RightChars: "100", RightTwips: "240"}}}
	applyNormativeLayout(p, []paragraph{{Text: "正文右缩进1至2字符采用小四号宋体。"}}, nil)
	got, blocked := ExecutableStyle(p.Styles["body"])
	if got.RightChars != "" || got.RightTwips != "" || len(blocked) == 0 || got.FirstLineChars != "200" || got.FontEastAsia != "宋体" {
		t.Errorf("applyNormativeLayout(right range) = %+v, blocked=%v; want right pair blocked, first-line and font retained", got, blocked)
	}
}
