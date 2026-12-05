package templateprofile

import (
	"fmt"
	"strings"
)

// Only exact qualified clauses may resolve incidental sample ambiguity.
func qualifiedTOCRequirementSources(guide []paragraph) map[string]map[string]bool {
	result := map[string]map[string]bool{}
	for _, p := range guide {
		clauses, qualified := qualifiedTOCClauses(requirementText(p.Text))
		if !qualified {
			continue
		}
		for _, clause := range clauses {
			if clause.Uncertain || (clause.Role != "toc_entry" && !strings.HasPrefix(clause.Role, "toc_entry_")) {
				continue
			}
			if result[clause.Role] == nil {
				result[clause.Role] = map[string]bool{}
			}
			result[clause.Role]["explicit_requirement: "+p.Text] = true
			result[clause.Role]["explicit_requirement: "+clause.Text] = true
		}
	}
	return result
}

// qualifiedTOCClauses keeps chapter rows separate from the guide's other
// contents. A matching heading level alone does not make an appendix a chapter.
func qualifiedTOCClauses(text string) ([]normativeRequirementClause, bool) {
	const subject = "目录中的章标题行"
	if !strings.HasPrefix(text, subject) || !normativePredicate.MatchString(strings.TrimPrefix(text, subject)) {
		return nil, false
	}
	groups := strings.SplitN(strings.ReplaceAll(text, ";", "；"), "；", 2)
	chapter := normativeRequirementClauses("目录项" + strings.TrimPrefix(groups[0], subject))
	result := make([]normativeRequirementClause, 0, len(chapter))
	for _, clause := range chapter {
		if clause.Role == "toc_entry" {
			clause.Role = "toc_entry_chapter"
			clause.Text = strings.Replace(clause.Text, "目录项", subject, 1)
		}
		result = append(result, clause)
	}
	if len(groups) < 2 {
		return result, true
	}
	if !strings.HasPrefix(groups[1], "其他内容") || !normativePredicate.MatchString(strings.TrimPrefix(groups[1], "其他内容")) {
		return append(result, normativeRequirementClauses(groups[1])...), true
	}
	for _, clause := range normativeRequirementClauses("目录项" + strings.TrimPrefix(groups[1], "其他内容")) {
		if clause.Role != "toc_entry" {
			result = append(result, clause)
			continue
		}
		clause.Text = strings.Replace(clause.Text, "目录项", "其他内容", 1)
		result = append(result, clause)
		for level := 2; level <= 9; level++ {
			copy := clause
			copy.Role = fmt.Sprintf("toc_entry_%d", level)
			result = append(result, copy)
		}
	}
	return result, true
}
