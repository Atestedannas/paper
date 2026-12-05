package service

import (
	"fmt"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

func repairWorkflowTOCNumbers(path string, source repaircontract.StructureSnapshot, sourceNodes []paperast.Node, roles []roleclassify.Assignment) ([]roleclassify.Assignment, []paperast.TOCNumberRepair, error) {
	current, err := paperast.Extract(path)
	if err != nil {
		return roles, nil, err
	}
	if len(paperast.PlanTOCNumberRepairs(current.Nodes)) == 0 {
		return roles, nil, nil
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		return roles, nil, err
	}
	restore := func(cause error) ([]roleclassify.Assignment, []paperast.TOCNumberRepair, error) {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return roles, nil, fmt.Errorf("TOC repair failed: %v; restore: %w", cause, restoreErr)
		}
		return roles, nil, cause
	}
	repairs, err := templateapply.ApplyTOCNumberRepairs(path, current.Nodes)
	if err == nil {
		var after repaircontract.StructureSnapshot
		after, err = repaircontract.CaptureStructure(path)
		if err == nil {
			if issues := repaircontract.ValidateStructureWithTOCNumberRepairs(source, after, sourceNodes, repairs); len(issues) > 0 {
				err = fmt.Errorf("TOC numeric repair contract: %s", issues[0].Message)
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
	xml, found := pkg.Get("word/document.xml")
	if !found {
		return restore(fmt.Errorf("missing word/document.xml after TOC repair"))
	}
	updated := paperast.ExtractDocumentXML(string(xml))
	byID := map[string]paperast.Node{}
	for _, n := range updated.Nodes {
		byID[n.NodeID] = n
	}
	changed := map[string]bool{}
	for _, r := range repairs {
		if n, ok := byID[r.NodeID]; !ok || n.TOCLinkText != r.AfterTitle {
			return restore(fmt.Errorf("TOC repair %s did not survive serialization", r.NodeID))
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

func appendTOCNumberRepairAudit(audit *workflowRuleAudit, repairs []paperast.TOCNumberRepair, nodes []paperast.Node) {
	byID := map[string]paperast.Node{}
	counts := map[string]int{}
	for _, node := range nodes {
		byID[node.NodeID] = node
		counts[node.NodeID]++
	}
	for _, repair := range repairs {
		node, found := byID[repair.NodeID]
		target := byID[repair.TargetNodeID]
		nativeMatches := target.Numbering != nil && target.Numbering.State == "resolved" && strings.TrimRight(strings.ReplaceAll(target.Numbering.Value, "．", "."), ".、") == repair.Number
		verification := "pass"
		reason := ""
		if !found || counts[repair.NodeID] != 1 || counts[repair.TargetNodeID] != 1 || !nativeMatches || node.TOCLinkText != repair.AfterTitle || len(node.HyperlinkAnchors) != 1 || node.HyperlinkAnchors[0] != repair.Anchor {
			verification = "review"
			reason = "derived TOC number did not survive final serialization"
			audit.NeedsReview = true
		}
		audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "toc.number_cache", NodeID: repair.NodeID, Source: repair, Expected: repair.AfterTitle, Before: repair.BeforeTitle, Written: repair.AfterTitle, Actual: node.TOCLinkText, Execution: "source_numbering_derived", Verification: verification, Reason: reason})
	}
}
