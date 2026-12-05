package service

import (
	"context"
	"fmt"
	"os"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

func repairWorkflowNumberedMath(ctx context.Context, path string, roles []roleclassify.Assignment) ([]roleclassify.Assignment, []templateapply.NumberedMathSplit, error) {
	backup, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read numbered-math repair backup: %w", err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, nil, err
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, nil, fmt.Errorf("numbered-math repair has no main document")
	}
	preflight, err := templateapply.PlanNumberedMathSplits(string(document), roles)
	if err != nil || len(preflight) == 0 {
		return roles, nil, err
	}
	before, err := paperast.Extract(path)
	if err != nil {
		return nil, nil, fmt.Errorf("capture pre-split math content: %w", err)
	}
	structure, err := repaircontract.CaptureStructure(path)
	if err != nil {
		return nil, nil, err
	}
	plan, err := templateapply.SplitTrailingNumberedMath(ctx, path, roles)
	if err != nil || len(plan) == 0 {
		return roles, nil, err
	}
	var after paperast.Snapshot
	if err = templateapply.ValidateNumberedMathSplits(path, plan); err == nil {
		after, err = paperast.Extract(path)
	}
	if err == nil {
		if issues := repaircontract.ValidateVisibleContentPreserved(before, after); len(issues) != 0 {
			err = fmt.Errorf("numbered-math split changed visible content: %v", issues)
		}
	}
	if err == nil {
		var saved repaircontract.StructureSnapshot
		saved, err = repaircontract.CaptureStructure(path)
		if err == nil {
			if issues := repaircontract.ValidateStructurePreserved(structure, saved); len(issues) != 0 {
				err = fmt.Errorf("numbered-math split changed protected structures: %v", issues)
			}
		}
	}
	if err != nil {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return nil, nil, fmt.Errorf("numbered-math split: %v; restore: %w", err, restoreErr)
		}
		return nil, nil, err
	}
	updated := append([]roleclassify.Assignment(nil), roles...)
	newIDs := map[string]bool{}
	for _, split := range plan {
		newIDs[split.FormulaNodeID] = true
	}
	for _, node := range after.Nodes {
		if newIDs[node.NodeID] {
			updated = append(updated, roleclassify.Assignment{NodeID: node.NodeID, Role: "formula", Text: node.Text, Index: node.Index, Trusted: true, Confidence: 1, Evidence: []string{"ooxml:omml_formula", "repair:split_terminal_numbered_math"}})
		}
	}
	return updated, plan, nil
}

func appendNumberedMathSplitAudit(audit *workflowRuleAudit, path string, plan []templateapply.NumberedMathSplit) {
	if len(plan) == 0 {
		return
	}
	err := templateapply.ValidateNumberedMathSplits(path, plan)
	for _, split := range plan {
		verification, reason := "pass", "saved prose/formula identities and original OMML verified"
		if err != nil {
			verification, reason = "fail", err.Error()
		}
		audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "layout.numbered_equation_paragraph_split", NodeID: split.BodyNodeID, Source: split, Expected: split.FormulaNodeID, Execution: "writer_observed", Verification: verification, Reason: reason})
		audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "layout.numbered_equation_rendering", NodeID: split.FormulaNodeID, Source: split, Execution: "skipped", Verification: "review", Reason: "equation placement, numbering and downstream pagination require rendered review"})
		audit.NeedsReview = true
	}
}
