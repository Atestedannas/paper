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

func TestRenderedTOCPageCacheOnActualCandidate(t *testing.T) {
	evidencePath, output := os.Getenv("PAPER_TOC_PAGE_EVIDENCE"), os.Getenv("PAPER_TOC_PAGE_OUTPUT")
	if evidencePath == "" || output == "" {
		t.Skip("opt-in exact-render TOC page evidence")
	}
	data, err := os.ReadFile(evidencePath)
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Document string                        `json:"document"`
		PDF      string                        `json:"pdf"`
		Evidence templateapply.TOCPageEvidence `json:"evidence"`
	}
	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(input.Document) == filepath.Clean(output) {
		t.Fatal("TOC evidence output must differ from input")
	}
	for path, expected := range map[string]string{input.Document: input.Evidence.DocumentSHA256, input.PDF: input.Evidence.PDFSHA256} {
		actual, err := workflowTemplateSHA(path)
		if err != nil || actual != expected {
			t.Fatalf("render evidence hash(%s)=%s, %v, want %s", path, actual, err, expected)
		}
	}
	document, err := os.ReadFile(input.Document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, document, 0600); err != nil {
		t.Fatal(err)
	}
	repairs, err := templateapply.ApplyObservedTOCPageCaches(output, input.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	var propertyIssues []templateapply.RolePlanValidationIssue
	roleReportPath := os.Getenv("PAPER_TOC_PAGE_ROLE_REPORT")
	if roleReportPath != "" {
		roleData, err := os.ReadFile(roleReportPath)
		if err != nil {
			t.Fatal(err)
		}
		var roleReport struct {
			Template string          `json:"template"`
			Nodes    []paperast.Node `json:"source_nodes"`
		}
		if err := json.Unmarshal(roleData, &roleReport); err != nil {
			t.Fatal(err)
		}
		profile, err := templateprofile.Extract(roleReport.Template)
		if err != nil {
			t.Fatal(err)
		}
		roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(roleReport.Nodes))
		current, err := paperast.Extract(output)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]paperast.Node{}
		for _, node := range current.Nodes {
			byID[node.NodeID] = node
		}
		// Keep the four independently derived title-prefix repairs from the
		// predecessor stage; page-cache edits never authorize other text changes.
		for _, numberRepair := range paperast.PlanTOCNumberRepairs(roleReport.Nodes) {
			node := byID[numberRepair.NodeID]
			if node.TOCLinkText != numberRepair.AfterTitle {
				t.Fatalf("TOC title %s=%q, want derived %q", numberRepair.NodeID, node.TOCLinkText, numberRepair.AfterTitle)
			}
			for i := range roles {
				if roles[i].NodeID == node.NodeID {
					roles[i].Text, roles[i].TOCIdentity = node.Text, paperast.TOCEntryIdentity(node)
				}
			}
		}
		propertyIssues, err = templateapply.ValidateRoleFormatPlan(t.Context(), output, profile, roles)
		if err != nil || len(propertyIssues) > 0 {
			t.Fatalf("post-pagination role properties=%+v, %v, want no issues", propertyIssues, err)
		}
	}
	sha, err := workflowTemplateSHA(output)
	if err != nil {
		t.Fatal(err)
	}
	report := map[string]any{
		"evidence": input, "repairs": repairs, "output": output, "output_sha256": sha,
		"role_report": roleReportPath, "role_format_issues": propertyIssues,
		"requires_repagination": len(repairs) > 0, "visual_acceptance": "pending", "production_accuracy_claim": false,
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".toc-pages.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("bound %d rendered page observations, changed %d caches; repagination required=%t", len(input.Evidence.Observations), len(repairs), len(repairs) > 0)
}
