package service

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"rsc.io/pdf"
)

// ComparisonRenderEvidence is produced by the backend render/rasterize seam,
// separately from the later reviewer-supplied observations. Pages are in PDF
// page order. No review is inferred from producing these artifacts.
type ComparisonRenderEvidence struct {
	DOCX      ComparisonArtifact       `json:"docx"`
	PDF       ComparisonArtifact       `json:"pdf"`
	Renderer  string                   `json:"renderer"`
	PageCount int                      `json:"page_count"`
	Pages     []ComparisonRenderedPage `json:"pages"`
}

// ComparisonRenderedPage binds one ordered raster page to the registered PDF.
type ComparisonRenderedPage struct {
	Page int                `json:"page"`
	PNG  ComparisonArtifact `json:"png"`
}

// RenderTemplateComparison renders the already validated final candidates and
// registers the exact PDF and ordered raster pages offered for independent AI
// review. The trusted renderer/rasterizer adapters are invoked here; the review
// importer cannot substitute unrelated artifacts with freshly computed hashes.
// Rerendering clears prior visual observations and keeps human review pending.
func RenderTemplateComparison(ctx context.Context, reportPath string, options renderverify.Options, rendererIdentity string) (*TemplateComparisonReport, error) {
	if ctx == nil {
		return nil, fmt.Errorf("comparison render context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.Renderer == nil || strings.TrimSpace(rendererIdentity) == "" {
		return nil, fmt.Errorf("comparison renderer and its identity are required")
	}
	report, err := comparisonReadReport(reportPath)
	if err != nil {
		return nil, err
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
			return nil, fmt.Errorf("render candidate changed: %w", err)
		}
		root, err := os.MkdirTemp(filepath.Dir(route.DOCX.Path), "render-")
		if err != nil {
			return nil, fmt.Errorf("reserve comparison render directory: %w", err)
		}
		opts := options
		opts.Enabled, opts.Strict = true, true
		opts.OutputDir, opts.PNGOutputDir = filepath.Join(root, "pdf"), filepath.Join(root, "pages")
		route.RenderedEvidence, route.VisualEvidence = nil, nil
		route.VisualStatus, route.HumanReview = "not_verified", "pending"
		// A new render replaces render-specific failure evidence only. Hard
		// generation, content and saved-format failures are never reset here.
		if strings.HasPrefix(route.Failure, "render comparison candidate:") || strings.HasPrefix(route.Failure, "bind comparison render:") {
			route.Failure = ""
		}
		result, renderErr := renderverify.Check(ctx, route.DOCX.Path, opts)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		route.Render, route.MachineRenderStatus = &result, "failed"
		if result.Passed && renderErr == nil {
			route.MachineRenderStatus = "passed"
		}
		if err := comparisonValidateArtifact(route.DOCX); err != nil {
			route.PreservationPassed, route.RolePlanPassed, route.Status = false, false, "failed"
			route.RolePlanStatus = "invalidated"
			route.Failure = "renderer changed the validated final DOCX"
		} else if renderErr != nil {
			route.Status, route.Failure = "failed", "render comparison candidate: "+renderErr.Error()
		} else {
			evidence, err := comparisonCaptureRender(ctx, route.DOCX, result, rendererIdentity)
			if err != nil {
				route.Status, route.Failure = "failed", "bind comparison render: "+err.Error()
			} else {
				route.RenderedEvidence = evidence
				if route.MachineRenderStatus == "passed" && route.Failure == "" {
					route.Status = "needs_review"
				} else {
					route.Status = "failed"
				}
			}
		}
		if err := comparisonValidateArtifact(report.Frozen); err != nil {
			return nil, fmt.Errorf("frozen decisions changed during render: %w", err)
		}
		if err := comparisonReplaceReport(reportPath, report); err != nil {
			return nil, err
		}
	}
	return report, nil
}

func comparisonCaptureRender(ctx context.Context, docx ComparisonArtifact, result renderverify.Result, identity string) (*ComparisonRenderEvidence, error) {
	if result.SourceSHA256 != docx.SHA256 {
		return nil, fmt.Errorf("render source does not match final DOCX")
	}
	pdfArtifact := ComparisonArtifact{Path: result.PDFPath, SHA256: result.PDFSHA256}
	if err := comparisonValidateArtifact(pdfArtifact); err != nil {
		return nil, fmt.Errorf("rendered PDF: %w", err)
	}
	count, err := comparisonPDFPageCount(pdfArtifact.Path)
	if err != nil {
		return nil, err
	}
	if count < 1 || len(result.PNGPaths) != count {
		return nil, fmt.Errorf("render produced %d page images, want all %d PDF pages", len(result.PNGPaths), count)
	}
	evidence := &ComparisonRenderEvidence{DOCX: docx, PDF: pdfArtifact, Renderer: identity, PageCount: count}
	seen := map[string]bool{}
	for i, path := range result.PNGPaths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		artifact, err := comparisonInputArtifact(path)
		if err != nil {
			return nil, fmt.Errorf("bind rendered page %d: %w", i+1, err)
		}
		key := strings.ToLower(artifact.Path)
		if seen[key] {
			return nil, fmt.Errorf("rendered pages reuse PNG path: %s", artifact.Path)
		}
		seen[key] = true
		f, err := os.Open(artifact.Path)
		if err != nil {
			return nil, fmt.Errorf("open rendered PNG: %w", err)
		}
		_, decodeErr := png.DecodeConfig(f)
		closeErr := f.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("invalid rendered PNG: %w", decodeErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close rendered PNG: %w", closeErr)
		}
		evidence.Pages = append(evidence.Pages, ComparisonRenderedPage{Page: i + 1, PNG: artifact})
	}
	if err := comparisonValidateArtifact(pdfArtifact); err != nil {
		return nil, fmt.Errorf("rendered PDF changed during rasterization: %w", err)
	}
	return evidence, nil
}

func comparisonReadReport(path string) (*TemplateComparisonReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read comparison report: %w", err)
	}
	var report TemplateComparisonReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, fmt.Errorf("decode comparison report: %w", err)
	}
	if report.Version != "template-comparison-v1" {
		return nil, fmt.Errorf("unsupported comparison report version")
	}
	if err := comparisonValidateArtifact(report.Frozen); err != nil {
		return nil, fmt.Errorf("frozen decisions changed: %w", err)
	}
	if report.FrozenSHA256 != report.Frozen.SHA256 {
		return nil, fmt.Errorf("frozen decision hashes disagree")
	}
	return &report, nil
}

func comparisonPDFPageCount(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("open comparison PDF: %w", err)
	}
	defer f.Close() // Read-only handle; no bytes can be buffered for writing.
	info, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat comparison PDF: %w", err)
	}
	reader, err := pdf.NewReader(f, info.Size())
	if err != nil {
		return 0, fmt.Errorf("read comparison PDF: %w", err)
	}
	return reader.NumPage(), nil
}
