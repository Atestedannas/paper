package templatecontract

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestBuildMaterializesOnlyExplicitUniformTOCFonts(t *testing.T) {
	source := "explicit_requirement: 英文和数字字体为 Times New Roman"
	base := templateprofile.StyleRule{
		Label: "toc_entry", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman", FontEastAsia: "宋体", FontSizeHalfPt: "24",
		Alignment: "center", LeftChars: "400", Bold: true, BoldSet: true, Italic: true, ItalicSet: true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontASCII":      {State: "resolved", Value: "Times New Roman", Source: source},
			"FontHAnsi":      {State: "resolved", Value: "Times New Roman", Source: source},
			"FontEastAsia":   {State: "resolved", Value: "宋体", Source: "document_defaults"},
			"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "template_samples"},
		},
	}
	exact := templateprofile.StyleRule{Label: "toc_entry_3", FontASCII: "Arial", LeftChars: "100", SelectionEvidence: "observed_exact_level"}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": base, "toc_entry_3": exact}}
	rules := Build(profile)
	for level := 2; level <= 9; level++ {
		key := fmt.Sprintf("toc_entry_%d", level)
		rule, ok := rules.Styles[key]
		if level == 3 {
			if !reflect.DeepEqual(rule, exact) {
				t.Errorf("Build(exact level3) = %+v, want original exact rule %+v", rule, exact)
			}
			continue
		}
		if !ok || rule.Label != key || rule.FontASCII != "Times New Roman" || rule.FontHAnsi != "Times New Roman" || rule.SelectionEvidence != "explicit_uniform_toc_font_requirements" || rule.PropertyEvidence["FontASCII"].Source != source {
			t.Errorf("Build(uniform TOC, level=%d) = %+v found:%t, want source-backed Latin font rule", level, rule, ok)
		}
		if rule.FontEastAsia != "" || rule.FontSizeHalfPt != "" || rule.Alignment != "" || rule.LeftChars != "" || rule.BoldSet || rule.ItalicSet {
			t.Errorf("Build(uniform TOC, level=%d) = %+v, want no sampled/default font, geometry or emphasis", level, rule)
		}
		if !strings.Contains(rules.Evidence["style."+key], "toc_entry") || !strings.Contains(rules.Evidence["style."+key], rule.SelectionEvidence) {
			t.Errorf("Build(uniform TOC, level=%d) evidence = %q, want recorded derivation", level, rules.Evidence["style."+key])
		}
	}
	if len(profile.Styles) != 2 || !reflect.DeepEqual(profile.Styles["toc_entry"], base) {
		t.Error("Build(uniform TOC) modified source profile, want unchanged")
	}
}

func TestBuildRejectsUnprovenUniformTOCFonts(t *testing.T) {
	for _, tc := range []struct {
		name, state, source, evidenceValue string
	}{
		{name: "no evidence"},
		{name: "sample", state: "resolved", source: "template_samples", evidenceValue: "Times New Roman"},
		{name: "default", state: "resolved", source: "document_defaults", evidenceValue: "Times New Roman"},
		{name: "invalid source", state: "resolved", source: "invalid_or_missing_style", evidenceValue: "Times New Roman"},
		{name: "empty requirement", state: "resolved", source: "explicit_requirement: ", evidenceValue: "Times New Roman"},
		{name: "mismatched value", state: "resolved", source: "explicit_requirement: 英文字体为Arial", evidenceValue: "Arial"},
		{name: "conflict", state: "conflict", source: "explicit_requirement: conflicting requirements", evidenceValue: "Times New Roman"},
		{name: "unresolved", state: "unresolved", source: "explicit_requirement: unknown font", evidenceValue: "Times New Roman"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": {Label: "toc_entry", FontASCII: "Times New Roman", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontASCII": {State: tc.state, Source: tc.source, Value: tc.evidenceValue}}}}}
			rules := Build(profile)
			for level := 2; level <= 9; level++ {
				key := fmt.Sprintf("toc_entry_%d", level)
				if got, ok := rules.Styles[key]; ok {
					t.Errorf("Build(%s) %s = %+v, want no derived executable rule", tc.name, key, got)
				}
			}
		})
	}
}
