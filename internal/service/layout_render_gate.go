package service

import (
	"context"
	"fmt"
	"html"
	"log"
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

const maxOnlineLayoutRepairRounds = 2

func layoutDefectPenaltyScore(defects []renderverify.LayoutDefect) (score int, errorCount int) {
	for _, d := range defects {
		switch d.Severity {
		case renderverify.SeverityError, renderverify.SeverityFatal:
			score += 10
			errorCount++
		case renderverify.SeverityWarning:
			score += 2
		default:
			score += 1
		}
	}
	return score, errorCount
}

func isLayoutAuditStrictlyBetter(before, after []renderverify.LayoutDefect) bool {
	beforeScore, beforeErr := layoutDefectPenaltyScore(before)
	afterScore, afterErr := layoutDefectPenaltyScore(after)
	if afterErr > beforeErr {
		return false
	}
	return afterScore < beforeScore || (afterScore == beforeScore && len(after) < len(before))
}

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

	needBodyTotal := profile != nil && (profile.RulePack.BodyPageWrapper == "chinese_total" || profile.RulePack.PageNumbering == "chinese_page_total")
	opts := buildOnlineLayoutAuditOptions(docxPath, profile)
	initialReport, initialBodyTotal, err := auditDocxWithLibreOfficeOptions(ctx, renderer, docxPath, opts, needBodyTotal, true)
	if err != nil {
		fileprocessor.FormatLogPrintf(ctx, "在线渲染版面体检跳过：PDF 导出或解析失败 (%v)", err)
		return false, nil
	}

	report := initialReport
	bodyTotal := initialBodyTotal
	repaired := false

	// 最多执行 2 轮受控单调收敛自动回环修复
	for round := 0; round < maxOnlineLayoutRepairRounds; round++ {
		if report.Passed || !hasAutoFixableLayoutDefect(report.Defects) {
			break
		}
		backupBytes, backupErr := os.ReadFile(docxPath)
		beforeStruct, beforeErr := repaircontract.CaptureStructure(docxPath)
		if backupErr != nil {
			break
		}
		repairOnlineLayoutDefects(ctx, docxPath, profile, assignments, report.Defects)
		structureOK := true
		if beforeErr == nil {
			afterStruct, afterErr := repaircontract.CaptureStructure(docxPath)
			if afterErr != nil || len(repaircontract.ValidateStructurePreserved(beforeStruct, afterStruct)) > 0 {
				structureOK = false
			}
		}
		if !structureOK {
			_ = os.WriteFile(docxPath, backupBytes, 0600)
			break
		}
		reAudit, reBodyTotal, reErr := auditDocxWithLibreOfficeOptions(ctx, renderer, docxPath, opts, needBodyTotal, true)
		if reErr == nil && isLayoutAuditStrictlyBetter(report.Defects, reAudit.Defects) {
			report = reAudit
			bodyTotal = reBodyTotal
			repaired = true
			continue
		}
		_ = os.WriteFile(docxPath, backupBytes, 0600)
		break
	}

	// 若本轮触发过版面修复或目录页码/对齐存在偏差，自动二次同步 TOC 制表位与 PAGEREF 缓存，
	// 并在缓存更新后重跑一轮只读审计以同步 report、bodyTotal 与共享 PDF 缓存。
	needTOCRefresh := repaired
	hasTOCAlignDrift := false
	for _, d := range report.Defects {
		if d.Kind == "rendered_toc_page_mismatch" {
			needTOCRefresh = true
		}
		if d.Kind == "rendered_toc_alignment_drift" {
			needTOCRefresh = true
			hasTOCAlignDrift = true
		}
	}
	if needTOCRefresh {
		if hasTOCAlignDrift {
			if tabReps, tabErr := repairWorkflowTOCPageTabs(docxPath); tabErr == nil && len(tabReps) > 0 {
				repaired = true
				fileprocessor.FormatLogPrintf(ctx, "渲染门禁目录制表位修复：清理 %d 项页码前冲突制表位", len(tabReps))
			}
		}
		if tocRep, tocErr := refreshLocalTOC(ctx, docxPath); tocErr == nil && tocRep.Changed {
			repaired = true
			fileprocessor.FormatLogPrintf(ctx, "渲染门禁二次同步目录页码缓存：条目=%d 已验证=%d", tocRep.Entries, tocRep.Verified)
			if reAudit, reBodyTotal, reErr := auditDocxWithLibreOfficeOptions(ctx, renderer, docxPath, opts, needBodyTotal, true); reErr == nil {
				report = reAudit
				bodyTotal = reBodyTotal
			}
		}
	}

	// 利用本轮真实渲染得到的正文最大页码刷新页脚 SECTIONPAGES 缓存（保留动态域本身与 rPr）
	if bodyTotal > 0 {
		if cacheUpdated, cacheErr := updateFooterSectionPagesCache(docxPath, bodyTotal); cacheErr == nil && cacheUpdated {
			repaired = true
			fileprocessor.FormatLogPrintf(ctx, "页脚 SECTIONPAGES 缓存已同步更新为真实正文总页数：%d", bodyTotal)
			if refreshedPDF, refreshErr := renderAndCacheUpdatedDocxPDF(ctx, renderer, docxPath); refreshErr != nil {
				fileprocessor.FormatLogPrintf(ctx, "刷新 SECTIONPAGES 缓存后重导共享 PDF 失败：%v", refreshErr)
			} else if refreshedPDF {
				fileprocessor.FormatLogPrintf(ctx, "已用更新后的 SECTIONPAGES 缓存重新导出并写入共享 PDF 缓存")
			}
		}
	}

	sourceSHA, _ := pdfpreflight.FileSHA256(docxPath)
	attachLayoutAuditReportWithSHA(result, report, sourceSHA)
	for _, d := range report.Defects {
		result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.IssueFromLayoutDefect(d))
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
	report, _, err := auditDocxWithLibreOfficeAndBodyTotal(ctx, renderer, docxPath, opts)
	return report, err
}

func auditDocxWithLibreOfficeAndBodyTotal(
	ctx context.Context,
	renderer renderverify.LibreOfficeRenderer,
	docxPath string,
	opts renderverify.LayoutAuditOptions,
) (renderverify.LayoutAuditReport, int, error) {
	return auditDocxWithLibreOfficeOptions(ctx, renderer, docxPath, opts, true, false)
}

func auditDocxWithLibreOfficeOptions(
	ctx context.Context,
	renderer renderverify.LibreOfficeRenderer,
	docxPath string,
	opts renderverify.LayoutAuditOptions,
	needBodyTotal bool,
	cachePDF bool,
) (renderverify.LayoutAuditReport, int, error) {
	tmpDir, err := os.MkdirTemp(filepath.Dir(docxPath), "layout-gate-")
	if err != nil {
		return renderverify.LayoutAuditReport{}, 0, err
	}
	defer os.RemoveAll(tmpDir)

	renderCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	artifact, err := renderer.RenderPDF(renderCtx, docxPath, tmpDir)
	if err != nil {
		return renderverify.LayoutAuditReport{}, 0, err
	}
	if cachePDF {
		if sha, shaErr := pdfpreflight.FileSHA256(docxPath); shaErr == nil && sha != "" {
			_ = renderverify.StoreSharedPDFCache("", sha, artifact.Path)
		}
	}
	report, err := renderverify.AuditPDF(renderCtx, artifact.Path, opts)
	if err != nil {
		return renderverify.LayoutAuditReport{}, 0, err
	}
	bodyTotal := 0
	if needBodyTotal {
		extractor := renderverify.PythonPDFTextExtractor{Binary: opts.PythonBin}
		if extractor.Binary == "" {
			extractor.Binary = resolveTOCPythonBinary(renderCtx)
		}
		if pageTexts, textErr := extractor.ExtractPageTexts(artifact.Path); textErr == nil {
			bodyTotal = renderedBodyPageTotal(pageTexts)
		}
	}
	return report, bodyTotal, nil
}

func renderAndCacheUpdatedDocxPDF(
	ctx context.Context,
	renderer renderverify.LibreOfficeRenderer,
	docxPath string,
) (bool, error) {
	tmpDir, err := os.MkdirTemp(filepath.Dir(docxPath), "layout-gate-pdf-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmpDir)

	renderCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	artifact, err := renderer.RenderPDF(renderCtx, docxPath, tmpDir)
	if err != nil {
		return false, err
	}
	sha, shaErr := pdfpreflight.FileSHA256(docxPath)
	if shaErr != nil || sha == "" {
		return false, shaErr
	}
	if err := renderverify.StoreSharedPDFCache("", sha, artifact.Path); err != nil {
		return false, err
	}
	return true, nil
}

func buildOnlineLayoutAuditOptions(docxPath string, profile *templateprofile.Profile) renderverify.LayoutAuditOptions {
	expectStart := 0
	if profile != nil && profile.RulePack.BodyPageStart > 0 {
		expectStart = profile.RulePack.BodyPageStart
	}
	opts := renderverify.LayoutAuditOptions{
		TOCNoFooter:               profile != nil && profile.RulePack.TOCNoFooter,
		CheckCoverFooter:          true,
		CheckCaptionOrphan:        true,
		CheckPageNumberContinuity: true,
		CheckTOCPageConsistency:   true,
		CheckBottomOrphanHeading:  true,
		CheckHeaderFooterVisual:   true,
		CheckCoverOverflow:        true,
		ExpectBodyPageStart:       expectStart,
		FigureLandmarks:           extractWPGLandmarksFromDocx(docxPath),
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
	var isolatedAnchors []string
	var figureLandmarks []string
	var tableAnchors []string
	var captionAnchors []string
	minOverflowRatio := 0.0
	for _, d := range defects {
		if !d.AutoFixable {
			continue
		}
		kinds[d.Kind] = true
		switch d.Kind {
		case "rendered_isolated_heading_page", "rendered_bottom_orphan_heading":
			if d.AnchorText != "" {
				isolatedAnchors = append(isolatedAnchors, d.AnchorText)
			}
		case "rendered_figure_split_or_overflow":
			if d.AnchorText != "" {
				figureLandmarks = append(figureLandmarks, d.AnchorText)
			}
			if d.OverflowRatio > 0 && (minOverflowRatio == 0 || d.OverflowRatio < minOverflowRatio) {
				minOverflowRatio = d.OverflowRatio
			}
		case "rendered_table_narrow_wrap":
			if d.AnchorText != "" {
				tableAnchors = append(tableAnchors, d.AnchorText)
			}
		case "rendered_caption_orphan":
			if d.AnchorText != "" {
				captionAnchors = append(captionAnchors, d.AnchorText)
			}
		}
	}
	baseName := filepath.Base(docxPath)
	logRepairErr := func(step string, err error) {
		if err != nil {
			log.Printf("[LAYOUT_RENDER_GATE] repair step=%s docx=%s err=%v", step, baseName, err)
		}
	}
	if kinds["rendered_isolated_heading_page"] || kinds["rendered_bottom_orphan_heading"] {
		_, err := templateapply.RepairIsolatedHeadingPages(ctx, docxPath, isolatedAnchors)
		logRepairErr("RepairIsolatedHeadingPages", err)
	}
	if kinds["rendered_header_visual_defect"] || kinds["rendered_footer_off_center"] {
		_, err := templateapply.RepairHeaderFooterIndentationAndSpacing(ctx, docxPath)
		logRepairErr("RepairHeaderFooterIndentationAndSpacing", err)
	}
	if kinds["rendered_cover_overflow"] {
		_, err := templateapply.RepairCoverOverflowInDOCX(ctx, docxPath)
		logRepairErr("RepairCoverOverflowInDOCX", err)
	}
	if kinds["rendered_toc_alignment_drift"] {
		_, err := repairWorkflowTOCPageTabs(docxPath)
		logRepairErr("repairWorkflowTOCPageTabs", err)
	}
	if kinds["rendered_isolated_heading_page"] || kinds["rendered_blank_page"] {
		_, _, err := templateapply.PolishPostValidationLayoutInPlace(ctx, docxPath, profile)
		logRepairErr("PolishPostValidationLayoutInPlace", err)
		_, _, err = templateapply.RebuildManualTOCToNativeField(ctx, docxPath, profile, assignments)
		logRepairErr("RebuildManualTOCToNativeField", err)
	}
	if kinds["rendered_toc_footer_leak"] || kinds["rendered_cover_footer_leak"] {
		_, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, docxPath, profile, assignments)
		logRepairErr("ApplyMultiSectionHeaderFooterAndPageNumbering", err)
	}
	if kinds["rendered_figure_split_or_overflow"] {
		_, err := templateapply.RepairOverflowOrSplitFigures(ctx, docxPath, profile, minOverflowRatio, figureLandmarks)
		logRepairErr("RepairOverflowOrSplitFigures", err)
		_, err = transplant.NormalizeFinalDOCX(docxPath)
		logRepairErr("NormalizeFinalDOCX", err)
		_, err = templateapply.PolishInPlaceParagraphsPreservingCount(ctx, docxPath, profile)
		logRepairErr("PolishInPlaceParagraphsPreservingCount", err)
	}
	if kinds["rendered_table_narrow_wrap"] {
		_, err := templateapply.RepairCrampedTables(ctx, docxPath, profile, tableAnchors)
		logRepairErr("RepairCrampedTables", err)
		_, err = templateapply.ApplyTableFormatting(ctx, docxPath, profile)
		logRepairErr("ApplyTableFormatting", err)
	}
	if kinds["rendered_field_error"] {
		_, err := templateapply.RepairBrokenReferenceFields(ctx, docxPath)
		logRepairErr("RepairBrokenReferenceFields", err)
	}
	if kinds["rendered_caption_orphan"] {
		_, err := templateapply.RepairOrphanCaptions(ctx, docxPath, profile, captionAnchors)
		logRepairErr("RepairOrphanCaptions", err)
	}
	_, err := ooxmlpkg.RepairPropertyOrder(docxPath)
	logRepairErr("RepairPropertyOrder", err)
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
