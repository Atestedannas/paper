package templateprofile

import "testing"

func TestExplicitGuidanceVariantsKeepSourceValues(t *testing.T) {
	for _, tc := range []struct{ text, role, font, size, line, lineRule, indent string }{
		{"正文采用宋体小四号，行距固定值20磅，首行缩进两个字符。", "body", "宋体", "24", "400", "exact", "200"},
		{"中文摘要正文使用小三号仿宋，2倍行距，首行缩进3字。", "abstract_body", "仿宋", "30", "480", "auto", "300"},
		{"表题：五号宋体，居中。", "table_caption", "宋体", "21", "", "", ""},
		{"参考文献正文应采用五号宋体，固定行距18磅。", "references", "宋体", "21", "360", "exact", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			p := &Profile{Styles: map[string]StyleRule{tc.role: {FontEastAsia: "旧字体", FontSizeHalfPt: "40"}}}
			applyNormativeLayout(p, []paragraph{{Text: tc.text}}, nil)
			got := p.Styles[tc.role]
			if got.FontEastAsia != tc.font || got.FontSizeHalfPt != tc.size || got.Line != tc.line || got.LineRule != tc.lineRule || got.FirstLineChars != tc.indent {
				t.Errorf("applyNormativeLayout(%q) = font:%q size:%q line:%q/%q indent:%q, want %q/%q/%q/%q/%q", tc.text, got.FontEastAsia, got.FontSizeHalfPt, got.Line, got.LineRule, got.FirstLineChars, tc.font, tc.size, tc.line, tc.lineRule, tc.indent)
			}
		})
	}
}

func TestExplicitGuidanceDoesNotInterpretResearchProse(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文研究宋体小四号与黑体的阅读效果。"}, {Text: "例如正文采用小四号宋体。"}}, nil)
	if len(p.Styles) != 0 {
		t.Errorf("applyNormativeLayout(research prose) = %#v, want no executable rule", p.Styles)
	}
}

func TestExplicitLineConflictKeepsOtherPropertiesExecutable(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文采用小四号宋体，1.5倍行距。"}, {Text: "正文采用小四号宋体，固定值20磅。"}}, nil)
	r, blocked := ExecutableStyle(p.Styles["body"])
	if r.Line != "" || r.LineRule != "" || len(blocked) != 2 || r.FontEastAsia != "宋体" || r.FontSizeHalfPt != "24" {
		t.Errorf("ExecutableStyle(conflicting line guidance) = %#v blocked:%v, want blocked line pair and executable font/size", r, blocked)
	}
}

func TestEmbeddedGuidanceResolvesDeclaredProperties(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	guide := []paragraph{
		{Text: "章标题为三号黑体加粗居中；一级节标题：四号黑体居左；二级节标题：小四号宋体居左。"},
		{Text: "中文为小四号宋体，英文及数字为小四号Times New Roman，首行缩进2个字符，行间距为1.5倍。"},
		{Text: "英文摘要正文为小三号Times New Roman，2倍行距。"},
	}
	applyNormativeLayout(p, guide, nil)
	for _, tc := range []struct{ role, size, font, alignment string }{
		{"heading_1", "32", "黑体", "center"}, {"heading_2", "28", "黑体", "left"}, {"heading_3", "24", "宋体", "left"},
	} {
		r := p.Styles[tc.role]
		if r.FontSizeHalfPt != tc.size || r.FontEastAsia != tc.font || r.Alignment != tc.alignment {
			t.Errorf("guidance %s=%+v, want size/font/alignment %s/%s/%s", tc.role, r, tc.size, tc.font, tc.alignment)
		}
	}
	r := p.Styles["body"]
	if r.FontEastAsia != "宋体" || r.FontASCII != "Times New Roman" || r.FontHAnsi != "Times New Roman" || r.Line != "360" || r.LineRule != "auto" || r.FirstLineChars != "200" {
		t.Errorf("body guidance=%+v, want independent Chinese/Latin fonts, 1.5 lines, 2 chars", r)
	}
	r = p.Styles["abstract_en_body"]
	if r.FontSizeHalfPt != "30" || r.Line != "480" {
		t.Errorf("English guidance=%+v, want source-specific 30 half-points and 480 line units", r)
	}
}

func TestEmbeddedBoldConflictIsNotLastStatementWins(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "章标题为三号黑体加粗居中。"}, {Text: "章标题为三号黑体不加粗居中。"}}, nil)
	r := p.Styles["heading_1"]
	if r.BoldSet || r.PropertyEvidence["Bold"].State != "conflict" {
		t.Errorf("contradictory bold guidance=%+v, want unset bold with conflict evidence", r)
	}
	if r.FontSizeHalfPt != "32" || r.Alignment != "center" {
		t.Errorf("independent heading properties=%+v, want resolved size 32 and center", r)
	}
}
