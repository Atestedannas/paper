package service

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

// ComparisonVisualEvidence records a separately performed review of every page.
// Machine PDF preflight and human final review are tracked independently.
type ComparisonVisualEvidence struct {
	Route      string                 `json:"route"`
	DOCX       ComparisonArtifact     `json:"docx"`
	PDF        ComparisonArtifact     `json:"pdf"`
	Renderer   string                 `json:"renderer"`
	Reviewer   string                 `json:"reviewer"`
	ReviewKind string                 `json:"review_kind"`
	RuleBasis  string                 `json:"rule_basis"`
	PageCount  int                    `json:"page_count"`
	Pages      []ComparisonPageReview `json:"pages"`
}

// ComparisonPageReview records one independent observation of a registered page.
type ComparisonPageReview struct {
	Page         int                `json:"page"`
	PNG          ComparisonArtifact `json:"png"`
	Status       string             `json:"status"`
	Observations string             `json:"observations"`
}

// ImportComparisonVisualEvidence imports observations produced outside the
// formatter. It never infers an AI review from a render or a machine preflight.
func ImportComparisonVisualEvidence(ctx context.Context, reportPath string, evidence ComparisonVisualEvidence) (*TemplateComparisonReport, error) {
	if ctx == nil {
		return nil, fmt.Errorf("comparison review context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	report, err := comparisonReadReport(reportPath)
	if err != nil {
		return nil, err
	}
	if evidence.ReviewKind != "independent_ai" || strings.TrimSpace(evidence.Reviewer) == "" || strings.TrimSpace(evidence.Renderer) == "" || strings.TrimSpace(evidence.RuleBasis) == "" {
		return nil, fmt.Errorf("independent AI reviewer, renderer and rule basis are required")
	}
	if evidence.RuleBasis != report.FrozenSHA256 {
		return nil, fmt.Errorf("review rule basis must identify the frozen decision SHA256")
	}
	routeIndex := -1
	for i := range report.Routes {
		if report.Routes[i].Route == evidence.Route {
			routeIndex = i
			break
		}
	}
	if routeIndex < 0 {
		return nil, fmt.Errorf("unknown comparison route: %s", evidence.Route)
	}
	route := &report.Routes[routeIndex]
	if route.GenerationStatus != "generated" || !route.PreservationPassed || !route.RolePlanPassed {
		return nil, fmt.Errorf("comparison candidate has not passed preservation and role-plan gates")
	}
	if err := comparisonValidateArtifact(route.DOCX); err != nil {
		return nil, fmt.Errorf("final comparison DOCX changed: %w", err)
	}
	if err := comparisonValidateArtifact(evidence.DOCX); err != nil {
		return nil, fmt.Errorf("review DOCX binding: %w", err)
	}
	actualDOCX, err := comparisonInputArtifact(evidence.DOCX.Path)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(actualDOCX.Path, route.DOCX.Path) || evidence.DOCX.SHA256 != route.DOCX.SHA256 {
		return nil, fmt.Errorf("review belongs to another final DOCX")
	}
	rendered := route.RenderedEvidence
	if rendered == nil || rendered.DOCX != route.DOCX {
		return nil, fmt.Errorf("candidate has no registered all-page rendering of its final DOCX")
	}
	if evidence.PDF != rendered.PDF || evidence.Renderer != rendered.Renderer || evidence.PageCount != rendered.PageCount {
		return nil, fmt.Errorf("review PDF, renderer or page count differs from registered rendering")
	}
	if err := comparisonValidateArtifact(evidence.PDF); err != nil {
		return nil, fmt.Errorf("review PDF binding: %w", err)
	}
	pageCount, err := comparisonPDFPageCount(evidence.PDF.Path)
	if err != nil {
		return nil, err
	}
	if pageCount < 1 || evidence.PageCount != pageCount || len(evidence.Pages) != pageCount {
		return nil, fmt.Errorf("review must cover all %d PDF pages", pageCount)
	}
	seenPages, seenImages := map[int]bool{}, map[string]bool{}
	status := "pass"
	for _, page := range evidence.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if page.Page < 1 || page.Page > pageCount || seenPages[page.Page] {
			return nil, fmt.Errorf("missing, duplicate or invalid review page: %d", page.Page)
		}
		seenPages[page.Page] = true
		if len(rendered.Pages) != pageCount || rendered.Pages[page.Page-1].Page != page.Page || rendered.Pages[page.Page-1].PNG != page.PNG {
			return nil, fmt.Errorf("review page %d differs from registered PDF raster page", page.Page)
		}
		if err := comparisonValidateArtifact(page.PNG); err != nil {
			return nil, fmt.Errorf("review page %d: %w", page.Page, err)
		}
		artifact, err := comparisonInputArtifact(page.PNG.Path)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(artifact.Path)
		if seenImages[key] {
			return nil, fmt.Errorf("review pages reuse PNG path: %s", artifact.Path)
		}
		seenImages[key] = true
		imageFile, err := os.Open(artifact.Path)
		if err != nil {
			return nil, fmt.Errorf("open page PNG: %w", err)
		}
		_, decodeErr := png.DecodeConfig(imageFile)
		closeErr := imageFile.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("invalid page PNG: %w", decodeErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close page PNG: %w", closeErr)
		}
		if strings.TrimSpace(page.Observations) == "" {
			return nil, fmt.Errorf("page %d lacks observations", page.Page)
		}
		switch page.Status {
		case "pass":
		case "fail":
			status = "fail"
		case "needs_review":
			if status != "fail" {
				status = "needs_review"
			}
		case "pending":
			if status == "pass" {
				status = "pending"
			}
		default:
			return nil, fmt.Errorf("invalid page review status: %s", page.Status)
		}
	}
	// Recheck bindings after reading all evidence before changing the report.
	for _, artifact := range []ComparisonArtifact{route.DOCX, report.Frozen, evidence.PDF} {
		if err := comparisonValidateArtifact(artifact); err != nil {
			return nil, err
		}
	}
	for _, page := range evidence.Pages {
		if err := comparisonValidateArtifact(page.PNG); err != nil {
			return nil, err
		}
	}
	route.VisualEvidence = &evidence
	route.VisualStatus, route.HumanReview = status, "pending"
	if status == "fail" || route.MachineRenderStatus == "failed" || (route.Render != nil && !route.Render.Passed) || route.Failure != "" {
		route.Status = "failed"
	} else {
		route.Status = "needs_review"
	}
	if err := comparisonReplaceReport(reportPath, report); err != nil {
		return nil, err
	}
	return report, nil
}

func comparisonValidateArtifact(artifact ComparisonArtifact) error {
	if artifact.SHA256 == "" {
		return fmt.Errorf("missing artifact SHA256: %s", artifact.Path)
	}
	actual, err := comparisonInputArtifact(artifact.Path)
	if err != nil {
		return fmt.Errorf("read bound artifact: %w", err)
	}
	if actual.SHA256 != artifact.SHA256 {
		return fmt.Errorf("artifact hash changed: %s", artifact.Path)
	}
	return nil
}

func comparisonReplaceReport(path string, report *TemplateComparisonReport) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".comparison-review-*.json")
	if err != nil {
		return fmt.Errorf("reserve comparison report update: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close comparison report update: %w", err)
	}
	if err := comparisonWriteJSON(tempPath, report); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("publish comparison review: %w", err)
	}
	return nil
}
