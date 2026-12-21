package service

import (
	"fmt"
	"os"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

func repairWorkflowTOCTitles(path string, roles []roleclassify.Assignment) ([]roleclassify.Assignment, []paperast.TOCTitleRepair, error) {
	current, err := paperast.Extract(path)
	if err != nil {
		return roles, nil, err
	}
	if len(paperast.PlanTOCTitleRepairs(current.Nodes)) == 0 {
		return roles, nil, nil
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		return roles, nil, err
	}
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		return roles, nil, err
	}
	restore := func(cause error) ([]roleclassify.Assignment, []paperast.TOCTitleRepair, error) {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return roles, nil, fmt.Errorf("TOC title repair failed: %v; restore: %w", cause, restoreErr)
		}
		return roles, nil, cause
	}
	repairs, err := templateapply.ApplyTOCTitleRepairs(path, current.Nodes)
	if err == nil {
		var after repaircontract.StructureSnapshot
		after, err = repaircontract.CaptureStructure(path)
		if err == nil {
			if issues := repaircontract.ValidateStructureWithTOCTitleRepairs(before, after, current.Nodes, repairs); len(issues) > 0 {
				err = fmt.Errorf("TOC title punctuation repair contract: %s", issues[0].Message)
			}
		}
	}
	if err != nil {
		return restore(err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return restore(err)
	}
	xmlBytes, found := pkg.Get("word/document.xml")
	if !found {
		return restore(fmt.Errorf("missing word/document.xml after TOC title repair"))
	}
	updated := paperast.ExtractDocumentXML(string(xmlBytes))
	byID := map[string]paperast.Node{}
	for _, n := range updated.Nodes {
		byID[n.NodeID] = n
	}
	changed := map[string]bool{}
	for _, r := range repairs {
		if n, ok := byID[r.NodeID]; !ok || n.TOCLinkText != r.AfterTitle {
			return restore(fmt.Errorf("TOC title repair %s did not survive serialization", r.NodeID))
		}
		changed[r.NodeID] = true
	}
	result := append([]roleclassify.Assignment(nil), roles...)
	for i := range result {
		if changed[result[i].NodeID] {
			n := byID[result[i].NodeID]
			result[i].Text = n.Text
			result[i].TOCIdentity = paperast.TOCEntryIdentity(n)
		}
	}
	return result, repairs, nil
}

func appendTOCTitleRepairAudit(audit *workflowRuleAudit, repairs []paperast.TOCTitleRepair, nodes []paperast.Node) {
	if audit == nil {
		return
	}
	byID := map[string]paperast.Node{}
	counts := map[string]int{}
	for _, node := range nodes {
		byID[node.NodeID] = node
		counts[node.NodeID]++
	}
	for _, repair := range repairs {
		node, found := byID[repair.NodeID]
		target, targetFound := byID[repair.TargetNodeID]
		verification := "pass"
		reason := ""
		if !found || !targetFound ||
			counts[repair.NodeID] != 1 || counts[repair.TargetNodeID] != 1 ||
			target.Text != repair.SourceTitle ||
			node.TOCLinkText != repair.AfterTitle ||
			len(node.HyperlinkAnchors) != 1 || node.HyperlinkAnchors[0] != repair.Anchor {
			verification = "review"
			reason = "synced TOC title punctuation did not survive final serialization"
			audit.NeedsReview = true
		}
		audit.Entries = append(audit.Entries, workflowRuleTrace{
			RuleID:       "toc.title_cache",
			NodeID:       repair.NodeID,
			Source:       repair,
			Expected:     repair.AfterTitle,
			Before:       repair.BeforeTitle,
			Written:      repair.AfterTitle,
			Actual:       node.TOCLinkText,
			Execution:    "source_heading_punctuation_synced",
			Verification: verification,
			Reason:       reason,
		})
	}
}
