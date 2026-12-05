package templatecontract

import (
	"fmt"
	"strconv"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// ApplyCandidateRule is the Go-side gate between an LLM proposal and the
// executable contract. It intentionally supports only known StyleRule fields.
// Callers must persist/review the returned candidate evidence before marking a
// rule set confirmed.
func ApplyCandidateRule(rules RuleSet, request evidence.Request, candidate evidence.CandidateRule) (RuleSet, error) {
	var err error
	candidate, err = evidence.NormalizeRuleCandidate(candidate)
	if err != nil {
		return rules, err
	}
	if err := evidence.ValidateRuleCandidate(request, candidate); err != nil {
		return rules, err
	}
	if rules.Styles == nil {
		rules.Styles = map[string]templateprofile.StyleRule{}
	}
	if rules.Sections == nil {
		rules.Sections = map[string]templateprofile.SectionRule{}
	}
	style := rules.Styles[candidate.Role]
	style.Label = candidate.Role
	for key, value := range candidate.Constraints {
		switch key {
		case "font":
			if font, ok := value.(map[string]any); ok {
				if v, ok := font["east_asia"]; ok {
					style.FontEastAsia = fmt.Sprint(v)
				}
				if v, ok := font["ascii"]; ok {
					style.FontASCII = fmt.Sprint(v)
				}
			}
		case "font.east_asia":
			style.FontEastAsia = fmt.Sprint(value)
		case "font.ascii":
			style.FontASCII = fmt.Sprint(value)
		case "size_pt":
			style.FontSizeHalfPt = strconv.Itoa(int(mustNumber(value) * 2))
		case "alignment":
			style.Alignment = fmt.Sprint(value)
		case "spacing_before_pt":
			style.BeforeTwips = strconv.Itoa(int(mustNumber(value) * 20))
		case "spacing_after_pt":
			style.AfterTwips = strconv.Itoa(int(mustNumber(value) * 20))
		case "line_spacing_pt":
			style.Line = strconv.Itoa(int(mustNumber(value) * 20))
		case "line_rule":
			style.LineRule = fmt.Sprint(value)
		case "bold":
			style.Bold, _ = value.(bool)
			style.BoldSet = true
		case "first_line_chars":
			style.FirstLineChars = strconv.Itoa(int(mustNumber(value)))
		case "page_break_before":
			section := rules.Sections[candidate.Role]
			section.Label = candidate.Role
			section.PageBreakBefore, _ = value.(bool)
			rules.Sections[candidate.Role] = section
		}
	}
	rules.Styles[candidate.Role] = style
	if rules.Evidence == nil {
		rules.Evidence = map[string]string{}
	}
	rules.Evidence["candidate."+candidate.RuleID] = "deepseek:" + fmt.Sprint(candidate.SourceEvidenceIDs)
	return rules, nil
}

func mustNumber(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case string:
		n, _ := strconv.ParseFloat(v, 64)
		return n
	default:
		panic("validated numeric candidate constraint has invalid type")
	}
}
