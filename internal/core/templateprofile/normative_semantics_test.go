package templateprofile

import "testing"

func TestNormativeIndependentFontAndSizeClauses(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文字体为宋体，字号为小四号，行距为1.5倍。"}}, nil)
	s := p.Styles["body"]
	if s.FontEastAsia != "宋体" || s.FontSizeHalfPt != "24" || s.Line != "360" {
		t.Errorf("applyNormativeLayout(independent properties)=%+v, want 宋体24/360", s)
	}
}

func TestNormativeIndentAlignmentAndFormulaScopes(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"heading_3": {RightTwips: "480"}}}
	applyNormativeLayout(p, []paragraph{{Text: "三级标题采用四号黑体，左对齐，右缩进两个字符。"}, {Text: "公式居中编号右对齐。"}}, nil)
	h := p.Styles["heading_3"]
	if h.Alignment != "left" || h.RightChars != "200" || h.RightTwips != "" || p.Styles["formula"].Alignment != "center" || p.Styles["formula_number"].Alignment != "right" {
		t.Errorf("applyNormativeLayout(indent/formula)=%+v, want independent heading left/right200 and formula center/number right", p.Styles)
	}
	applyNormativeLayout(p, []paragraph{{Text: "三级标题右缩进可采用两个字符。"}}, nil)
	r, blocked := ExecutableStyle(p.Styles["heading_3"])
	if r.RightChars != "" || len(blocked) == 0 {
		t.Errorf("applyNormativeLayout(optional right indent)=%+v blocked=%v, want right indent blocked", r, blocked)
	}
}

func TestNormativeRequirementsRespectSubjectAndContinuation(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文采用小四号宋体，行距为1.5倍，首行缩进两个字符，不加粗；图题采用五号宋体，居中。一级标题采用三号黑体，加粗居中。"}}, nil)
	body, caption, heading := p.Styles["body"], p.Styles["figure_caption"], p.Styles["heading_1"]
	if body.FontSizeHalfPt != "24" || body.Alignment != "" || body.Line != "360" || body.FirstLineChars != "200" || !body.BoldSet || body.Bold {
		t.Errorf("applyNormativeLayout(compound subjects) body=%+v, want 24/unaltered alignment/360/200/not bold", body)
	}
	if caption.FontSizeHalfPt != "21" || caption.Alignment != "center" || heading.FontSizeHalfPt != "32" || !heading.Bold || heading.Alignment != "center" {
		t.Errorf("applyNormativeLayout(compound subjects) caption=%+v heading=%+v, want separate 21/center and 32/bold/center", caption, heading)
	}
}

func TestNormativeRequirementsDoNotPromoteOptionalOrNegativeValues(t *testing.T) {
	for _, text := range []string{"正文可采用小四号宋体，1.5倍行距。", "正文采用小四号宋体或五号宋体。", "正文不要求加粗。", "正文无需加粗。", "正文不居中。", "正文不用小四号宋体。", "正文不能采用小四号宋体。", "正文可居中。", "正文禁止加粗并居中。"} {
		t.Run(text, func(t *testing.T) {
			p := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
			rule, blocked := ExecutableStyle(p.Styles["body"])
			if rule.FontSizeHalfPt != "" || rule.BoldSet || rule.Alignment != "" || rule.Line != "" || len(blocked) == 0 {
				t.Errorf("applyNormativeLayout(%q) executable=%+v blocked=%v, want no guessed mandatory value and explicit review", text, rule, blocked)
			}
		})
	}
}

func TestNormativeLegacyBranchesRespectUncertainty(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "不得要求一级标题之间换页。"}, {Text: "凡打印的毕业设计字体为小四号宋体或五号宋体，行距可采用固定值20磅。"}, {Text: "1××（三号黑体，可居中或居左）", InTable: true}}, nil)
	if p.Sections["heading_1"].PageBreakBefore || p.Styles["body"].FontSizeHalfPt != "" || p.Styles["body"].Line != "" || p.Styles["heading_1"].Alignment != "" {
		t.Errorf("applyNormativeLayout(optional legacy branches) styles=%+v sections=%+v, want no forced optional/prohibited values", p.Styles, p.Sections)
	}
}

func TestNormativeFontNamesAreNotTruncated(t *testing.T) {
	for _, text := range []string{"正文采用小四号仿宋_GB2312。", "正文采用仿宋_GB2312小四号。"} {
		p := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
		if p.Styles["body"].FontEastAsia != "仿宋_GB2312" {
			t.Errorf("applyNormativeLayout(%q) font=%q, want 仿宋_GB2312", text, p.Styles["body"].FontEastAsia)
		}
	}
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文英文字体为Arial Narrow。"}}, nil)
	rule, blocked := ExecutableStyle(p.Styles["body"])
	if rule.FontASCII != "" || len(blocked) == 0 {
		t.Errorf("applyNormativeLayout(Arial Narrow) font=%q blocked=%v, want no Arial prefix substitution and review", rule.FontASCII, blocked)
	}
}

func TestNormativeRequirementsKeepPositivePropertiesBesideProhibitions(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文采用小四号宋体，不得加粗，行距为最小值20磅。"}}, nil)
	s := p.Styles["body"]
	if s.FontSizeHalfPt != "24" || s.FontEastAsia != "宋体" || !s.BoldSet || s.Bold || s.Line != "400" || s.LineRule != "atLeast" {
		t.Errorf("applyNormativeLayout(positive beside prohibition)=%+v, want 宋体24/not bold/400 atLeast", s)
	}
}

func TestNormativeLatinRequirementStaysWithinNamedRole(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"body": {FontASCII: "Calibri"}, "figure_caption": {FontASCII: "Arial"}}}
	applyNormativeLayout(p, []paragraph{{Text: "正文采用小四号宋体，英文和数字字体为 Times New Roman。"}}, nil)
	if p.Styles["body"].FontASCII != "Times New Roman" || p.Styles["figure_caption"].FontASCII != "Arial" {
		t.Errorf("applyNormativeLayout(scoped Latin) styles=%+v, want body-only override", p.Styles)
	}
}

func TestNormativeLocalLatinDoesNotBecomeGlobal(t *testing.T) {
	for _, text := range []string{"图题采用五号宋体，英文和数字字体为Arial。", "图内英文和数字字体为Times New Roman。"} {
		p := &Profile{Styles: map[string]StyleRule{"body": {FontASCII: "Calibri"}}}
		applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
		if p.Styles["body"].FontASCII != "Calibri" {
			t.Errorf("applyNormativeLayout(%q) body=%+v, want Calibri preserved", text, p.Styles["body"])
		}
	}
}

func TestNormativeCoordinatedSubjectsShareOnlyTheirOwnProperties(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "图题、表题均采用五号宋体，居中；正文采用小四号宋体。"}}, nil)
	if p.Styles["figure_caption"].Alignment != "center" || p.Styles["table_caption"].FontSizeHalfPt != "21" || p.Styles["body"].Alignment != "" {
		t.Errorf("applyNormativeLayout(coordinated subjects)=%+v, want captions center/21 and no body alignment", p.Styles)
	}
}
