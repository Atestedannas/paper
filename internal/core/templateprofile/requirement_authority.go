package templateprofile

import "strings"

// IsAuthoritativeRequirement permits execution of a resolved school instruction,
// floating callout annotation, high-consensus exemplar cluster (>=70%), or user-reviewed supplement.
func IsAuthoritativeRequirement(evidence PropertyEvidence) bool {
	return evidence.State == "resolved" && (strings.HasPrefix(evidence.Source, "explicit_requirement:") ||
		strings.HasPrefix(evidence.Source, "callout_requirement:") ||
		strings.HasPrefix(evidence.Source, "exemplar_majority:") ||
		strings.HasPrefix(evidence.Source, "user_reviewed_requirement:"))
}
