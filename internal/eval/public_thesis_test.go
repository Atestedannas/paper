package eval

import (
	"context"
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
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

// Public documents stay outside the repository's frozen engineering corpus.
// This opt-in integration check reports unresolved rules rather than treating
// successful execution as whole-document acceptance.
func TestPublicThesisRolePipeline(t *testing.T) {
	root := os.Getenv("PAPER_PUBLIC_THESIS_DIR")
	if root == "" {
		t.Skip("set PAPER_PUBLIC_THESIS_DIR to locally downloaded public documents")
	}
	input := filepath.Join(root, "song-2024-original.docx")
	prefix := "song"
	outputDir := root
	if selected := os.Getenv("PAPER_PUBLIC_THESIS_INPUT"); selected != "" {
		input = selected
		outputDir = filepath.Dir(input)
		prefix = strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	}
	before, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	structureBefore, err := repaircontract.CaptureStructure(input)
	if err != nil {
		t.Fatal(err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(before.Nodes))
	templates := []struct{ name, template string }{
		{"cqwu", filepath.Join(root, "..", "official-templates-20260929", "cqwu-electrical-2024.docx")},
		{"sicnu", filepath.Join(root, "..", "official-templates-20260929", "sicnu-self-study-2026.docx")},
		{"nankai", filepath.Join(root, "nankai-template.docx")},
	}
	// New public templates are an explicit development batch, never additions
	// to the frozen acceptance denominator.
	if directory := os.Getenv("PAPER_PUBLIC_TEMPLATE_DIR"); directory != "" {
		outputDir = filepath.Join(directory, "repair-results")
		paths, err := filepath.Glob(filepath.Join(directory, "*.docx"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("read public templates %q: paths=%d err=%v", directory, len(paths), err)
		}
		templates = nil
		for _, path := range paths {
			if strings.HasPrefix(filepath.Base(path), "~$") {
				continue // Office lock files are not templates.
			}
			templates = append(templates, struct{ name, template string }{strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), path})
		}
		if len(templates) == 0 {
			t.Fatal("public template directory contains only Office lock files")
		}
	}
	if selected := os.Getenv("PAPER_PUBLIC_OUTPUT_DIR"); selected != "" {
		outputDir = selected
	}
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range templates {
		t.Run(tc.name, func(t *testing.T) {
			profile, err := templateprofile.Extract(tc.template)
			if err != nil {
				t.Fatal(err)
			}
			plan := templateapply.BuildRoleFormatPlan(profile, assignments)
			inputIssues, err := templateapply.ValidateRoleFormatPlan(context.Background(), input, profile, assignments)
			if err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(outputDir, prefix+"-"+tc.name+"-role-output.docx")
			copyFile(t, input, output)
			applied, err := templateapply.ApplyRoleFormatPlan(context.Background(), output, profile, assignments)
			if err != nil {
				t.Fatal(err)
			}
			if err := fileprocessor.RepairRunningHeaders(output); err != nil {
				t.Fatal(err)
			}
			issues, err := templateapply.ValidateRoleFormatPlan(context.Background(), output, profile, assignments)
			if err != nil {
				t.Fatal(err)
			}
			after, err := paperast.Extract(output)
			if err != nil {
				t.Fatal(err)
			}
			structureAfter, err := repaircontract.CaptureStructure(output)
			if err != nil {
				t.Fatal(err)
			}
			contentIssues := repaircontract.ValidateVisibleContentPreserved(before, after)
			structureIssues := repaircontract.ValidateStructurePreserved(structureBefore, structureAfter)
			verifiedPlan := templateapply.VerifiedFormatPlan(plan, issues)
			review := 0
			for _, item := range verifiedPlan {
				if !item.Apply || len(item.ReviewProperties) > 0 || (item.Flow != nil && item.Flow.ReviewRequired) {
					review++
				}
			}
			result := map[string]any{
				"scope": "one_public_thesis_cross_template_role_pipeline", "production_accuracy_claim": false,
				"source": input, "template": tc.template, "source_stats": before.Stats,
				"template_profile": profile,
				"applied":          applied, "planned_nodes": len(plan), "review_nodes": review,
				"format_issues": issues, "content_issues": contentIssues, "structure_issues": structureIssues,
				"input_format_issues": inputIssues,
				"plan":                verifiedPlan, "source_nodes": before.Nodes,
			}
			data, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(outputDir, prefix+"-"+tc.name+"-role-report.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: planned=%d applied=%d review=%d format=%d content=%d structure=%d", tc.name, len(plan), applied, review, len(issues), len(contentIssues), len(structureIssues))
			if len(issues)+len(contentIssues)+len(structureIssues) > 0 {
				t.Errorf("%s output failed validation; see saved report", tc.name)
			}
		})
	}
}
