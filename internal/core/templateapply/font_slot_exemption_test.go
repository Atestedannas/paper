package templateapply

import (
	"slices"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestEffectiveReviewPropertiesExemptsUnusedTemplateSamplesFontHAnsi(t *testing.T) {
	makeProfile := func(src string) *templateprofile.Profile {
		return &templateprofile.Profile{
			Styles: map[string]templateprofile.StyleRule{
				"heading_2": {
					Label:          "heading_2",
					FontEastAsia:   "黑体",
					FontASCII:      "Times New Roman",
					FontSizeHalfPt: "30",
					PropertyEvidence: map[string]templateprofile.PropertyEvidence{
						"FontEastAsia":   {Value: "黑体", State: "resolved", Source: "template_samples"},
						"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "template_samples"},
						"FontSizeHalfPt": {Value: "30", State: "resolved", Source: "template_samples"},
						"FontHAnsi":      {State: "unresolved", Source: src},
					},
				},
			},
		}
	}
	makeNode := func(text string) *paperast.Node {
		return &paperast.Node{
			NodeID: "P:H2",
			Text:   text,
			EffectiveStyle: &templateprofile.StyleRule{
				RunStyles: []templateprofile.ResolvedRun{{Text: text}},
			},
		}
	}
	item := FormatPlanItem{
		NodeID:           "P:H2",
		Role:             "heading_2",
		RuleKey:          "heading_2",
		Apply:            true,
		ReviewProperties: []string{"FontHAnsi"},
	}

	// 1. 纯中文+数字标题在仅 template_samples 的 FontHAnsi 未解析时，应被豁免为空切片
	gotPure := EffectiveReviewProperties(makeProfile("template_samples"), item, makeNode("1.1 背景与意义"))
	if len(gotPure) != 0 {
		t.Fatalf("pure ASCII+ZH heading got effective review props %v, want empty", gotPure)
	}

	// 2. 含真实 High-ANSI 字符（如 café）时必须保留 FontHAnsi
	gotCafe := EffectiveReviewProperties(makeProfile("template_samples"), item, makeNode("1.1 café 测试"))
	if !slices.Equal(gotCafe, []string{"FontHAnsi"}) {
		t.Fatalf("high-ANSI heading got effective review props %v, want [FontHAnsi]", gotCafe)
	}

	// 3. explicit_requirement 或 user_reviewed_requirement 来源必须保留 FontHAnsi
	for _, src := range []string{"explicit_requirement:西文冲突", "user_reviewed_requirement:r1"} {
		gotExplicit := EffectiveReviewProperties(makeProfile(src), item, makeNode("1.1 背景与意义"))
		if !slices.Equal(gotExplicit, []string{"FontHAnsi"}) {
			t.Fatalf("source %q got effective review props %v, want [FontHAnsi]", src, gotExplicit)
		}
	}

	// 4. FontCS 仅 template_samples 未解析时：纯中英字符段豁免，含复杂文字/complex scope 保留复核
	csRule := templateprofile.StyleRule{
		Label: "body",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontCS": {State: "unresolved", Source: "template_samples"},
		},
	}
	if !IsUnusedNonExplicitFontBlock(csRule, "FontCS", &paperast.Node{
		Text: "社交网络[1]",
		EffectiveStyle: &templateprofile.StyleRule{
			RunStyles: []templateprofile.ResolvedRun{{Text: "社交网络[1]", Style: templateprofile.StyleRule{FontHint: "eastAsia"}}},
		},
	}) {
		t.Fatal("expected FontCS unused exemption for non-CS Chinese/ASCII runs")
	}
	if IsUnusedNonExplicitFontBlock(csRule, "FontCS", &paperast.Node{
		Text: "العربية",
		EffectiveStyle: &templateprofile.StyleRule{
			RunStyles: []templateprofile.ResolvedRun{{Text: "العربية", FontScope: "complex"}},
		},
	}) {
		t.Fatal("expected FontCS review preserved when complex script runs exist")
	}
}
