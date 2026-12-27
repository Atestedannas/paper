package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/pdfpreflight"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

// collectWorkflowFinalPDF runs only after the final layout writer. Explicit
// deployment paths avoid taking over an installed interactive Office session.
func collectWorkflowFinalPDF(ctx context.Context, path string, result *workflow.RunResult) error {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("PDF_PREFLIGHT_ENABLED")), "true") {
		return nil
	}
	if ctx == nil {
		return fmt.Errorf("PDF preflight context is nil")
	}
	before, err := pdfpreflight.FileSHA256(path)
	if err != nil {
		return fmt.Errorf("bind final PDF source: %w", err)
	}
	python, renderer := strings.TrimSpace(os.Getenv("PDF_PREFLIGHT_PYTHON")), strings.TrimSpace(os.Getenv("LIBREOFFICE_BIN"))
	if python == "" || renderer == "" {
		result.VerifyResult.RenderResult = &renderverify.Result{Enabled: true, SourceSHA256: before}
		markWorkflowPDFReview(result, "pdf_preflight_unavailable", "PDF_PREFLIGHT_PYTHON and a deployment-owned LIBREOFFICE_BIN are required", path)
		return nil
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), "pdf-audit-")
	if err != nil {
		return fmt.Errorf("prepare final PDF audit: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var prevLayoutAudit *renderverify.LayoutAuditReport
	if result.VerifyResult.RenderResult != nil {
		prevLayoutAudit = result.VerifyResult.RenderResult.LayoutAudit
	}
	rendered, renderErr := renderverify.Check(ctx, path, renderverify.Options{
		Enabled: true, Strict: true, OutputDir: dir,
		Renderer:              cachedPreflightRenderer{expectedSHA: before, fallback: renderverify.LibreOfficeRenderer{Binary: renderer}},
		TextExtractor:         renderverify.PythonPDFTextExtractor{Binary: python},
		PDFPreflightInspector: pdfpreflight.BinaryInspector{Python: python},
	})
	if rendered.LayoutAudit == nil && prevLayoutAudit != nil {
		rendered.LayoutAudit = prevLayoutAudit
		if !prevLayoutAudit.Passed {
			rendered.Passed = false
		}
	}
	result.VerifyResult.RenderResult = &rendered
	after, hashErr := pdfpreflight.FileSHA256(path)
	if hashErr != nil {
		return fmt.Errorf("recheck PDF source: %w", hashErr)
	}
	if before != after {
		return fmt.Errorf("PDF renderer changed the final DOCX; output cannot be accepted")
	}
	if renderErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		markWorkflowPDFReview(result, "pdf_preflight_unavailable", renderErr.Error(), path)
		return nil
	}
	if !rendered.Passed || rendered.PDFPreflight == nil {
		markWorkflowPDFReview(result, "pdf_preflight_incomplete", "final PDF export or machine inspection is incomplete; see render_result.issues", path)
		return nil
	}
	for _, font := range rendered.PDFPreflight.Fonts {
		if !font.Embedded {
			markWorkflowPDFReview(result, "pdf_font_embedding_review", "PDF contains a font resource without a verified embedded font program; applicability requires review", rendered.PDFPath)
			break
		}
	}
	if len(rendered.PDFPreflight.OverflowCandidates) > 0 {
		markWorkflowPDFReview(result, "pdf_page_bounds_review", "PDF text or image bounds extend outside a visible page box; inspect the affected pages", rendered.PDFPath)
	}
	return nil
}

// cachedPreflightRenderer 优先复用按源 DOCX SHA256 命中的共享渲染 PDF 缓存，
// 避免 RunJob 内 layout_render_gate 与最终 PDF 预检对同一字节流重复冷启动 LibreOffice。
type cachedPreflightRenderer struct {
	cacheDir    string
	expectedSHA string
	fallback    renderverify.LibreOfficeRenderer
}

func (r cachedPreflightRenderer) RenderPDF(ctx context.Context, path, output string) (renderverify.PDFArtifact, error) {
	pdfPath := filepath.Join(output, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))+".pdf")
	if r.expectedSHA != "" {
		if ok, err := renderverify.LoadSharedPDFCache(r.cacheDir, r.expectedSHA, pdfPath); err == nil && ok {
			return renderverify.PDFArtifact{Path: pdfPath}, nil
		}
	}
	artifact, err := r.fallback.RenderPDF(ctx, path, output)
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	if r.expectedSHA != "" {
		_ = renderverify.StoreSharedPDFCache(r.cacheDir, r.expectedSHA, artifact.Path)
	}
	return artifact, nil
}

func markWorkflowPDFReview(result *workflow.RunResult, kind, message, target string) {
	result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{Kind: kind, Severity: "warning", Message: message, Target: target})
	result.VerifyResult.Passed = false
	result.VerifyResult.ComplianceStatus = "review_required"
	result.Status = workflow.StatusManualReview
}

func appendWorkflowPDFEvidence(report *formatcheck.Report, result verify.Result, outputSHA string) {
	rendered := result.RenderResult
	if rendered == nil || !rendered.Enabled {
		return
	}
	summary := &formatcheck.PDFDiagnostics{Status: formatcheck.NotVerified, SourceSHA256: rendered.SourceSHA256, PDFSHA256: rendered.PDFSHA256,
		PageCount: rendered.PageCount, VisualAcceptance: formatcheck.NotVerified, ReportLocation: "verify_result.render_result.pdf_preflight",
		Reason: "仅有机器观察；未完成全页截图、模板角色比对或独立复核"}
	report.PDFDiagnostics = summary
	if rendered.SourceSHA256 != outputSHA {
		summary.Status, summary.Reason = formatcheck.Conflict, "渲染来源SHA与最终DOCX不一致，不能沿用旧PDF证据"
		report.Checks[23].Status, report.Checks[23].Reason = formatcheck.Conflict, summary.Reason
		return
	}
	if rendered.PDFPreflight == nil {
		summary.Status, summary.Reason = formatcheck.Missing, "未生成最终PDF预检报告；详见任务警告和渲染日志"
		return
	}
	inspection := rendered.PDFPreflight
	if inspection.PDFSHA256 != rendered.PDFSHA256 || inspection.VisualAcceptance != "not_verified" {
		summary.Status, summary.Reason = formatcheck.Conflict, "PDF预检版本或验收声明与渲染证据冲突"
		report.Checks[23].Status, report.Checks[23].Reason = formatcheck.Conflict, summary.Reason
		return
	}
	if err := inspection.ValidateForPDF(rendered.PDFPath); err != nil {
		summary.Status, summary.Reason = formatcheck.Conflict, "PDF预检与当前实际文件不一致："+err.Error()
		report.Checks[23].Status, report.Checks[23].Reason = formatcheck.Conflict, summary.Reason
		return
	}
	summary.FontResources, summary.ImageDraws, summary.OverflowCandidates = len(inspection.Fonts), len(inspection.Images), len(inspection.OverflowCandidates)
	for _, font := range inspection.Fonts {
		if !font.Embedded {
			summary.UnembeddedFontResources++
		}
	}
	for id, scope := range map[string]string{
		"C10": "实际图件像素、绘制尺寸下的有效PPI和色彩空间；未与原图比对压缩，不预填统一DPI阈值",
		"C24": "实际PDF字体嵌入流、页面框及越界候选；机器测量不能代替截图目视或全页验收",
	} {
		report.AddEvidence(id, formatcheck.Evidence{SourceSHA256: outputSHA, ArtifactSHA256: rendered.PDFSHA256, Location: summary.ReportLocation,
			Method: "pdf_preflight", ToolVersion: inspection.SchemaVersion, CheckedAt: time.Now().UTC().Format(time.RFC3339), Scope: scope,
			Counts: map[string]int{"pages": inspection.PageCount, "font_resources": summary.FontResources, "unembedded_font_resources": summary.UnembeddedFontResources,
				"image_draws": summary.ImageDraws, "overflow_candidates": summary.OverflowCandidates}})
	}
}
