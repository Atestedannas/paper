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

// This uses the real formatting/repair functions together. It leaves all
// unverified properties and human acceptance pending, even when these gates pass.
func TestIntegratedRealThesisCandidate(t *testing.T) {
	input, sourcePath := os.Getenv("PAPER_INTEGRATED_INPUT"), os.Getenv("PAPER_INTEGRATED_SOURCE")
	template, output := os.Getenv("PAPER_INTEGRATED_TEMPLATE"), os.Getenv("PAPER_INTEGRATED_OUTPUT")
	if input == "" || sourcePath == "" || template == "" || output == "" {
		t.Skip("opt-in real integrated candidate")
	}
	if filepath.Clean(input) == filepath.Clean(output) || filepath.Clean(sourcePath) == filepath.Clean(output) {
		t.Fatal("integrated output must differ from input/source")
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
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(source.Nodes))
	roles, mathSplits, err := repairWorkflowNumberedMath(t.Context(), output, roles)
	if err != nil || len(mathSplits) != 2 {
		t.Fatalf("integrated numbered-math split=%v,%v, want two/nil", mathSplits, err)
	}
	postSplitApplied, err := templateapply.ApplyRoleFormatPlan(t.Context(), output, profile, roles)
	if err != nil {
		t.Fatal(err)
	}
	postSplitRemaining, err := templateapply.CheckRoleFormatPlan(t.Context(), output, profile, roles)
	if err != nil || postSplitRemaining != 0 {
		t.Fatalf("integrated post-split role plan remaining=%d, err=%v, want 0/nil", postSplitRemaining, err)
	}
	var formulaPlan []templateapply.FormatPlanItem
	for _, item := range templateapply.BuildRoleFormatPlan(profile, roles) {
		if item.Role == "formula" {
			formulaPlan = append(formulaPlan, item)
		}
	}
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
	cover, err := repairWorkflowCoverThesisTitles(output, sourcePath, profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(numbers) != 4 || len(fields) != 4 || len(tabs) == 0 || len(cover) != 4 {
		t.Fatalf("integrated repair counts cache/TC/tabs/cover=%d/%d/%d/%d, want 4/4/nonzero/4", len(numbers), len(fields), len(tabs), len(cover))
	}
	final, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	issues, err := templateapply.ValidateRoleFormatPlan(t.Context(), output, profile, roles)
	if err != nil || len(issues) != 0 {
		t.Fatalf("integrated saved role properties=%v, err=%v", issues, err)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(source, final); len(issues) != 0 {
		t.Fatalf("integrated visible content issues=%v", issues)
	}
	audit := workflowRuleAudit{}
	appendTOCNumberRepairAudit(&audit, numbers, final.Nodes)
	appendTCNumberRepairAudit(&audit, fields, final.Nodes)
	appendTOCPageTabAudit(&audit, tabs, final.Nodes)
	appendCoverThesisTitleAudit(&audit, output, cover)
	appendNumberedMathSplitAudit(&audit, output, mathSplits)
	for _, entry := range audit.Entries {
		if entry.Verification == "fail" {
			t.Errorf("integrated saved-stage audit failed: %+v", entry)
		}
	}
	if !audit.NeedsReview {
		t.Error("integrated audit lost pending cover layout/underline evidence")
	}
	tocIssues := paperast.ValidateLinkedTOC(final.Nodes)
	if len(tocIssues) != 1 || tocIssues[0].Kind != "toc_duplicate_tc_heading_label" {
		t.Errorf("integrated remaining TOC issues=%+v, want known manual duplicate only", tocIssues)
	}
	sha := func(path string) string {
		t.Helper()
		value, err := workflowTemplateSHA(path)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if t.Failed() {
		return
	}
	report := map[string]any{
		"source": sourcePath, "source_sha256": sha(sourcePath), "template": template, "template_sha256": sha(template),
		"formatted_input": input, "formatted_input_sha256": sha(input), "output": output, "output_sha256": sha(output),
		"profile_version": profile.Version, "cache_repairs": numbers, "tc_source_repairs": fields, "tab_repairs": tabs,
		"cover_title_plan": cover, "saved_stage_audit": audit, "remaining_toc_issues": tocIssues,
		"numbered_math_splits":    mathSplits,
		"post_split_role_applied": postSplitApplied, "post_split_role_remaining": postSplitRemaining, "formula_plans": formulaPlan,
		"role_format_issues": issues, "stage_preservation_contracts": "passed",
		"visual_acceptance": "pending", "production_accuracy_claim": false,
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".integrated.json", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("integrated cache=%d TC=%d tabs=%d cover=%d; property gates passed, human/visual reviews pending", len(numbers), len(fields), len(tabs), len(cover))
}
