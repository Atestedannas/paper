package templateprofile

import (
	"maps"
	"reflect"
)

// scopeFontSamples prefers a slot's actual glyph observations over unused font
// declarations on other scripts. With no glyph evidence, existing declarations
// remain candidates: their disagreement cannot prove a missing school rule.
func scopeFontSamples(samples []StyleRule) []StyleRule {
	result := append([]StyleRule(nil), samples...)
	for _, slot := range []string{"FontASCII", "FontHAnsi", "FontEastAsia"} {
		applies := make([]bool, len(samples))
		any := false
		for i, sample := range samples {
			for _, run := range sample.RunStyles {
				if observed, certain := fontSlotObservation(slot, run); observed && certain {
					applies[i], any = true, true
				}
			}
		}
		if !any {
			continue
		}
		for i, sample := range samples {
			// Legacy samples without run observations cannot be treated as
			// proof of absence; preserve their declarations conservatively.
			if applies[i] || len(sample.RunStyles) == 0 || uncertainFontSlot(sample, slot) {
				continue
			}
			result[i].PropertyEvidence = maps.Clone(result[i].PropertyEvidence)
			if result[i].PropertyEvidence == nil {
				result[i].PropertyEvidence = map[string]PropertyEvidence{}
			}
			for _, name := range []string{slot, slot + "Theme"} {
				reflect.ValueOf(&result[i]).Elem().FieldByName(name).SetString("")
				result[i].PropertyEvidence[name] = PropertyEvidence{State: "unspecified", Source: "no_applicable_glyphs"}
			}
		}
	}
	return result
}

// Unsupported language/shaping cases cannot prove that a slot is absent.
func uncertainFontSlot(sample StyleRule, slot string) bool {
	for _, run := range sample.RunStyles {
		if _, certain := fontSlotObservation(slot, run); !certain {
			return true
		}
	}
	return false
}
