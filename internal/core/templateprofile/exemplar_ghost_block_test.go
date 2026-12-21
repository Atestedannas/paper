package templateprofile

import (
	"slices"
	"testing"
)

func TestClearSupersededFontThemeEvidenceOnlyWhenConcreteResolved(t *testing.T) {
	t.Run("具体字体已resolved时消解对应Theme幽灵阻塞", func(t *testing.T) {
		rule := StyleRule{
			Label:        "figure_caption",
			FontASCII:    "Times New Roman",
			FontEastAsia: "宋体",
			PropertyEvidence: map[string]PropertyEvidence{
				"FontASCII":         {Value: "Times New Roman", State: "resolved", Source: "template_default_latin"},
				"FontASCIITheme":    {State: "mixed", Source: ""},
				"FontEastAsia":      {Value: "宋体", State: "resolved", Source: "explicit_requirement:宋体"},
				"FontEastAsiaTheme": {State: "unresolved", Source: "unresolved_font_theme"},
			},
		}
		clearAllSupersededFontThemeEvidence(&rule)
		_, blocked := ExecutableStyle(rule)
		if len(blocked) != 0 {
			t.Fatalf("blocked = %v, want empty when concrete fonts are resolved", blocked)
		}
	})

	t.Run("具体字体未解析时绝不放行Theme阻塞", func(t *testing.T) {
		rule := StyleRule{
			Label:          "figure_caption",
			FontASCIITheme: "minorHAnsi",
			PropertyEvidence: map[string]PropertyEvidence{
				"FontASCIITheme": {State: "unresolved", Source: "unresolved_font_theme"},
			},
		}
		clearAllSupersededFontThemeEvidence(&rule)
		_, blocked := ExecutableStyle(rule)
		if !slices.Contains(blocked, "FontASCIITheme") {
			t.Fatalf("blocked = %v, want FontASCIITheme kept blocked when concrete FontASCII is missing", blocked)
		}
	})
}

func TestMergeMajorityConsensusResolvesCharsOverConflictingTwips(t *testing.T) {
	t.Run("Chars已resolved时消解对应Twips冲突", func(t *testing.T) {
		rule := StyleRule{
			Label:     "references",
			LeftChars: "200",
			PropertyEvidence: map[string]PropertyEvidence{
				"LeftChars": {Value: "200", State: "resolved", Source: "explicit_requirement:缩进2字符"},
				"LeftTwips": {State: "conflicting_samples", Source: "template_samples"},
			},
		}
		mergeMajorityConsensusIntoRole(&rule, []StyleRule{
			{LeftChars: "200", LeftTwips: "420", PropertyEvidence: map[string]PropertyEvidence{
				"LeftChars": {Value: "200", State: "resolved", Source: "direct_paragraph"},
				"LeftTwips": {Value: "420", State: "resolved", Source: "direct_paragraph"},
			}},
		})
		_, blocked := ExecutableStyle(rule)
		if slices.Contains(blocked, "LeftTwips") || slices.Contains(blocked, "LeftChars") {
			t.Fatalf("blocked = %v, want LeftTwips superseded by resolved LeftChars", blocked)
		}
	})

	t.Run("Chars自身冲突时仍保持阻塞", func(t *testing.T) {
		rule := StyleRule{
			Label: "references",
			PropertyEvidence: map[string]PropertyEvidence{
				"LeftChars": {State: "conflicting_samples", Source: "template_samples"},
				"LeftTwips": {State: "conflicting_samples", Source: "template_samples"},
			},
		}
		mergeMajorityConsensusIntoRole(&rule, []StyleRule{
			{LeftChars: "100", LeftTwips: "210", PropertyEvidence: map[string]PropertyEvidence{
				"LeftChars": {Value: "100", State: "resolved", Source: "direct_paragraph"},
				"LeftTwips": {Value: "210", State: "resolved", Source: "direct_paragraph"},
			}},
			{LeftChars: "200", LeftTwips: "420", PropertyEvidence: map[string]PropertyEvidence{
				"LeftChars": {Value: "200", State: "resolved", Source: "direct_paragraph"},
				"LeftTwips": {Value: "420", State: "resolved", Source: "direct_paragraph"},
			}},
		})
		_, blocked := ExecutableStyle(rule)
		if !slices.Contains(blocked, "LeftChars") || !slices.Contains(blocked, "LeftTwips") {
			t.Fatalf("blocked = %v, want both LeftChars and LeftTwips kept blocked", blocked)
		}
	})
}
