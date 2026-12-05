package templateprofile

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// These fields form one observed formatting combination. Bold/italic have
// their own emphasis/conflict handling; source and diagnostic fields are not
// executable properties.
var combinationFields = []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS", "FontSizeHalfPt", "ComplexSizeHalfPt", "Alignment", "Line", "LineRule", "BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines", "FirstLineChars", "FirstLineTwips", "LeftTwips", "RightTwips", "LeftChars", "RightChars", "HangingTwips", "HangingChars"}

func formattingCombination(s StyleRule) string {
	v := reflect.ValueOf(s)
	var parts []string
	for _, name := range combinationFields {
		parts = append(parts, v.FieldByName(name).String())
	}
	return strings.Join(parts, "\x00")
}

func retainObservedCombination(rule *StyleRule, samples []StyleRule) {
	if len(samples) == 0 {
		return
	}
	want := formattingCombination(*rule)
	counts := map[string]int{}
	best, bestCount := 0, 0
	for i, s := range samples {
		for _, evidence := range s.PropertyEvidence {
			if evidence.Source == "invalid_or_missing_style" {
				rule.ReviewRequired = true
			}
		}
		key := formattingCombination(s)
		counts[key]++
		if counts[key] > bestCount {
			best, bestCount = i, counts[key]
		}
	}
	if counts[want] > 0 {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
		for _, sample := range samples {
			if formattingCombination(sample) == want {
				for name, evidence := range sample.PropertyEvidence {
					rule.PropertyEvidence[name] = evidence
				}
				break
			}
		}
		rule.SelectionEvidence = fmt.Sprintf("observed_combination:%d/%d", counts[want], len(samples))
		return
	}
	rule.PropertyEvidence = map[string]PropertyEvidence{}
	v := reflect.ValueOf(rule).Elem()
	if bestCount*2 > len(samples) {
		chosen := reflect.ValueOf(samples[best])
		for _, name := range combinationFields {
			v.FieldByName(name).SetString(chosen.FieldByName(name).String())
			rule.PropertyEvidence[name] = samples[best].PropertyEvidence[name]
		}
		rule.SelectionEvidence = fmt.Sprintf("observed_majority_combination:%d/%d", bestCount, len(samples))
		return
	}
	// Keep unanimous declared values. A sample that omits one property is
	// not evidence against another sample's explicit declaration.
	for _, name := range combinationFields {
		first := ""
		for _, sample := range samples {
			value := reflect.ValueOf(sample).FieldByName(name).String()
			if value == "" {
				continue
			}
			if first == "" {
				first = value
				v.FieldByName(name).SetString(value)
				rule.PropertyEvidence[name] = sample.PropertyEvidence[name]
			} else if value != first {
				v.FieldByName(name).SetString("")
				rule.PropertyEvidence[name] = PropertyEvidence{State: "conflicting_samples", Source: "template_examples"}
				rule.ReviewRequired = true
				break
			}
		}
	}
	rule.SelectionEvidence = "no_observed_combination_for_independent_modes"
}

// retainPropertyConflicts checks all samples, including the minority that did
// not supply the selected combination. Missing declarations are not votes.
func retainPropertyConflicts(rule *StyleRule, samples []StyleRule) {
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	for _, name := range combinationFields {
		first := ""
		state := ""
		for _, sample := range samples {
			e := sample.PropertyEvidence[name]
			value := reflect.ValueOf(sample).FieldByName(name).String()
			if name == "LineRule" && sample.Line != "" && value == "" && e.State != "unresolved" {
				value = "auto" // OOXML default; do not combine it with an exact sample.
			}
			if e.Source == "invalid_or_missing_style" || e.Source == "unresolved_font_theme" || e.State == "mixed" || e.State == "conflict" || e.State == "conflicting_samples" || (e.State == "unresolved" && value != "") {
				state = "unresolved"
				break
			}
			if value == "" {
				continue
			}
			if first != "" && first != value {
				state = "conflicting_samples"
				break
			}
			first = value
		}
		if name == "FirstLineTwips" && state == "conflicting_samples" && commonCharacterFirstIndent(samples) {
			// firstLineChars overrides firstLine; retain the original physical
			// observations without promoting an arbitrary ignored value to a rule.
			rule.FirstLineTwips = ""
			rule.PropertyEvidence[name] = PropertyEvidence{State: "observed", Source: "superseded_by_FirstLineChars"}
			continue
		}
		if state != "" {
			reflect.ValueOf(rule).Elem().FieldByName(name).SetString("")
			rule.PropertyEvidence[name] = PropertyEvidence{State: state, Source: "template_samples"}
			rule.ReviewRequired = true
		} else if name == "LineRule" && first != "" && rule.Line != "" && rule.LineRule == "" {
			rule.LineRule = first
			rule.PropertyEvidence[name] = PropertyEvidence{State: "resolved", Value: first, Source: "template_line_unit"}
		}
	}
	// Character/line-based measurements override physical measurements. Values
	// from different samples cannot be assembled into a new precedence pair.
	for _, pair := range [][2]string{{"FirstLineChars", "FirstLineTwips"}, {"LeftChars", "LeftTwips"}, {"RightChars", "RightTwips"}, {"HangingChars", "HangingTwips"}, {"FirstLineChars", "HangingChars"}, {"FirstLineChars", "HangingTwips"}, {"FirstLineTwips", "HangingChars"}, {"FirstLineTwips", "HangingTwips"}, {"BeforeLines", "BeforeTwips"}, {"AfterLines", "AfterTwips"}} {
		v := reflect.ValueOf(rule).Elem()
		left, right := v.FieldByName(pair[0]).String(), v.FieldByName(pair[1]).String()
		if left == "" || right == "" {
			continue
		}
		joint := false
		for _, sample := range samples {
			s := reflect.ValueOf(sample)
			joint = joint || (s.FieldByName(pair[0]).String() == left && s.FieldByName(pair[1]).String() == right)
		}
		if !joint {
			for _, name := range pair {
				v.FieldByName(name).SetString("")
				rule.PropertyEvidence[name] = PropertyEvidence{State: "conflicting_samples", Source: "incompatible_template_units"}
			}
			rule.ReviewRequired = true
		}
	}
	// Explicit true and false values are competing requirements in every
	// role. Majority voting must not turn either into a uniform writer policy.
	for _, name := range []string{"Bold", "Italic", "KeepNext", "KeepLines", "WidowControl"} {
		seen, first := false, false
		state := ""
		var resolved PropertyEvidence
		for _, sample := range samples {
			e := sample.PropertyEvidence[name]
			if e.State == "unresolved" || e.State == "mixed" || e.State == "conflict" || e.State == "conflicting_samples" {
				state = "unresolved"
				break
			}
			value := reflect.ValueOf(sample)
			if !value.FieldByName(name + "Set").Bool() {
				continue
			}
			current := value.FieldByName(name).Bool()
			if seen && first != current {
				state = "conflicting_samples"
				break
			}
			if e.State == "resolved" {
				resolved = e
			}
			seen, first = true, current
		}
		if state != "" {
			v := reflect.ValueOf(rule).Elem()
			v.FieldByName(name).SetBool(false)
			v.FieldByName(name + "Set").SetBool(false)
			rule.PropertyEvidence[name] = PropertyEvidence{State: state, Source: "template_samples"}
			rule.ReviewRequired = true
		} else if resolved.State != "" {
			rule.PropertyEvidence[name] = resolved
		}
	}
}

func commonCharacterFirstIndent(samples []StyleRule) bool {
	if len(samples) == 0 {
		return false
	}
	chars := samples[0].FirstLineChars
	value, err := strconv.Atoi(chars)
	if err != nil || value < 0 || value > 1000 {
		return false
	}
	for _, sample := range samples {
		evidence := sample.PropertyEvidence["FirstLineChars"]
		if sample.FirstLineChars != chars || evidence.State != "resolved" || evidence.Value != chars || sample.HangingChars != "" || sample.HangingTwips != "" {
			return false
		}
		if evidence := sample.PropertyEvidence["FirstLineTwips"]; evidence.State != "resolved" || evidence.Value != sample.FirstLineTwips {
			return false
		}
		if twips, err := strconv.ParseInt(sample.FirstLineTwips, 10, 32); err != nil || twips < 0 {
			return false
		}
		for _, name := range []string{"HangingChars", "HangingTwips"} {
			state := sample.PropertyEvidence[name].State
			if state != "" && state != "unspecified" {
				return false
			}
		}
	}
	return true
}
