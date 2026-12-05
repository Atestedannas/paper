package service

import (
	"fmt"
	"strconv"

	"github.com/paper-format-checker/backend/internal/core/compliance"
	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
)

// EvaluateStructuredCompliance keeps template expectations, OOXML settings and
// rendered-PDF observations separate until the deterministic verifier compares
// them. It is deliberately read-only: repairs remain owned by FormatPlan.
func EvaluateStructuredCompliance(documentID string, ast paperast.Snapshot, rules templatecontract.RuleSet, visual *PythonVisualReport) []compliance.Result {
	return evaluateStructuredComplianceWithPlan(documentID, ast, rules, visual, nil)
}

func evaluateStructuredComplianceWithPlan(documentID string, ast paperast.Snapshot, rules templatecontract.RuleSet, visual *PythonVisualReport, plan []templateapply.FormatPlanItem) []compliance.Result {
	preserveRunSemantics := make(map[string]bool)
	for _, item := range plan {
		if item.PreserveRunSemantics {
			preserveRunSemantics[item.NodeID] = true
		}
	}
	results := make([]compliance.Result, 0)
	for _, node := range ast.Nodes {
		role := complianceRole(node)
		style, ok := templateapply.RoleStyleRequirementForAssignment(templatecontract.ExecutionProfile(nil, rules), roleclassify.Assignment{
			Role: role, Text: node.Text, LogicalLevel: node.LogicalLevel, TOCTarget: node.TOCTarget,
		})
		if !ok || node.EffectiveStyle == nil {
			continue
		}
		// Judge only properties the writer is allowed to execute. A property
		// blocked by conflicting or unresolved template evidence is preserved by
		// the role plan; reporting it as a Fix would re-downgrade the exact
		// document that plan deliberately left untouched.
		style, _ = templateprofile.ExecutableStyle(style)
		constraints := styleConstraints(style)
		var preserved []compliance.Finding
		if preserveRunSemantics[node.NodeID] {
			for _, font := range [][2]string{{"font.ascii", "FontASCII"}, {"font.east_asia", "FontEastAsia"}} {
				if templateprofile.FontSlotDefinitelyUnused(font[1], node.EffectiveStyle.RunStyles) {
					delete(constraints, font[0])
				}
			}
			if expected, ok := constraints["bold"]; ok {
				delete(constraints, "bold")
				var actual any
				if node.EffectiveStyle.BoldSet {
					actual = node.EffectiveStyle.Bold
				}
				preserved = append(preserved, compliance.Finding{Property: "bold", Expected: expected, Actual: actual,
					SourceIDs: []string{"template:" + role, "format-plan:" + node.NodeID}, Decision: compliance.Review,
					Reason: "local emphasis is preserved by the role plan; uniform bold conformity has not been verified"})
			}
		}
		if len(constraints) == 0 && len(preserved) == 0 {
			continue
		}
		result := compliance.Result{NodeID: node.NodeID, Role: role, Decision: compliance.Pass}
		if len(constraints) > 0 {
			request := evidence.CompileRuleRequest(documentID, role, "", node.NodeID, node.Text, []evidence.Item{{EvidenceID: "template:" + role, SourceType: "template_rule", SourceNodeID: role}})
			candidate := evidence.CandidateRule{RuleID: "template." + role, Role: role, Constraints: constraints, SourceEvidenceIDs: []string{"template:" + role}, Confidence: 1}
			observations := ooxmlStyleEvidence(node)
			observations = append(observations, visual.EvidenceForNode(node.NodeID)...)
			verified, err := compliance.Verify(request, candidate, observations)
			if err != nil {
				continue
			}
			result = verified
		}
		result.Findings = append(result.Findings, preserved...)
		if len(preserved) > 0 && result.Decision != compliance.Fix {
			result.Decision = compliance.Review
		}
		results = append(results, result)
	}
	results = append(results, evaluatePageSetupCompliance(rules.PageSetup, ast.Sections)...)
	return results
}

// evaluatePageSetupCompliance is deliberately independent of paragraph roles:
// paper size and margins are section properties in OOXML, not OCR deductions.
func evaluatePageSetupCompliance(expected templateprofile.PageSetupRule, actual []paperast.PageSection) []compliance.Result {
	checks := []struct {
		property string
		expected string
		actual   func(paperast.PageSection) string
	}{
		{"page_width_twips", expected.PageWidthTwips, func(s paperast.PageSection) string { return s.PageWidthTwips }},
		{"page_height_twips", expected.PageHeightTwips, func(s paperast.PageSection) string { return s.PageHeightTwips }},
		{"margin_top_twips", expected.MarginTopTwips, func(s paperast.PageSection) string { return s.MarginTopTwips }},
		{"margin_right_twips", expected.MarginRightTwips, func(s paperast.PageSection) string { return s.MarginRightTwips }},
		{"margin_bottom_twips", expected.MarginBottomTwips, func(s paperast.PageSection) string { return s.MarginBottomTwips }},
		{"margin_left_twips", expected.MarginLeftTwips, func(s paperast.PageSection) string { return s.MarginLeftTwips }},
		{"header_margin_twips", expected.HeaderMarginTwips, func(s paperast.PageSection) string { return s.HeaderMarginTwips }},
		{"footer_margin_twips", expected.FooterMarginTwips, func(s paperast.PageSection) string { return s.FooterMarginTwips }},
		{"orientation", expected.Orientation, func(s paperast.PageSection) string { return s.Orientation }},
	}
	if len(actual) == 0 {
		for _, check := range checks {
			if check.expected != "" {
				return []compliance.Result{{NodeID: "section:missing", Role: "page_setup", Decision: compliance.Fix, Findings: []compliance.Finding{{Property: check.property, Expected: check.expected, Decision: compliance.Fix, Reason: "document has no OOXML section properties"}}}}
			}
		}
		return nil
	}
	results := make([]compliance.Result, 0, len(actual))
	for _, section := range actual {
		result := compliance.Result{NodeID: section.ID, Role: "page_setup", Decision: compliance.Pass}
		for _, check := range checks {
			if check.expected == "" {
				continue
			}
			got := check.actual(section)
			finding := compliance.Finding{Property: check.property, Expected: check.expected, Actual: got, SourceIDs: []string{"template:page_setup", "ooxml:" + section.ID + ":" + check.property}, Decision: compliance.Pass}
			if got != check.expected {
				finding.Decision, finding.Reason = compliance.Fix, "OOXML section value differs from template"
				result.Decision = compliance.Fix
			}
			result.Findings = append(result.Findings, finding)
		}
		if len(result.Findings) > 0 {
			results = append(results, result)
		}
	}
	return results
}

func complianceRole(node paperast.Node) string {
	if node.SemanticRole == "heading" && node.LogicalLevel > 0 {
		return "heading_" + strconv.Itoa(node.LogicalLevel)
	}
	if node.SemanticRole == "body_paragraph" {
		return "body"
	}
	return node.SemanticRole
}

func styleConstraints(style templateprofile.StyleRule) map[string]any {
	constraints := map[string]any{}
	if style.FontEastAsia != "" {
		constraints["font.east_asia"] = style.FontEastAsia
	}
	if style.FontASCII != "" {
		constraints["font.ascii"] = style.FontASCII
	}
	if halfPoints, err := strconv.ParseFloat(style.FontSizeHalfPt, 64); err == nil && halfPoints > 0 {
		constraints["size_pt"] = halfPoints / 2
	}
	if style.Alignment != "" {
		constraints["alignment"] = style.Alignment
	}
	if style.BoldSet {
		constraints["bold"] = style.Bold
	}
	if points, ok := twipsToPoints(style.BeforeTwips); ok {
		constraints["spacing_before_pt"] = points
	}
	if points, ok := twipsToPoints(style.AfterTwips); ok {
		constraints["spacing_after_pt"] = points
	}
	if style.LineRule != "" {
		constraints["line_rule"] = style.LineRule
		if (style.LineRule == "exact" || style.LineRule == "atLeast") && style.Line != "" {
			if points, ok := twipsToPoints(style.Line); ok {
				constraints["line_spacing_pt"] = points
			}
		}
	}
	if style.FirstLineChars != "" {
		if chars, err := strconv.Atoi(style.FirstLineChars); err == nil {
			constraints["first_line_chars"] = chars
		}
	}
	if value, err := strconv.Atoi(style.LeftTwips); err == nil {
		constraints["left_twips"] = value
	}
	if value, err := strconv.Atoi(style.RightTwips); err == nil {
		constraints["right_twips"] = value
	}
	if value, err := strconv.Atoi(style.LeftChars); err == nil {
		constraints["left_chars"] = value
	}
	if value, err := strconv.Atoi(style.RightChars); err == nil {
		constraints["right_chars"] = value
	}
	if value, err := strconv.Atoi(style.HangingTwips); err == nil {
		constraints["hanging_twips"] = value
	}
	if value, err := strconv.Atoi(style.HangingChars); err == nil {
		constraints["hanging_chars"] = value
	}
	for _, pair := range [][2]string{{"left_chars", "left_twips"}, {"right_chars", "right_twips"}, {"hanging_chars", "hanging_twips"}} {
		if _, ok := constraints[pair[0]]; ok {
			delete(constraints, pair[1])
		}
	}
	if style.HangingChars != "" || style.HangingTwips != "" {
		delete(constraints, "first_line_chars")
	}
	return constraints
}

func ooxmlStyleEvidence(node paperast.Node) []evidence.Item {
	style := node.EffectiveStyle
	items := make([]evidence.Item, 0, 7)
	if style.FontEastAsia != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":east_asia", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "font.east_asia", RawValue: style.FontEastAsia, Confidence: .99})
	}
	if style.FontASCII != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":ascii", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "font.ascii", RawValue: style.FontASCII, Confidence: .99})
	}
	if halfPoints, err := strconv.ParseFloat(style.FontSizeHalfPt, 64); err == nil && halfPoints > 0 {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":size", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "size_pt", RawValue: halfPoints, RawUnit: "half_point", Normalized: halfPoints / 2, Unit: "pt", Confidence: .99})
	}
	if style.Alignment != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":alignment", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "alignment", RawValue: style.Alignment, Confidence: .99})
	}
	if style.BoldSet {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":bold", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "bold", RawValue: style.Bold, Confidence: .99})
	}
	if points, ok := twipsToPoints(style.BeforeTwips); ok {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":before", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "spacing_before_pt", RawValue: style.BeforeTwips, RawUnit: "twips", Normalized: points, Unit: "pt"})
	}
	if points, ok := twipsToPoints(style.AfterTwips); ok {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":after", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "spacing_after_pt", RawValue: style.AfterTwips, RawUnit: "twips", Normalized: points, Unit: "pt"})
	}
	if style.LineRule != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":line-rule", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "line_rule", RawValue: style.LineRule})
		if (style.LineRule == "exact" || style.LineRule == "atLeast") && style.Line != "" {
			if points, ok := twipsToPoints(style.Line); ok {
				items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":line", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "line_spacing_pt", RawValue: style.Line, RawUnit: "twips", Normalized: points, Unit: "pt"})
			}
		}
	}
	if style.FirstLineChars != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":first-line-chars", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "first_line_chars", RawValue: style.FirstLineChars, Confidence: .99})
	}
	if style.LeftTwips != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":left_twips", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "left_twips", RawValue: style.LeftTwips, Confidence: .99})
	}
	if style.RightTwips != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":right_twips", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "right_twips", RawValue: style.RightTwips, Confidence: .99})
	}
	if style.LeftChars != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":left_chars", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "left_chars", RawValue: style.LeftChars, Confidence: .99})
	}
	if style.RightChars != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":right_chars", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "right_chars", RawValue: style.RightChars, Confidence: .99})
	}
	if style.HangingTwips != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":hanging_twips", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "hanging_twips", RawValue: style.HangingTwips, Confidence: .99})
	}
	if style.HangingChars != "" {
		items = append(items, evidence.Item{EvidenceID: "ooxml:" + node.NodeID + ":hanging_chars", SourceType: "ooxml_observation", SourceNodeID: node.NodeID, Property: "hanging_chars", RawValue: style.HangingChars, Confidence: .99})
	}
	return items
}

func twipsToPoints(value string) (float64, bool) {
	twips, err := strconv.ParseFloat(value, 64)
	return twips / 20, err == nil && twips >= 0
}

func appendStructuredComplianceWarnings(result *verify.Result, decisions []compliance.Result) {
	if result == nil {
		return
	}
	for _, decision := range decisions {
		if decision.Decision == compliance.Pass {
			continue
		}
		for _, finding := range decision.Findings {
			if finding.Decision == compliance.Pass {
				continue
			}
			result.Warnings = append(result.Warnings, verify.Issue{
				Kind: "structured_compliance_" + finding.Decision, Severity: "warning", Target: decision.NodeID,
				Message: fmt.Sprintf("%s: expected %v, actual %v (%s)", finding.Property, finding.Expected, finding.Actual, finding.Reason),
			})
		}
	}
}

// structuredComplianceHasFix reports a confirmed OOXML mismatch. Review-only
// findings (notably PDF font substitution) remain diagnostic and do not by
// themselves downgrade a document that is otherwise verified.
func structuredComplianceHasFix(decisions []compliance.Result) bool {
	for _, decision := range decisions {
		if decision.Decision == compliance.Fix {
			return true
		}
		for _, finding := range decision.Findings {
			if finding.Decision == compliance.Fix {
				return true
			}
		}
	}
	return false
}
