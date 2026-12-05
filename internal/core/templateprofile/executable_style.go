package templateprofile

import (
	"reflect"
	"slices"
	"sort"
	"strings"
)

// ExecutableStyle returns only properties backed by resolved evidence. A
// conflict in one property does not suppress unrelated, resolved properties.
// Legacy review flags without property evidence still block the whole style.
// Property conflicts are authoritative even if the aggregate review flag was
// omitted; an undeclared property alone is not a conflict.
func ExecutableStyle(rule StyleRule) (StyleRule, []string) {
	var blocked []string
	resolvedRequirement := false
	v := reflect.ValueOf(&rule).Elem()
	// Aggregation may omit hint evidence when samples disagree. A sampled
	// hint still must not become a uniform requirement through that omission.
	if len(rule.Sources) > 0 && !strings.HasPrefix(rule.PropertyEvidence["FontHint"].Source, "explicit_requirement:") {
		rule.FontHint = ""
	}
	if strings.Contains(rule.BoldEvidence, "conflict") || strings.HasPrefix(rule.BoldEvidence, "unresolved") {
		rule.Bold, rule.BoldSet = false, false
		blocked = append(blocked, "Bold")
	}
	if strings.Contains(rule.ItalicEvidence, "conflict") || strings.HasPrefix(rule.ItalicEvidence, "unresolved") {
		rule.Italic, rule.ItalicSet = false, false
		blocked = append(blocked, "Italic")
	}
	for name, evidence := range rule.PropertyEvidence {
		if name == "FontHint" && evidence.Source != "" && !strings.HasPrefix(evidence.Source, "explicit_requirement:") {
			rule.FontHint = ""
			continue
		}
		if IsAuthoritativeRequirement(evidence) {
			resolvedRequirement = true
		}
		if evidence.State != "conflict" && evidence.State != "conflicting_samples" && evidence.State != "mixed" && !(evidence.State == "unresolved" && evidence.Source != "" && evidence.Source != "no_declaration") && evidence.Source != "invalid_or_missing_style" {
			continue
		}
		field := v.FieldByName(name)
		if !field.IsValid() || !field.CanSet() {
			continue
		}
		field.SetZero()
		if set := v.FieldByName(name + "Set"); set.IsValid() && set.Kind() == reflect.Bool {
			set.SetBool(false)
		}
		blocked = append(blocked, name)
	}
	// A numeric value and its unit/precedence partner must stay together.
	// Writing only lineRule, for example, could reinterpret an untouched line.
	for _, pair := range [][2]string{{"Line", "LineRule"}, {"FirstLineChars", "FirstLineTwips"}, {"LeftChars", "LeftTwips"}, {"RightChars", "RightTwips"}, {"HangingChars", "HangingTwips"}, {"BeforeLines", "BeforeTwips"}, {"AfterLines", "AfterTwips"}} {
		for _, name := range append([]string(nil), blocked...) {
			if name == pair[0] || name == pair[1] {
				for _, partner := range pair {
					f := v.FieldByName(partner)
					if f.String() != "" {
						f.SetString("")
						blocked = append(blocked, partner)
					}
				}
				break
			}
		}
	}
	if len(blocked) > 0 || resolvedRequirement {
		// Property evidence is authoritative, including when an explicit current
		// requirement resolved the last conflict behind the aggregate flag.
		rule.ReviewRequired = false
	}
	sort.Strings(blocked)
	return rule, slices.Compact(blocked)
}
