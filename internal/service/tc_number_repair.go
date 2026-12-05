package service

import (
	"fmt"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

func repairWorkflowTCNumbers(path string, source []paperast.Node) ([]paperast.TCNumberRepair, error) {
	if len(paperast.PlanTCNumberRepairs(source)) == 0 {
		return nil, nil
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	beforeXML, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	repairs, err := templateapply.ApplyTCNumberRepairs(path, source)
	if err == nil && len(repairs) > 0 {
		pkg, err = ooxmlpkg.Open(path)
		if err == nil {
			afterXML, found := pkg.Get("word/document.xml")
			if !found {
				err = fmt.Errorf("missing word/document.xml after TC repair")
			} else {
				final := paperast.ExtractDocumentXML(string(afterXML))
				var after repaircontract.StructureSnapshot
				after, err = repaircontract.CaptureStructure(path)
				if err == nil {
					if issues := repaircontract.ValidateTCNumberRepairs(before, after, source, final.Nodes, repairs); len(issues) > 0 {
						err = fmt.Errorf("TC source contract: %s", issues[0].Message)
					}
				}
				if err == nil {
					if issues := repaircontract.ValidateVisibleContentPreserved(paperast.ExtractDocumentXML(string(beforeXML)), final); len(issues) > 0 {
						err = fmt.Errorf("TC source visible-content contract: %s", issues[0].Message)
					}
				}
			}
		}
	}
	if err != nil {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return nil, fmt.Errorf("TC repair: %v; restore: %w", err, restoreErr)
		}
		return nil, err
	}
	return repairs, nil
}

func appendTCNumberRepairAudit(audit *workflowRuleAudit, repairs []paperast.TCNumberRepair, nodes []paperast.Node) {
	byID := map[string]paperast.Node{}
	counts := map[string]int{}
	for _, node := range nodes {
		byID[node.NodeID] = node
		counts[node.NodeID]++
	}
	for _, repair := range repairs {
		node := byID[repair.NodeID]
		verified := counts[repair.NodeID] == 1 && node.Numbering != nil && node.Numbering.State == "resolved" && strings.TrimRight(strings.ReplaceAll(node.Numbering.Value, "．", "."), ".、") == repair.Number
		instruction := ""
		scopeMatches := false
		if repair.Ordinal >= 0 && repair.Ordinal < len(node.TCEntries) {
			field := node.TCEntries[repair.Ordinal]
			instruction = field.Instruction
			for _, name := range field.Bookmarks {
				scopeMatches = scopeMatches || name == repair.Anchor
			}
		}
		verification, reason := "pass", ""
		if !verified || !scopeMatches || instruction != repair.AfterInstruction {
			verification = "review"
			reason = "source TC number, bookmark or native heading counter changed after repair"
			audit.NeedsReview = true
		}
		audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "toc.tc_source_number", NodeID: repair.NodeID, Source: repair, Expected: repair.AfterInstruction, Before: repair.BeforeInstruction, Written: repair.AfterInstruction, Actual: instruction, Execution: "source_tc_number_derived", Verification: verification, Reason: reason})
	}
}
