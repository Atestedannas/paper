package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestTOCIntegrityGateBlocksFalseVerifiedPass(t *testing.T) {
	result := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
	nodes := []paperast.Node{{NodeID: "toc", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: "Methods", HyperlinkAnchors: []string{"missing"}}}
	got := applyTOCIntegrityGate(&result, nodes)
	if got != 1 || result.Status != workflow.StatusManualReview || result.VerifyResult.Passed || result.VerifyResult.ComplianceStatus != "review_required" || len(result.VerifyResult.RepairableIssues) != 1 {
		t.Errorf("applyTOCIntegrityGate(broken link)=%d, %+v, want one issue and manual review", got, result)
	}
	clean := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
	if got := applyTOCIntegrityGate(&clean, nil); got != 0 || !clean.VerifyResult.Passed || clean.Status != workflow.StatusVerifiedPass {
		t.Errorf("applyTOCIntegrityGate(no TOC)=%d, %+v, want unchanged pass", got, clean)
	}
}
