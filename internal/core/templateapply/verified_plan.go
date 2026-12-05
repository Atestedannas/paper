package templateapply

import (
	"slices"
	"strings"
)

// VerifiedFormatPlan is a report projection after saved-output validation.
// It never clears unresolved properties or confirms replacement of content.
func VerifiedFormatPlan(plan []FormatPlanItem, issues []RolePlanValidationIssue) []FormatPlanItem {
	failed := map[string]bool{}
	for _, issue := range issues {
		failed[strings.ToUpper(issue.NodeID)] = true
	}
	result := append([]FormatPlanItem(nil), plan...)
	for i := range result {
		item := &result[i]
		for _, issue := range issues {
			if strings.EqualFold(issue.NodeID, item.NodeID) {
				property := issue.Property
				if property == "" {
					property = "savedOutputValidation"
				}
				if !slices.Contains(item.ReviewProperties, property) {
					item.ReviewProperties = append(slices.Clone(item.ReviewProperties), property)
				}
				item.Reason = "saved_output_validation_requires_review"
			}
		}
		if item.Role == "abstract_en" && item.RuleKey == "abstract_en" {
			item.Role = "abstract_en_title"
		}
		if !item.Apply || len(item.ReviewProperties) > 0 || failed[strings.ToUpper(item.NodeID)] || item.Flow != nil && item.Flow.ReviewRequired {
			continue
		}
		item.Reason = "resolved_properties_applied"
	}
	return result
}
