package templateprofile

import "testing"

func TestNormativeLayoutUsesCurrentGuideInsteadOfIncidentalLayout(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{
		"body":             {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontCS: "Times New Roman", WidowControlSet: true},
		"heading_3":        {Alignment: "both", FirstLineChars: "200"},
		"references_title": {Alignment: "both", FirstLineTwips: "3698"},
		"table_caption":    {FirstLineTwips: "420", FontSizeHalfPt: "24"},
	}}
	guide := []paragraph{
		{Text: "凡打印的毕业设计字体为小四号宋体，行间距设置为固定值20磅。"},
		{Text: "1.1.1××××（四号黑体，居左，右缩进两个字）", InTable: true},
		{Text: "表序和表题置于表格上方中间位置。表序、表题和表格内字体均为五号宋体。"},
		{Text: "主体部分必须由另页右页开始。一级标题之间换页。"},
	}
	sample := []paragraph{{InstructionText: "三号黑体，居中"}, {Text: "参考文献"}}
	applyNormativeLayout(p, guide, sample)
	if !p.Sections["heading_1"].PageBreakBefore || p.Sections["body_start"].SectionBreakType != "oddPage" {
		t.Errorf("sections=%+v, want every chapter paginated and body starting odd page", p.Sections)
	}
	if s := p.Styles["heading_3"]; s.Alignment != "left" || s.RightChars != "200" || s.FirstLineChars != "" || s.FontEastAsia != "黑体" || s.FontSizeHalfPt != "28" {
		t.Errorf("applyNormativeLayout heading_3=%+v, want left/rightChars200/no first-line/黑体28", s)
	}
	if s := p.Styles["body"]; s.Line != "400" || s.LineRule != "exact" || s.FontEastAsia != "宋体" || s.FontASCII != "Times New Roman" || s.FontCS != "" || s.WidowControlSet {
		t.Errorf("applyNormativeLayout body=%+v, want distinct script fonts and explicit 20pt line", s)
	}
	if s := p.Styles["table_caption"]; s.Alignment != "center" || s.FirstLineTwips != "" || s.FontSizeHalfPt != "21" {
		t.Errorf("applyNormativeLayout table_caption=%+v, want centered 21/no first-line", s)
	}
	if s := p.Styles["references_title"]; s.Alignment != "center" || s.FirstLineTwips != "" {
		t.Errorf("applyNormativeLayout references_title=%+v, want center/no first-line", s)
	}
}

func TestNormativeLayoutRetainsConflictingGuideEvidence(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"heading_1": {Alignment: "both"}}}
	applyNormativeLayout(p, []paragraph{{Text: "1××（三号黑体，居中）", InTable: true}, {Text: "1××（三号黑体，居左）", InTable: true}}, nil)
	s, blocked := ExecutableStyle(p.Styles["heading_1"])
	if s.Alignment != "" || len(blocked) == 0 {
		t.Errorf("ExecutableStyle(conflicting guide)=%+v blocked=%v, want blocked alignment", s, blocked)
	}
}

func TestNormativeLatinFontIsReadFromCurrentGuide(t *testing.T) {
	for _, font := range []string{"Times New Roman", "Arial"} {
		p := &Profile{Styles: map[string]StyleRule{"keywords_cn_body": {FontEastAsia: "宋体", FontASCII: "宋体", FontHAnsi: "宋体"}, "heading_1": {FontEastAsia: "黑体"}}}
		applyNormativeLayout(p, []paragraph{{Text: "经确认：英文和数字字体为 " + font + "；中文字体维持各角色要求。"}}, nil)
		if s := p.Styles["keywords_cn_body"]; s.FontASCII != font || s.FontHAnsi != font || s.FontEastAsia != "宋体" {
			t.Errorf("guide font %s: got %+v, want separate Latin font with Chinese preserved", font, s)
		}
		if p.Styles["heading_1"].FontEastAsia != "黑体" {
			t.Error("Chinese heading font changed")
		}
	}
}

func TestResolvedRequirementClearsStaleAggregateReview(t *testing.T) {
	rule := StyleRule{ReviewRequired: true, FontASCII: "Times New Roman", PropertyEvidence: map[string]PropertyEvidence{"FontASCII": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: current guide"}}}
	got, blocked := ExecutableStyle(rule)
	if got.ReviewRequired || len(blocked) != 0 || got.FontASCII != "Times New Roman" {
		t.Errorf("ExecutableStyle(resolved requirement)=%+v blocked=%v, want executable font", got, blocked)
	}
	legacy, _ := ExecutableStyle(StyleRule{ReviewRequired: true})
	if !legacy.ReviewRequired {
		t.Error("legacy review without evidence must remain blocked")
	}
}
