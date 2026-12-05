package service

import (
	"fmt"
	"os"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

func repairWorkflowTOCPageTabs(path string) ([]templateapply.TOCPageTabRepair, error) {
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		return nil, err
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	repairs, err := templateapply.NormalizeTOCPageTabs(path)
	if err == nil && len(repairs) > 0 {
		after, captureErr := repaircontract.CaptureStructure(path)
		err = captureErr
		if err == nil {
			if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) > 0 {
				err = fmt.Errorf("TOC page tab structure contract: %s", issues[0].Message)
			}
		}
	}
	if err != nil {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return nil, fmt.Errorf("TOC page tab repair: %v; restore: %w", err, restoreErr)
		}
		return nil, err
	}
	return repairs, nil
}

func appendTOCPageTabAudit(audit *workflowRuleAudit, repairs []templateapply.TOCPageTabRepair, nodes []paperast.Node) {
	byID := map[string]paperast.Node{}
	counts := map[string]int{}
	for _, node := range nodes {
		byID[node.NodeID] = node
		counts[node.NodeID]++
	}
	for _, repair := range repairs {
		node := byID[repair.NodeID]
		verification, reason := "pass", ""
		if counts[repair.NodeID] != 1 || node.EffectiveTabs == nil || !templateapply.TOCPageTabsVerified(*node.EffectiveTabs, repair) {
			verification = "review"
			reason = "TOC page stop did not survive final serialization"
			audit.NeedsReview = true
		}
		audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "toc.page_tab", NodeID: repair.NodeID, Source: repair, Expected: repair.Right, Actual: node.EffectiveTabs, Execution: "conflicting_page_tabs_cleared", Verification: verification, Reason: reason})
	}
}
