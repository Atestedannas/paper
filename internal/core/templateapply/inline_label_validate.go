package templateapply

import (
	"html"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// compareInlineLabelStyle verifies character formatting on each side of the
// same prefix boundary the writer uses. Paragraph properties remain separate.
func compareInlineLabelStyle(item FormatPlanItem, profile *templateprofile.Profile, raw string, bodyRule, actual templateprofile.StyleRule) ([]RolePlanValidationIssue, bool) {
	var prefixes []string
	labelRole := item.Role
	switch item.Role {
	case "keywords_en":
		prefixes = []string{"Key words:", "Keywords:"}
	case "keywords_cn":
		prefixes = []string{"关键词：", "关键词:"}
	case "abstract_en":
		prefixes = []string{"Abstract:"}
	case "abstract_cn", "abstract_body":
		prefixes = []string{"摘要：", "摘要:"}
		labelRole = "abstract_cn"
	default:
		return nil, false
	}
	labelRule, exists := profile.Styles[labelRole]
	if !exists && labelRole == "abstract_cn" {
		labelRule, exists = profile.Styles["abstract_title"]
	}
	if !exists {
		return nil, false
	}
	text := strings.TrimLeftFunc(extractParagraphText(raw), unicode.IsSpace)
	prefix := ""
	for _, candidate := range prefixes {
		if strings.HasPrefix(text, candidate) {
			prefix = candidate
			break
		}
	}
	if prefix == "" {
		return nil, false
	}
	_, boundary := inlineLabelPrefix(raw, prefix)
	if boundary == 0 {
		return []RolePlanValidationIssue{validationIssue(item, "inlineLabelBoundary", "adjacent_plain_text_prefix", "requires_review")}, true
	}
	var issues []RolePlanValidationIssue
	index, offset := 0, 0
	for _, run := range runPattern.FindAllString(raw, -1) {
		var visible strings.Builder
		for _, match := range rolePlanRunTextPattern.FindAllStringSubmatch(run, -1) {
			visible.WriteString(html.UnescapeString(match[1]))
		}
		runText := visible.String()
		start := offset
		offset += len(runText)
		if strings.TrimSpace(runText) == "" {
			continue
		}
		if index >= len(actual.RunStyles) || actual.RunStyles[index].Text != strings.TrimSpace(runText) {
			return append(issues, validationIssue(item, "inlineRunEvidence", "resolved_visible_runs", "missing_or_ambiguous")), true
		}
		observed := actual.RunStyles[index]
		index++
		labelBytes := max(0, min(len(runText), boundary-start))
		for _, span := range []struct {
			name string
			text string
			rule templateprofile.StyleRule
		}{{"label", runText[:labelBytes], labelRule}, {"body", runText[labelBytes:], bodyRule}} {
			if strings.TrimSpace(span.text) == "" {
				continue
			}
			observed.Text = span.text
			style := observed.Style
			style.RunStyles = []templateprofile.ResolvedRun{observed}
			spanItem := item
			// Character observations must not assert unused font slots.
			spanItem.PreserveRunSemantics = true
			for _, issue := range compareRoleStyle(spanItem, inlineRunRule(span.rule), style) {
				issue.Property = span.name + "." + issue.Property
				issues = append(issues, issue)
			}
		}
	}
	if index != len(actual.RunStyles) {
		issues = append(issues, validationIssue(item, "inlineRunEvidence", "all_visible_runs", "unmatched_resolved_run"))
	}
	return issues, true
}

func inlineRunRule(rule templateprofile.StyleRule) templateprofile.StyleRule {
	return templateprofile.StyleRule{
		FontEastAsia: rule.FontEastAsia, FontASCII: rule.FontASCII, FontHAnsi: rule.FontHAnsi, FontCS: rule.FontCS,
		FontSizeHalfPt: rule.FontSizeHalfPt, ComplexSizeHalfPt: rule.ComplexSizeHalfPt,
		Bold: rule.Bold, BoldSet: rule.BoldSet, BoldEvidence: rule.BoldEvidence,
		Italic: rule.Italic, ItalicSet: rule.ItalicSet, ItalicEvidence: rule.ItalicEvidence,
		PropertyEvidence: rule.PropertyEvidence,
	}
}
