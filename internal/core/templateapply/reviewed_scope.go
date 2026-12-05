package templateapply

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func reviewedStyleKeyForAssignment(profile *templateprofile.Profile, assignment roleclassify.Assignment) string {
	if profile == nil || profile.ReviewedRequirements == nil {
		return ""
	}
	for _, rule := range profile.ReviewedRequirements.Rules {
		if rule.NodeID == "" || rule.NodeID != assignment.NodeID || rule.Role != assignment.Role || rule.TextSHA256 == "" {
			continue
		}
		digest := sha256.Sum256([]byte(assignment.Text))
		if hex.EncodeToString(digest[:]) != rule.TextSHA256 {
			continue
		}
		if _, exists := profile.Styles[rule.RuleKey]; exists {
			return rule.RuleKey
		}
	}
	return ""
}
