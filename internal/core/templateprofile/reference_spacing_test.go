package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestReferenceSpacingFollowsTemplateAndReReadsSamePath(t *testing.T) {
	file := filepath.Join(t.TempDir(), "selected.docx")
	for _, tc := range []struct{ name, line, mode, source string }{
		{"direct fixed", "340", "exact", "direct"},
		{"inherited minimum", "300", "atLeast", "style"},
		{"document default multiple", "360", "auto", "defaults"},
		{"replacement template double", "480", "auto", "direct"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spacing := `<w:spacing w:line="` + tc.line + `" w:lineRule="` + tc.mode + `"/>`
			properties, styles := "", ""
			switch tc.source {
			case "direct":
				properties = spacing
			case "style":
				properties = `<w:pStyle w:val="Reference"/>`
				styles = `<w:style w:type="paragraph" w:styleId="Base"><w:pPr>` + spacing + `</w:pPr></w:style><w:style w:type="paragraph" w:styleId="Reference"><w:basedOn w:val="Base"/></w:style>`
			case "defaults":
				styles = `<w:docDefaults><w:pPrDefault><w:pPr>` + spacing + `</w:pPr></w:pPrDefault></w:docDefaults>`
			}
			writeDocxEntries(t, file, map[string]string{
				"word/document.xml": `<w:document><w:body><w:p><w:r><w:t>参考文献</w:t></w:r></w:p><w:p><w:pPr>` + properties + `</w:pPr><w:r><w:t>[1] Reference A</w:t></w:r></w:p><w:p><w:r><w:t>[2] Reference B</w:t></w:r></w:p></w:body></w:document>`,
				"word/styles.xml":   `<w:styles>` + styles + `</w:styles>`,
			})
			profile, err := Extract(file)
			if err != nil {
				t.Fatal(err)
			}
			rule, _ := ExecutableStyle(profile.Styles["references"])
			if rule.Line != tc.line || rule.LineRule != tc.mode || rule.ReviewRequired {
				t.Fatalf("reference spacing=%s/%s review=%t, want %s/%s from template", rule.Line, rule.LineRule, rule.ReviewRequired, tc.line, tc.mode)
			}
		})
	}
}

func TestConflictingReferenceDeclarationsRemainConflicting(t *testing.T) {
	samples := []StyleRule{{Line: "320", LineRule: "exact"}, {Line: "360", LineRule: "auto"}}
	rule := aggregateStyleRules("references", samples)
	if rule.Line != "" || rule.LineRule != "" || !rule.ReviewRequired {
		t.Fatalf("conflicting declarations=%#v, want review without invented spacing", rule)
	}
}
