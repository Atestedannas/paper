package templateprofile

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func TestPaginationEffectiveEvidence(t *testing.T) {
	for _, prop := range []struct{ field, tag string }{{"KeepNext", "keepNext"}, {"KeepLines", "keepLines"}, {"WidowControl", "widowControl"}} {
		on := "<w:" + prop.tag + "/>"
		off := "<w:" + prop.tag + ` w:val="0"/>`
		invalid := "<w:" + prop.tag + ` w:val="invalid"/>`
		parent := `<w:style w:type="paragraph" w:styleId="Parent"><w:pPr>` + on + `</w:pPr></w:style>`
		child := `<w:style w:type="paragraph" w:styleId="Child"><w:basedOn w:val="Parent"/></w:style>`
		ref := `<w:pStyle w:val="Child"/>`
		for _, tc := range []struct {
			name, styles, ppr, state, source string
			set, value                       bool
		}{
			{name: "unspecified", state: "unspecified", source: "no_declaration"},
			{name: "defaults", styles: `<w:docDefaults><w:pPrDefault><w:pPr>` + on + `</w:pPr></w:pPrDefault></w:docDefaults>`, state: "resolved", source: "document_defaults", set: true, value: true},
			{name: "inherited", styles: parent + child, ppr: ref, state: "resolved", source: "style:Parent", set: true, value: true},
			{name: "default_style", styles: `<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:pPr>` + on + `</w:pPr></w:style>`, state: "resolved", source: "style:Normal", set: true, value: true},
			{name: "direct_off", styles: parent + child, ppr: ref + off, state: "resolved", source: "direct_paragraph", set: true},
			{name: "missing", ppr: ref, state: "unresolved", source: "invalid_or_missing_style"},
			{name: "cycle", styles: `<w:style w:type="paragraph" w:styleId="Child"><w:basedOn w:val="Child"/><w:pPr>` + on + `</w:pPr></w:style>`, ppr: ref, state: "unresolved", source: "invalid_or_missing_style"},
			{name: "direct_over_missing", ppr: ref + off, state: "resolved", source: "direct_paragraph", set: true},
			{name: "invalid_direct", styles: parent + child, ppr: ref + invalid, state: "unresolved", source: "invalid_boolean_value"},
			{name: "invalid_inherited", styles: `<w:style w:type="paragraph" w:styleId="Child"><w:pPr>` + invalid + `</w:pPr></w:style>`, ppr: ref, state: "unresolved", source: "invalid_boolean_value"},
			{name: "direct_over_invalid", styles: `<w:style w:type="paragraph" w:styleId="Child"><w:pPr>` + invalid + `</w:pPr></w:style>`, ppr: ref + off, state: "resolved", source: "direct_paragraph", set: true},
			{name: "history_excluded", ppr: `<w:pPrChange><w:pPr>` + on + `</w:pPr></w:pPrChange>`, state: "unspecified", source: "no_declaration"},
		} {
			t.Run(prop.field+"/"+tc.name, func(t *testing.T) {
				raw := `<w:p><w:pPr>` + tc.ppr + `<w:jc w:val="both"/></w:pPr><w:r><w:t>正文</w:t></w:r></w:p>`
				defs := parseStyleDefinitions("<w:styles>" + tc.styles + "</w:styles>")
				legacy := extractEffectiveParagraphStyle("body", raw, defs, nil)
				got := resolveEffectiveFormatting(legacy, raw, defs, nil)
				v := reflect.ValueOf(got)
				e := got.PropertyEvidence[prop.field]
				if v.FieldByName(prop.field+"Set").Bool() != tc.set || v.FieldByName(prop.field).Bool() != tc.value || e.State != tc.state || e.Source != tc.source {
					t.Errorf("resolveEffectiveFormatting(%s) = set:%t value:%t evidence:%+v, want set:%t value:%t %s/%s", tc.name, v.FieldByName(prop.field+"Set").Bool(), v.FieldByName(prop.field).Bool(), e, tc.set, tc.value, tc.state, tc.source)
				}
				if got.Alignment != "both" || got.PropertyEvidence["Alignment"].State != "resolved" {
					t.Errorf("resolveEffectiveFormatting(%s) lost independent alignment: %+v", tc.name, got.PropertyEvidence["Alignment"])
				}
			})
		}
	}
}

func TestPaginationConsensusRetainsUnknownAndConflictingSamples(t *testing.T) {
	for _, prop := range []struct{ field, tag string }{{"KeepNext", "keepNext"}, {"KeepLines", "keepLines"}, {"WidowControl", "widowControl"}} {
		for _, tc := range []struct{ name, ppr, state string }{
			{"conflict", "<w:" + prop.tag + ` w:val="0"/>`, "conflicting_samples"},
			{"invalid", "<w:" + prop.tag + ` w:val="invalid"/>`, "unresolved"},
			{"missing", `<w:pStyle w:val="Missing"/>`, "unresolved"},
			{"undeclared", "", "resolved"},
		} {
			t.Run(prop.field+"/"+tc.name, func(t *testing.T) {
				sample := func(ppr string) StyleRule {
					return resolveEffectiveFormatting(StyleRule{}, fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>正文</w:t></w:r></w:p>`, ppr), parseStyleDefinitions(""), nil)
				}
				on := sample("<w:" + prop.tag + "/>")
				// Put the unknown first as well: selection order must not lose evidence.
				for _, samples := range [][]StyleRule{{on, on, sample(tc.ppr)}, {sample(tc.ppr), on, on}} {
					got := aggregateStyleRules("references", samples)
					executable, blocked := ExecutableStyle(got)
					if e := got.PropertyEvidence[prop.field]; e.State != tc.state {
						t.Errorf("aggregateStyleRules(%s) evidence=%+v, want %s", tc.name, e, tc.state)
					}
					if slices.Contains(blocked, prop.field) != (tc.state != "resolved") || executable.FontSizeHalfPt != "24" {
						t.Errorf("ExecutableStyle(%s) blocked=%v size=%q, want property blocked=%t and size=24", tc.name, blocked, executable.FontSizeHalfPt, tc.state != "resolved")
					}
				}
			})
		}
	}
}
