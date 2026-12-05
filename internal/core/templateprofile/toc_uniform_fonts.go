package templateprofile

import (
	"maps"
	"reflect"
	"strings"
)

// ExplicitUniformTOCFonts derives missing levels 2–9 from explicit common font
// and paired line requirements, never the first level's observed geometry.
func ExplicitUniformTOCFonts(base StyleRule, key string) (StyleRule, bool) {
	level := strings.TrimPrefix(key, "toc_entry_")
	if !strings.HasPrefix(key, "toc_entry_") || len(level) != 1 || level[0] < '2' || level[0] > '9' {
		return StyleRule{}, false
	}
	rule := StyleRule{Label: key, SelectionEvidence: "explicit_uniform_toc_font_requirements", PropertyEvidence: map[string]PropertyEvidence{}}
	from, to := reflect.ValueOf(base), reflect.ValueOf(&rule).Elem()
	found := false
	for _, name := range []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontSizeHalfPt", "FontEastAsiaTheme", "FontASCIITheme", "FontHAnsiTheme"} {
		evidence := base.PropertyEvidence[name]
		if !strings.HasPrefix(evidence.Source, "explicit_requirement:") || strings.TrimSpace(strings.TrimPrefix(evidence.Source, "explicit_requirement:")) == "" {
			continue
		}
		value := from.FieldByName(name).String()
		switch evidence.State {
		case "resolved":
			if evidence.Value != value {
				continue
			}
		case "conflict", "conflicting_samples", "mixed", "unresolved":
			// ExecutableStyle must see the original blocked-property evidence.
		default:
			continue
		}
		to.FieldByName(name).SetString(value)
		rule.PropertyEvidence[name] = evidence
		found = found || evidence.State == "resolved" && strings.TrimSpace(value) != ""
	}
	line, mode := base.PropertyEvidence["Line"], base.PropertyEvidence["LineRule"]
	explicit := func(evidence PropertyEvidence) bool {
		return strings.HasPrefix(evidence.Source, "explicit_requirement:") && strings.TrimSpace(strings.TrimPrefix(evidence.Source, "explicit_requirement:")) != ""
	}
	if explicit(line) && explicit(mode) && line.State == "resolved" && mode.State == "resolved" && line.Value == base.Line && mode.Value == base.LineRule && base.Line != "" && (base.LineRule == "exact" || base.LineRule == "auto" || base.LineRule == "atLeast") {
		rule.Line, rule.LineRule = base.Line, base.LineRule
		rule.PropertyEvidence["Line"], rule.PropertyEvidence["LineRule"] = line, mode
		found = true
	} else if explicit(line) || explicit(mode) {
		for _, name := range []string{"Line", "LineRule"} {
			evidence := base.PropertyEvidence[name]
			if evidence.State != "conflict" && evidence.State != "conflicting_samples" {
				evidence = PropertyEvidence{State: "unresolved", Source: "incomplete_explicit_toc_line_pair"}
			}
			rule.PropertyEvidence[name] = evidence
		}
	}
	return rule, found
}

// Common prose requirements apply to observed levels too. More specific
// explicit level requirements and every observed geometry remain separate.
func applyUniformTOCRequirements(profile *Profile) {
	for key, style := range profile.Styles {
		common, _ := ExplicitUniformTOCFonts(profile.Styles["toc_entry"], key)
		if len(common.PropertyEvidence) == 0 {
			continue
		}
		style.PropertyEvidence = maps.Clone(style.PropertyEvidence)
		if style.PropertyEvidence == nil {
			style.PropertyEvidence = map[string]PropertyEvidence{}
		}
		from, to := reflect.ValueOf(common), reflect.ValueOf(&style).Elem()
		for name, evidence := range common.PropertyEvidence {
			if !strings.HasPrefix(evidence.Source, "explicit_requirement:") || strings.HasPrefix(style.PropertyEvidence[name].Source, "explicit_requirement:") {
				continue
			}
			to.FieldByName(name).SetString(from.FieldByName(name).String())
			style.PropertyEvidence[name] = evidence
		}
		profile.Styles[key] = style
	}
}
