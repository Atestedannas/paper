package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// Opt-in integration against a newly formatted Song candidate. Each mutation
// keeps its own preservation gate; the final audit checks their interaction.
func TestRealCombinedTOCRepairsKeepFinalRoleProperties(t *testing.T) {
	input, sourcePath := os.Getenv("PAPER_COMBINED_TOC_INPUT"), os.Getenv("PAPER_COMBINED_TOC_SOURCE")
	template, output := os.Getenv("PAPER_COMBINED_TOC_TEMPLATE"), os.Getenv("PAPER_COMBINED_TOC_OUTPUT")
	if input == "" || sourcePath == "" || template == "" || output == "" {
		t.Skip("opt-in real combined TOC repair")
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
	source, err := paperast.Extract(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	structure, err := repaircontract.CaptureStructure(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(source.Nodes))
	roles, numbers, err := repairWorkflowTOCNumbers(output, structure, source.Nodes, roles)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := repairWorkflowTCNumbers(output, source.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	tabs, err := repairWorkflowTOCPageTabs(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(numbers) != 4 || len(fields) != 4 || len(tabs) == 0 {
		t.Fatalf("combined fixes cache=%d source=%d tabs=%d", len(numbers), len(fields), len(tabs))
	}
	final, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	issues, err := templateapply.ValidateRoleFormatPlan(t.Context(), output, profile, roles)
	if err != nil || len(issues) != 0 {
		t.Fatalf("final selected-template issues=%v, error=%v", issues, err)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(source, final); len(issues) != 0 {
		t.Fatalf("final visible content issues=%v", issues)
	}
	audit := workflowRuleAudit{}
	appendTOCNumberRepairAudit(&audit, numbers, final.Nodes)
	appendTCNumberRepairAudit(&audit, fields, final.Nodes)
	appendTOCPageTabAudit(&audit, tabs, final.Nodes)
	if audit.NeedsReview {
		t.Fatalf("combined mutation audit failed: %+v", audit)
	}
	tocIssues := paperast.ValidateLinkedTOC(final.Nodes)
	if len(tocIssues) != 1 || tocIssues[0].Kind != "toc_duplicate_tc_heading_label" {
		t.Fatalf("TOC issues=%+v, want the known duplicate only", tocIssues)
	}
	sha := func(path string) string {
		t.Helper()
		value, err := workflowTemplateSHA(path)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	report := map[string]any{"source": sourcePath, "source_sha256": sha(sourcePath), "template": template, "template_sha256": sha(template), "formatted_input": input, "formatted_input_sha256": sha(input), "output": output, "output_sha256": sha(output), "cache_repairs": numbers, "tc_source_repairs": fields, "tab_repairs": tabs, "role_format_issues": issues, "remaining_toc_issues": tocIssues, "stage_preservation_contracts": "passed", "production_accuracy_claim": false}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".combined.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("cache=%d source=%d tabs=%d; final rule audit passed; remaining TOC reviews=%d", len(numbers), len(fields), len(tabs), len(tocIssues))
}
