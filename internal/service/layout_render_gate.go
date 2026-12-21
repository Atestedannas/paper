package service

import (
	"context"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/pdfpreflight"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/transplant"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

const renderLayoutGateDisabledEnv = "RENDER_LAYOUT_GATE_ENABLED"

var (
	gateWPGRunTextPattern = regexp.MustCompile(`(?s)<w:t(?:\s+[^>]*)?>(.*?)</w:t>`)
)

// runOnlineRenderLayoutGate 在最终冻结交付物前运行 LibreOffice PDF 版面通用体检，
// 并在检测到可自动修复缺陷时执行最多 1 轮受控回环修复；无法自动修复的缺陷按精确页码写入 RepairableIssues。
func runOnlineRenderLayoutGate(
	ctx context.Context,
	docxPath string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
	result *workflow.RunResult,
) (bool, error) {
	if result == nil {
		return false, nil
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv(renderLayoutGateDisabledEnv)), "false") {
		fileprocessor.FormatLogPrintf(ctx, "在线渲染版面体检已通过 %s=false 关闭", renderLayoutGateDisabledEnv)
		return false, nil
	}
	renderer := renderverify.LibreOfficeRenderer{}
	if !renderer.Available() {
		fileprocessor.FormatLogPrintf(ctx, "在线渲染版面体检跳过：当前环境未安装 LibreOffice")
		return false, nil
	}

	opts := buildOnlineLayoutAuditOptions(docxPath, profile)
	initialReport, err := auditDocxWithLibreOffice(ctx, renderer, docxPath, opts)
	if err != nil {
		fileprocessor.FormatLogPrintf(ctx, "在线渲染版面体检跳过：PDF 导出或解析失败 (%v)", err)
		return false, nil
	}

	report := initialReport
	repaired := false

	// 最多执行 1 轮受控自动回环修复
	if !initialReport.Passed && hasAutoFixableLayoutDefect(initialReport.Defects) {
		backupBytes, backupErr := os.ReadFile(docxPath)
		beforeStruct, beforeErr := repaircontract.CaptureStructure(docxPath)
		if backupErr == nil {
			repairOnlineLayoutDefects(ctx, docxPath, profile, assignments, initialReport.Defects)
			structureOK := true
			if beforeErr == nil {
				afterStruct, afterErr := repaircontract.CaptureStructure(docxPath)
				if afterErr != nil || len(repaircontract.ValidateStructurePreserved(beforeStruct, afterStruct)) > 0 {
					structureOK = false
				}
			}
			if structureOK {
				if reAudit, reErr := auditDocxWithLibreOffice(ctx, renderer, docxPath, opts); reErr == nil && len(reAudit.Defects) < len(initialReport.Defects) {
					report = reAudit
					repaired = true
				} else {
					_ = os.WriteFile(docxPath, backupBytes, 0600)
				}
			} else {
				_ = os.WriteFile(docxPath, backupBytes, 0600)
			}
		}
	}

	sourceSHA, _ := pdfpreflight.FileSHA256(docxPath)
	attachLayoutAuditReportWithSHA(result, report, sourceSHA)
	for _, d := range report.Defects {
		result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.Issue{
			Kind:     d.Kind,
			Severity: string(d.Severity),
			Message:  d.Message,
			Target:   d.Target,
		})
	}
	if len(report.Defects) > 0 {
		result.VerifyResult.Passed = false
		result.Status = workflow.StatusManualReview
		result.VerifyResult.ComplianceStatus = "review_required"
	}

	fileprocessor.FormatLogPrintf(
		ctx,
		"在线渲染版面体检（%s）：总页数=%d；初始缺陷=%d；回环修复=%t；最终遗留缺陷=%d",
		report.Extractor, report.PageCount, len(initialReport.Defects), repaired, len(report.Defects),
	)
	for _, d := range report.Defects {
		fileprocessor.FormatLogPrintf(ctx, "  [渲染版面遗留问题] kind=%s page=%d msg=%s", d.Kind, d.Page, d.Message)
	}
	return repaired, nil
}

func auditDocxWithLibreOffice(
	ctx context.Context,
	renderer renderverify.LibreOfficeRenderer,
	docxPath string,
	opts renderverify.LayoutAuditOptions,
) (renderverify.LayoutAuditReport, error) {
	tmpDir, err := os.MkdirTemp(filepath.Dir(docxPath), "layout-gate-")
	if err != nil {
		return renderverify.LayoutAuditReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	renderCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	artifact, err := renderer.RenderPDF(renderCtx, docxPath, tmpDir)
	if err != nil {
		return renderverify.LayoutAuditReport{}, err
	}
	return renderverify.AuditPDF(renderCtx, artifact.Path, opts)
}

func buildOnlineLayoutAuditOptions(docxPath string, profile *templateprofile.Profile) renderverify.LayoutAuditOptions {
	opts := renderverify.LayoutAuditOptions{
		TOCNoFooter:      profile != nil && profile.RulePack.TOCNoFooter,
		CheckCoverFooter: true,
		FigureLandmarks:  extractWPGLandmarksFromDocx(docxPath),
	}
	if opts.PythonBin == "" {
		opts.PythonBin = strings.TrimSpace(os.Getenv("PDF_TEXT_PYTHON"))
	}
	return opts
}

func extractWPGLandmarksFromDocx(docxPath string) []renderverify.FigureLandmarkRule {
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return nil
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil
	}
	docXML := string(docBytes)
	if !strings.Contains(docXML, "<wpg:wgp") {
		return nil
	}

	var landmarks []renderverify.FigureLandmarkRule
	searchFrom := 0
	figIdx := 0
	for {
		wpgRel := strings.Index(docXML[searchFrom:], "<wpg:wgp")
		if wpgRel < 0 {
			break
		}
		start := searchFrom + wpgRel
		endRel := strings.Index(docXML[start:], "</wpg:wgp>")
		if endRel < 0 {
			break
		}
		block := docXML[start : start+endRel+len("</wpg:wgp>")]
		searchFrom = start + endRel + len("</wpg:wgp>")
		figIdx++

		var nodes []string
		for _, m := range gateWPGRunTextPattern.FindAllStringSubmatch(block, -1) {
			if len(m) != 2 {
				continue
			}
			txt := strings.Join(strings.Fields(html.UnescapeString(m[1])), "")
			if len([]rune(txt)) >= 3 {
				nodes = append(nodes, txt)
			}
		}
		if len(nodes) >= 2 && nodes[0] != nodes[len(nodes)-1] {
			landmarks = append(landmarks, renderverify.FigureLandmarkRule{
				Name:      fmt.Sprintf("分组流程图#%d", figIdx),
				StartText: nodes[0],
				EndText:   nodes[len(nodes)-1],
			})
		}
	}
	return landmarks
}

func hasAutoFixableLayoutDefect(defects []renderverify.LayoutDefect) bool {
	for _, d := range defects {
		if d.AutoFixable {
			return true
		}
	}
	return false
}

func repairOnlineLayoutDefects(
	ctx context.Context,
	docxPath string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
	defects []renderverify.LayoutDefect,
) {
	kinds := map[string]bool{}
	for _, d := range defects {
		if d.AutoFixable {
			kinds[d.Kind] = true
		}
	}
	if kinds["rendered_isolated_heading_page"] || kinds["rendered_blank_page"] {
		_, _, _ = templateapply.PolishPostValidationLayoutInPlace(ctx, docxPath, profile)
		_, _, _ = templateapply.RebuildManualTOCToNativeField(ctx, docxPath, profile, assignments)
	}
	if kinds["rendered_toc_footer_leak"] || kinds["rendered_cover_footer_leak"] {
		_, _ = templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, docxPath, profile, assignments)
	}
	if kinds["rendered_figure_split_or_overflow"] {
		_, _ = transplant.NormalizeFinalDOCX(docxPath)
		_, _ = templateapply.PolishInPlaceParagraphsPreservingCount(ctx, docxPath, profile)
	}
	if kinds["rendered_table_narrow_wrap"] {
		_, _ = templateapply.ApplyTableFormatting(ctx, docxPath, profile)
	}
	_, _ = ooxmlpkg.RepairPropertyOrder(docxPath)
}

func attachLayoutAuditReport(result *workflow.RunResult, report renderverify.LayoutAuditReport) {
	attachLayoutAuditReportWithSHA(result, report, "")
}

func attachLayoutAuditReportWithSHA(result *workflow.RunResult, report renderverify.LayoutAuditReport, sourceSHA string) {
	if result == nil {
		return
	}
	if result.VerifyResult.RenderResult == nil {
		result.VerifyResult.RenderResult = &renderverify.Result{
			Enabled:      true,
			SourceSHA256: sourceSHA,
			PageCount:    report.PageCount,
			Passed:       report.Passed,
			LayoutAudit:  &report,
		}
		return
	}
	if sourceSHA != "" && result.VerifyResult.RenderResult.SourceSHA256 == "" {
		result.VerifyResult.RenderResult.SourceSHA256 = sourceSHA
	}
	result.VerifyResult.RenderResult.LayoutAudit = &report
	if !report.Passed {
		result.VerifyResult.RenderResult.Passed = false
	}
}
