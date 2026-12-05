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

func TestRealTOCPageTabRepairPreservesSelectedTemplateProperties(t *testing.T) {
	input, output := os.Getenv("PAPER_TOC_TAB_INPUT"), os.Getenv("PAPER_TOC_TAB_OUTPUT")
	if input == "" || output == "" {
		t.Skip("opt-in real TOC page tab repair")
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
	repairs, err := repairWorkflowTOCPageTabs(output)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, repair := range repairs {
		found[repair.NodeID] = true
	}
	for _, id := range []string{"p:2248DEE9", "p:13C175CA"} {
		if !found[id] {
			t.Errorf("real tab repairs lack %s", id)
		}
	}
	final, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	audit := workflowRuleAudit{}
	appendTOCPageTabAudit(&audit, repairs, final.Nodes)
	if audit.NeedsReview {
		t.Errorf("final native tab audit needs review: %+v", audit)
	}
	if template := os.Getenv("PAPER_TOC_TAB_TEMPLATE"); template != "" {
		profile, err := templateprofile.Extract(template)
		if err != nil {
			t.Fatal(err)
		}
		roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(final.Nodes))
		if issues, err := templateapply.ValidateRoleFormatPlan(t.Context(), output, profile, roles); err != nil || len(issues) != 0 {
			t.Errorf("post-tab role properties=%v, %v, want none", issues, err)
		}
	}
	if again, err := repairWorkflowTOCPageTabs(output); err != nil || len(again) != 0 {
		t.Errorf("second page tab repair=%v, %v, want none", again, err)
	}
	encoded, err := json.MarshalIndent(map[string]any{"repairs": repairs, "production_accuracy_claim": false}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".repair.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("TOC page tab repairs=%d; both References entries included; final property and structure checks passed", len(repairs))
}

func TestTOCPageTabAuditRejectsRestoredLeftStop(t *testing.T) {
	right := templateprofile.TabStop{Position: 8296, Alignment: "right", Leader: "dot"}
	repairs := []templateapply.TOCPageTabRepair{{NodeID: "p:ABC123", Right: right, Cleared: []int{960}}}
	for _, extra := range []bool{false, true} {
		stops := []templateprofile.TabStop{right}
		if extra {
			stops = append(stops, templateprofile.TabStop{Position: 960, Alignment: "left"})
		}
		audit := workflowRuleAudit{}
		appendTOCPageTabAudit(&audit, repairs, []paperast.Node{{NodeID: "p:ABC123", EffectiveTabs: &templateprofile.TabStopSet{State: "resolved", Stops: stops}}})
		if audit.NeedsReview != extra || len(audit.Entries) != 1 {
			t.Errorf("appendTOCPageTabAudit(extra left=%v)=%+v, want review=%v", extra, audit, extra)
		}
	}
}
