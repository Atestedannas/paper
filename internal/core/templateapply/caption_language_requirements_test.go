package templateapply

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCaptionLanguageRuleSelectionAndCompiledBinding(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"figure_caption_cn": {Label: "figure_caption_cn", FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "22"},
		"figure_caption": {Label: "figure_caption", Alignment: "center", PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"Alignment": {State: "resolved", Value: "center", Source: "explicit_requirement: 图题居中。"},
		}},
	}}
	compiled := templatecontract.Build(profile)
	for _, tc := range []struct{ text, want string }{
		{"图2-1 系统结构", "22"}, {"图 2.1 系统结构", "22"},
		{"图　2.1 系统结构", "22"}, {"图\u00a02.1 系统结构", "22"},
		{"Figure 2.1: Converter", ""}, {"FIG. 2-1 Converter", ""}, {"题注无可靠语言前缀", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			key := RoleStyleKey("figure_caption", tc.text)
			rule, ok := RoleStyleRequirementForKey(profile, key)
			if !ok || rule.FontSizeHalfPt != tc.want {
				t.Errorf("RoleStyleRequirementForKey(%q) = %+v/%v, want size %q", key, rule, ok, tc.want)
			}
			compiledRule, ok := resolveTemplateProfileStyle(compiled.Styles, key)
			if !ok || compiledRule.FontSizeHalfPt != tc.want {
				t.Errorf("compiled caption rule(%q) = %+v/%v, want size %q", key, compiledRule, ok, tc.want)
			}
			if rule.Alignment != "center" || compiledRule.Alignment != "center" {
				t.Errorf("caption common alignment(%q) = %q/%q, want compiled and execution center", key, rule.Alignment, compiledRule.Alignment)
			}
		})
	}
}
