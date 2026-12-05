package templateprofile

import (
	"html"
	"maps"
	"reflect"
	"strings"
	"unicode"
)

// Literal leaders and padding are part of the manual layout. Their geometry
// does not establish the same property for a field-generated contents table.
func scopeManualTOCRepresentation(profile *Profile, paras []paragraph, native map[string]string) {
	for key, rule := range profile.Styles {
		if key != "toc_entry" && !strings.HasPrefix(key, "toc_entry_") {
			continue
		}
		distributed, padded := false, false
		for _, source := range rule.Sources {
			index := source.ParagraphIndex - 1
			if index < 0 || index >= len(paras) {
				continue
			}
			para := paras[index]
			_, nativeTOC := tocStyleKey(para.XML, native)
			if nativeTOC || !hasTOCLeader(para.Text) || hasManualTOCPageResult(para) || strings.Contains(para.XML, "<w:fldChar") || strings.Contains(para.XML, "<w:fldSimple") {
				continue
			}
			distributed = distributed || source.PropertyEvidence["Alignment"].Value == "distribute"
			for _, text := range textPattern.FindAllStringSubmatch(para.XML, -1) {
				if len(text) < 2 || text[1] == "" {
					continue
				}
				decoded := html.UnescapeString(text[1])
				padded = padded || len(decoded) != len(strings.TrimLeftFunc(decoded, unicode.IsSpace))
				break
			}
		}
		if !distributed && !padded {
			continue
		}
		rule.PropertyEvidence = maps.Clone(rule.PropertyEvidence)
		if rule.PropertyEvidence == nil {
			rule.PropertyEvidence = map[string]PropertyEvidence{}
		}
		mark := func(name, reason string) {
			field := reflect.ValueOf(&rule).Elem().FieldByName(name)
			observed := field.String()
			field.SetString("")
			rule.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Value: observed, Source: "manual_toc_representation: " + reason}
			rule.ReviewRequired = true
		}
		if distributed && rule.Alignment == "distribute" {
			mark("Alignment", "literal leader uses distributed alignment")
		}
		if padded {
			for _, name := range []string{"FirstLineChars", "FirstLineTwips", "LeftChars", "LeftTwips", "HangingChars", "HangingTwips"} {
				mark(name, "leading text padding contributes to indentation")
			}
		}
		profile.Styles[key] = rule
	}
}
