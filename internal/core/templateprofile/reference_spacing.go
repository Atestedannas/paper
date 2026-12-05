package templateprofile

// retainReferenceSpacing derives a reference-section requirement from actual
// template declarations, including resolved style/docDefaults inheritance.
// An undeclared sample is not evidence of a different requirement. Unknown
// inheritance and genuinely different declared pairs still require review.
// Keep value and unit together; never compose a pair from separate modes.
func retainReferenceSpacing(rule *StyleRule, samples []StyleRule) {
	var selected *StyleRule
	for i := range samples {
		s := &samples[i]
		for _, name := range []string{"Line", "LineRule"} {
			e := s.PropertyEvidence[name]
			if e.State == "unresolved" || e.State == "mixed" || e.Source == "invalid_or_missing_style" {
				return
			}
		}
		if s.Line == "" {
			continue
		}
		if selected != nil && (selected.Line != s.Line || referenceLineRule(*selected) != referenceLineRule(*s)) {
			rule.Line, rule.LineRule = "", ""
			rule.ReviewRequired = true
			if rule.PropertyEvidence == nil {
				rule.PropertyEvidence = map[string]PropertyEvidence{}
			}
			for _, name := range []string{"Line", "LineRule"} {
				rule.PropertyEvidence[name] = PropertyEvidence{State: "conflicting_samples", Source: "template_reference_spacing"}
			}
			return
		}
		selected = s
	}
	if selected == nil {
		return
	}
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	rule.Line, rule.LineRule = selected.Line, referenceLineRule(*selected)
	for name, value := range map[string]string{"Line": rule.Line, "LineRule": rule.LineRule} {
		e := selected.PropertyEvidence[name]
		if e.Source == "" || e.Source == "no_declaration" {
			e.Source = "template_reference_spacing"
		}
		e.Value, e.State = value, "resolved"
		rule.PropertyEvidence[name] = e
	}
	// Remove only a combination-derived review when no conflicts remain.
	if rule.SelectionEvidence == "no_observed_combination_for_independent_modes" {
		pending := false
		for _, e := range rule.PropertyEvidence {
			if e.State == "conflict" || e.State == "conflicting_samples" || e.Source == "invalid_or_missing_style" {
				pending = true
			}
		}
		if !pending {
			rule.ReviewRequired = false
		}
	}
}

func referenceLineRule(s StyleRule) string {
	if s.LineRule != "" {
		return s.LineRule
	}
	// OOXML defines auto when a line value has no inherited lineRule.
	return "auto"
}
