package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRealTCNumbersAreCorrectInSourceAndCache(t *testing.T) {
	input, output, authority := os.Getenv("PAPER_TC_INPUT"), os.Getenv("PAPER_TC_OUTPUT"), os.Getenv("PAPER_TC_SOURCE")
	if input == "" || output == "" || authority == "" {
		t.Skip("opt-in source TC number repair")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, data, 0600); err != nil {
		t.Fatal(err)
	}
	source, err := paperast.Extract(authority)
	if err != nil {
		t.Fatal(err)
	}
	repairs, err := repairWorkflowTCNumbers(output, source.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(repairs) != 4 {
		t.Fatalf("real TC repairs=%+v, want four source corrections", repairs)
	}
	final, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	if plan := paperast.PlanTCNumberRepairs(final.Nodes); len(plan) != 0 {
		t.Errorf("source TC numbers remain stale: %+v", plan)
	}
	issues := paperast.ValidateLinkedTOC(final.Nodes)
	if len(issues) != 1 || issues[0].Kind != "toc_duplicate_tc_heading_label" {
		t.Errorf("final TOC issues=%+v, want only independently identified duplicate TC/heading label", issues)
	}
	audit := workflowRuleAudit{}
	appendTCNumberRepairAudit(&audit, repairs, final.Nodes)
	if audit.NeedsReview {
		t.Error("authorized TC source numbers did not survive final audit")
	}
	if template := os.Getenv("PAPER_TC_TEMPLATE"); template != "" {
		profile, err := templateprofile.Extract(template)
		if err != nil {
			t.Fatal(err)
		}
		roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(final.Nodes))
		if issues, err := templateapply.ValidateRoleFormatPlan(t.Context(), output, profile, roles); err != nil || len(issues) != 0 {
			t.Errorf("post-TC role format issues=%v, %v, want none", issues, err)
		}
	}
	if again, err := repairWorkflowTCNumbers(output, source.Nodes); err != nil || len(again) != 0 {
		t.Errorf("source TC second repair=%v, %v, want none", again, err)
	}
	encoded, err := json.MarshalIndent(map[string]any{"repairs": repairs, "remaining_toc_issues": issues, "production_accuracy_claim": false}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".repair.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("source TC fixes=%d; remaining semantic TOC issues=%d", len(repairs), len(issues))
}

func TestTCNumberAuditRejectsAStaleSourceInstruction(t *testing.T) {
	repair := paperast.TCNumberRepair{NodeID: "p:ABC123", Anchor: "english", Ordinal: 0, Number: "2.3", BeforeInstruction: `TC "1.5 Conclusion" \f C \l 2`, AfterInstruction: `TC "2.3 Conclusion" \f C \l 2`}
	for _, instruction := range []string{repair.AfterInstruction, repair.BeforeInstruction} {
		node := paperast.Node{NodeID: repair.NodeID, Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "2.3"}, TCEntries: []paperast.TCEntry{{Instruction: instruction, Bookmarks: []string{"english"}}}}
		audit := workflowRuleAudit{}
		appendTCNumberRepairAudit(&audit, []paperast.TCNumberRepair{repair}, []paperast.Node{node})
		if audit.NeedsReview != (instruction != repair.AfterInstruction) || len(audit.Entries) != 1 {
			t.Errorf("TC audit(%q)=%+v, want source instruction checked", instruction, audit)
		}
	}
}
