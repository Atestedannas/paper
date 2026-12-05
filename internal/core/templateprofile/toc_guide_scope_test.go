package templateprofile

import "testing"

func TestQualifiedTOCGuideResolvesOnlyExplicitlyDeclaredSampleProperties(t *testing.T) {
	const guide = "目录中的章标题行采用小四号字，中文采用黑体，英文和数字采用Arial体；其他内容采用宋体小四号字，英文和数字用Times New Roman体。"
	for _, tc := range []struct {
		name, guide, state, source, size string
	}{
		{"qualified sample ambiguity", guide, "unresolved", "template_samples", "24"},
		{"ordinary note", "目录项采用小四号宋体，英文用Times New Roman。", "unresolved", "template_samples", ""},
		{"explicit conflict", guide, "conflict", "explicit_requirement: conflicting prior instructions", ""},
		{"optional contents", "目录中的章标题行采用小四号黑体；其他内容建议采用小四号宋体。", "unresolved", "template_samples", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := map[string]PropertyEvidence{}
			for _, name := range []string{"FontSizeHalfPt", "FontASCII", "FontHAnsi", "FontCS", "ComplexSizeHalfPt"} {
				evidence[name] = PropertyEvidence{State: tc.state, Source: tc.source}
			}
			profile := &Profile{Styles: map[string]StyleRule{"toc_entry": {Label: "toc_entry", PropertyEvidence: evidence}}}
			applyConfirmedInstructionGuidance(profile, []paragraph{{Text: tc.guide}}, nil)
			rule, _ := ExecutableStyle(profile.Styles["toc_entry"])
			if rule.FontSizeHalfPt != tc.size {
				t.Errorf("confirmed qualified guide size = %q, want %q", rule.FontSizeHalfPt, tc.size)
			}
			if tc.size != "" && (rule.FontASCII != "Times New Roman" || rule.FontHAnsi != "Times New Roman") {
				t.Errorf("qualified other contents fonts = %q/%q, want TNR/TNR", rule.FontASCII, rule.FontHAnsi)
			}
			for _, name := range []string{"FontCS", "ComplexSizeHalfPt"} {
				if got := profile.Styles["toc_entry"].PropertyEvidence[name]; got != (PropertyEvidence{State: tc.state, Source: tc.source}) {
					t.Errorf("undeclared %s evidence = %+v, want preserved", name, got)
				}
			}
		})
	}
}

func TestQualifiedTOCGuideKeepsUnresolvedLineUnitsPaired(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{"toc_entry": {
		Label: "toc_entry", LineRule: "auto",
		PropertyEvidence: map[string]PropertyEvidence{
			"Line":     {State: "unresolved", Source: "template_samples"},
			"LineRule": {State: "resolved", Value: "auto", Source: "direct_paragraph"},
		},
	}}}
	guide := []paragraph{{Text: "目录中的章标题行采用小四号黑体；其他内容采用宋体小四号字，固定行距20磅。"}}
	applyConfirmedInstructionGuidance(profile, guide, nil)
	rule, _ := ExecutableStyle(profile.Styles["toc_entry"])
	if rule.Line != "" || rule.LineRule != "" {
		t.Errorf("partially resolved line units = %q/%q, want both blocked", rule.Line, rule.LineRule)
	}
}
