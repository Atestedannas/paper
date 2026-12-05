package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

// ComparisonPaginationEvidence is separate from all-page AI and human review.
type ComparisonPaginationEvidence struct {
	Status    string             `json:"status"`
	Input     ComparisonArtifact `json:"input"`
	Final     ComparisonArtifact `json:"final"`
	PDF       ComparisonArtifact `json:"pdf"`
	Entries   int                `json:"entries"`
	Verified  int                `json:"verified"`
	Changed   bool               `json:"changed"`
	CacheOnly bool               `json:"cache_only_change_verified"`
	Reason    string             `json:"reason,omitempty"`
}

// FinalizeTemplateComparisonPagination is an opt-in backend step. It stages each
// candidate, refreshes caches until pagination stabilizes, re-exports, checks all
// bookmark/printed-page observations again and only then commits the candidate.
// Source uploads, frozen decisions and student routing are never modified.
func FinalizeTemplateComparisonPagination(ctx context.Context, reportPath string, options renderverify.Options, rendererIdentity string) (*TemplateComparisonReport, error) {
	if ctx == nil || options.Renderer == nil || rendererIdentity == "" {
		return nil, fmt.Errorf("pagination requires context, renderer and renderer identity")
	}
	if _, ok := options.TextExtractor.(tocPaginationObserver); !ok {
		return nil, fmt.Errorf("pagination requires bookmark-start and printed-footer observations")
	}
	report, err := comparisonReadReport(reportPath)
	if err != nil {
		return nil, err
	}
	protected := append([]ComparisonArtifact{report.Source, report.Template, report.Frozen}, comparisonSourceArtifacts(report.Sources)...)
	for _, artifact := range protected {
		if err := comparisonValidateArtifact(artifact); err != nil {
			return nil, fmt.Errorf("pagination input changed: %w", err)
		}
	}
	for i := range report.Routes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		route := &report.Routes[i]
		if route.GenerationStatus != "generated" || !route.PreservationPassed || !route.RolePlanPassed {
			continue
		}
		if err := comparisonValidateArtifact(route.DOCX); err != nil {
			return nil, fmt.Errorf("pagination candidate changed: %w", err)
		}
		if err := comparisonFinalizePagination(ctx, route, options, rendererIdentity, protected); err != nil {
			route.Status, route.Failure = "failed", "finalize comparison pagination: "+err.Error()
			if route.Pagination != nil {
				route.Pagination.Status, route.Pagination.Reason = "failed", err.Error()
			}
		}
		if err := comparisonValidateArtifact(report.Frozen); err != nil {
			return nil, fmt.Errorf("frozen decisions changed during pagination: %w", err)
		}
		if err := comparisonReplaceReport(reportPath, report); err != nil {
			return nil, err
		}
	}
	return report, nil
}

func comparisonFinalizePagination(ctx context.Context, route *ComparisonRouteReport, options renderverify.Options, identity string, protected []ComparisonArtifact) error {
	original := route.DOCX
	route.Pagination = &ComparisonPaginationEvidence{Status: "unverified", Input: original}
	root, err := os.MkdirTemp(filepath.Dir(original.Path), "pagination-")
	if err != nil {
		return err
	}
	// Keep the owned directory and its failure evidence; never reuse old renders.
	stage := filepath.Join(root, "candidate.docx")
	data, err := os.ReadFile(original.Path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(stage, data, 0600); err != nil {
		return err
	}
	refreshOptions := options
	refreshOptions.Enabled = true
	refresh, err := refreshLocalTOCWithOptions(ctx, stage, refreshOptions)
	route.Pagination.Entries, route.Pagination.Verified = refresh.Entries, refresh.Verified
	route.Pagination.Changed, route.Pagination.Reason = refresh.Changed, refresh.Reason
	if err != nil {
		return err
	}
	if refresh.Entries == 0 || refresh.Verified != refresh.Entries {
		route.Status, route.HumanReview = "needs_review", "pending"
		return nil
	}
	if err := templateapply.ValidateTOCCacheOnlyChange(original.Path, stage); err != nil {
		return fmt.Errorf("pagination preservation gate: %w", err)
	}
	stageArtifact, err := comparisonInputArtifact(stage)
	if err != nil {
		return err
	}
	opts := options
	opts.Enabled, opts.Strict = true, true
	opts.OutputDir, opts.PNGOutputDir = filepath.Join(root, "pdf"), filepath.Join(root, "pages")
	result, err := renderverify.Check(ctx, stage, opts)
	route.Render = &result
	if err != nil {
		return err
	}
	if !result.Passed {
		// A blank page still blocks format acceptance. It does not authorize
		// deleting content or prevent an independently verified cache-only repair.
		for _, issue := range result.Issues {
			if issue.Kind != "blank_rendered_page" {
				return fmt.Errorf("final pagination render did not pass machine checks: %s", issue.Kind)
			}
		}
	}
	if err := comparisonValidateArtifact(stageArtifact); err != nil {
		return fmt.Errorf("final render changed staged candidate: %w", err)
	}
	pkg, err := ooxmlpkg.Open(stage)
	if err != nil {
		return err
	}
	part, ok := pkg.Get("word/document.xml")
	if !ok {
		return fmt.Errorf("final pagination has no document.xml")
	}
	targets, err := templateapply.InspectTOCPageCaches(string(part))
	if err != nil {
		return err
	}
	observed, err := options.TextExtractor.(tocPaginationObserver).ObserveTOCPagination(ctx, stage, result.PDFPath, targets)
	if err != nil {
		return err
	}
	if observed.DocumentSHA256 != stageArtifact.SHA256 || observed.PDFSHA256 != result.PDFSHA256 || observed.PageCount != result.PageCount || len(observed.Observations) != len(targets) || len(targets) != refresh.Entries {
		return fmt.Errorf("final page evidence does not bind every staged native TOC target")
	}
	// On an owned copy, the same strict writer validates all observations. No
	// repair may remain after the final re-export, even if the engine repaginates.
	verifyCopy := filepath.Join(root, "verify.docx")
	current, err := os.ReadFile(stage)
	if err != nil {
		return err
	}
	if err := os.WriteFile(verifyCopy, current, 0600); err != nil {
		return err
	}
	repairs, err := templateapply.ApplyObservedTOCPageCaches(verifyCopy, observed)
	if err != nil {
		return err
	}
	if len(repairs) != 0 {
		return fmt.Errorf("TOC pages changed after final re-export; candidate not committed")
	}
	evidence, err := comparisonCaptureRender(ctx, stageArtifact, result, identity)
	if err != nil {
		return err
	}
	if err := comparisonValidateArtifact(original); err != nil {
		return fmt.Errorf("candidate edited during pagination: %w", err)
	}
	if err := comparisonValidateArtifact(stageArtifact); err != nil {
		return err
	}
	for _, artifact := range protected {
		if err := comparisonValidateArtifact(artifact); err != nil {
			return fmt.Errorf("pagination input edited before commit: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(stage, original.Path); err != nil {
		return fmt.Errorf("commit final pagination: %w", err)
	}
	route.DOCX = ComparisonArtifact{Path: original.Path, SHA256: stageArtifact.SHA256}
	evidence.DOCX = route.DOCX
	route.Render, route.RenderedEvidence = &result, evidence
	route.VisualEvidence, route.VisualStatus, route.HumanReview = nil, "not_verified", "pending"
	route.MachineRenderStatus, route.Status, route.Failure = "passed", "needs_review", ""
	if !result.Passed {
		route.MachineRenderStatus = "failed"
		route.Pagination.Reason = "cache pages verified; blank-page findings still require school review"
	}
	route.Pagination.Status, route.Pagination.CacheOnly = "verified", true
	route.Pagination.Final, route.Pagination.PDF = route.DOCX, evidence.PDF
	return nil
}
