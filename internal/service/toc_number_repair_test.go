package service

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRealTOCNumberRepairRollsBackWithoutSourceAuthorization(t *testing.T) {
	input := os.Getenv("PAPER_TOC_NUMBER_REPAIR_INPUT")
	if input == "" {
		t.Skip("opt-in real TOC rollback")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	before, err := repaircontract.CaptureStructure(input)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rollback.docx")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repairWorkflowTOCNumbers(path, before, nil, nil); err == nil {
		t.Fatal("repairWorkflowTOCNumbers(without original source authority)=nil, want rejection")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, after) {
		t.Error("rejected repair changed DOCX bytes, want exact rollback")
	}
}

func TestRealTOCNumbersRepairFromSourceHeadings(t *testing.T) {
	input, output := os.Getenv("PAPER_TOC_NUMBER_REPAIR_INPUT"), os.Getenv("PAPER_TOC_NUMBER_REPAIR_OUTPUT")
	if input == "" || output == "" {
		t.Skip("opt-in real generated TOC repair")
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
	authority := input
	if original := os.Getenv("PAPER_TOC_NUMBER_REPAIR_SOURCE"); original != "" {
		authority = original
	}
	source, err := paperast.Extract(authority)
	if err != nil {
		t.Fatal(err)
	}
	before, err := repaircontract.CaptureStructure(authority)
	if err != nil {
		t.Fatal(err)
	}
	roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(source.Nodes))
	updated, repairs, err := repairWorkflowTOCNumbers(output, before, source.Nodes, roles)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"p:2D334EE5": "2.3", "p:6DBE5580": "3.4", "p:7F21C64D": "4.5", "p:18B55244": "4.4"}
	if len(repairs) != len(want) {
		t.Fatalf("real repairs=%+v, want four source-grounded numeric changes", repairs)
	}
	for _, r := range repairs {
		if want[r.NodeID] != r.Number {
			t.Errorf("real repair=%+v, want number %s", r, want[r.NodeID])
		}
	}
	final, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	issues := paperast.ValidateLinkedTOC(final.Nodes)
	for _, issue := range issues {
		if strings.Contains(issue.Kind, "number") {
			t.Errorf("numeric issue remains: %+v", issue)
		}
	}
	after, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructureWithTOCNumberRepairs(before, after, source.Nodes, repairs); len(issues) != 0 {
		t.Errorf("real derived structure contract=%v, want none", issues)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(source, final); len(issues) != 0 {
		t.Errorf("real content preservation=%v, want none", issues)
	}
	for _, a := range updated {
		for _, r := range repairs {
			if a.NodeID == r.NodeID && !strings.Contains(a.TOCIdentity, r.AfterTitle) {
				t.Errorf("repaired assignment %s identity=%q, want %s", a.NodeID, a.TOCIdentity, r.AfterTitle)
			}
		}
	}
	if template := os.Getenv("PAPER_TOC_NUMBER_REPAIR_TEMPLATE"); template != "" {
		profile, err := templateprofile.Extract(template)
		if err != nil {
			t.Fatal(err)
		}
		if issues, err := templateapply.ValidateRoleFormatPlan(t.Context(), output, profile, updated); err != nil || len(issues) != 0 {
			t.Errorf("post-numbering role format validation=%v, %v, want none", issues, err)
		}
	}
	report := map[string]any{"repairs": repairs, "remaining_toc_issues": issues, "production_accuracy_claim": false}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".repair.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("repaired %d generated prefixes; remaining TOC review issues=%d", len(repairs), len(issues))
}

func TestTOCNumberRepairAuditCannotCertifyAStaleTitle(t *testing.T) {
	repairs := []paperast.TOCNumberRepair{{NodeID: "p:ABC123", TargetNodeID: "p:ABC456", Anchor: "target", BeforeTitle: "1.5 Conclusion", AfterTitle: "2.3 Conclusion", Number: "2.3"}}
	for _, title := range []string{"2.3 Conclusion", "1.5 Conclusion"} {
		audit := workflowRuleAudit{}
		appendTOCNumberRepairAudit(&audit, repairs, []paperast.Node{{NodeID: "p:ABC123", TOCLinkText: title, HyperlinkAnchors: []string{"target"}}, {NodeID: "p:ABC456", Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "2.3"}}})
		wantReview := title != "2.3 Conclusion"
		if len(audit.Entries) != 1 || audit.NeedsReview != wantReview || audit.Entries[0].Verification == "pass" && wantReview {
			t.Errorf("appendTOCNumberRepairAudit(%q)=%+v, want review=%v", title, audit, wantReview)
		}
	}
	changedSource := workflowRuleAudit{}
	appendTOCNumberRepairAudit(&changedSource, repairs, []paperast.Node{{NodeID: "p:ABC123", TOCLinkText: "2.3 Conclusion", HyperlinkAnchors: []string{"target"}}, {NodeID: "p:ABC456", Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "3.3"}}})
	if !changedSource.NeedsReview {
		t.Error("changed source numbering still certified, want review")
	}
}
