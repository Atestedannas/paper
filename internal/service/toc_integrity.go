package service

import (
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func applyTOCIntegrityGate(result *workflow.RunResult, nodes []paperast.Node) int {
	issues := paperast.ValidateLinkedTOC(nodes)
	if len(issues) == 0 {
		return 0
	}
	for _, issue := range issues {
		result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.Issue{Kind: issue.Kind, Severity: "warning", Message: issue.Message, Target: issue.NodeID})
	}
	result.Status = workflow.StatusManualReview
	result.VerifyResult.Passed = false
	result.VerifyResult.ComplianceStatus = "review_required"
	result.VerifyResult.ComplianceReason = "linked TOC entries could not be independently verified against their targets"
	return len(issues)
}
