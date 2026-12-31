package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/transplant"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

type humanGradeAuditPair struct {
	ThesisCode string
	ThesisRel  string
	SchoolCode string
}

type dimSummary struct {
	Name    string
	Pass    int
	Total   int
	Details []string
}

func (d *dimSummary) record(ok bool, detail string) {
	d.Total++
	if ok {
		d.Pass++
		return
	}
	if len(d.Details) < 5 {
		d.Details = append(d.Details, detail)
	}
}

func (d dimSummary) format() string {
	if d.Total == 0 {
		return fmt.Sprintf("%s=N/A", d.Name)
	}
	return fmt.Sprintf("%s=%d/%d(%.1f%%)", d.Name, d.Pass, d.Total, float64(d.Pass)*100.0/float64(d.Total))
}

var (
	auditTopLevelElemRe = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>|<w:p\b[^>]*/\s*>|<w:tbl\b[^>]*>.*?</w:tbl>`)
	auditTableRowRe     = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	auditTableCellRe    = regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	auditSectPrRe       = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>`)
	auditOutlineLvlRe   = regexp.MustCompile(`<w:outlineLvl\b[^>]*w:val="(\d+)"`)
	auditOMathRe        = regexp.MustCompile(`<m:oMath(?:\s|>|/)`)
	auditTallMathRe     = regexp.MustCompile(`<m:(?:f|rad|sSub|sSup|sSubSup|nary|eqArr|m)\b`)
	auditDrawingRe      = regexp.MustCompile(`<w:drawing(?:\s|>|/)`)
	auditPictRe         = regexp.MustCompile(`<w:pict(?:\s|>|/)`)
	auditInstrTextRe    = regexp.MustCompile(`(?s)<w:instrText\b[^>]*>(.*?)</w:instrText>`)
	auditTextRe         = regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
	auditFooterRefRe    = regexp.MustCompile(`<w:footerReference\b[^>]*r:id="([^"]+)"`)
	auditHeaderRefRe    = regexp.MustCompile(`<w:headerReference\b[^>]*r:id="([^"]+)"`)
	auditIndTagRe       = regexp.MustCompile(`<w:ind\b[^>]*/>`)
	auditRelTargetRe    = regexp.MustCompile(`<Relationship\b[^>]*Id="([^"]+)"[^>]*Target="([^"]+)"`)
	auditRelTargetAltRe = regexp.MustCompile(`<Relationship\b[^>]*Target="([^"]+)"[^>]*Id="([^"]+)"`)
	auditPgNumTypeRe    = regexp.MustCompile(`<w:pgNumType\b[^>]*>`)
	auditLineRuleExact  = regexp.MustCompile(`<w:spacing\b[^>]*w:lineRule="exact"`)
	auditVertSupRe      = regexp.MustCompile(`<w:vertAlign\b[^>]*w:val="superscript"`)
	auditDirtyBrTailRe  = regexp.MustCompile(`(?s)<w:br\s*/>(?:\s|<w:rPr>.*?</w:rPr>|</w:r>)*</w:p>\s*$`)
	auditSingleRunCite  = regexp.MustCompile(`\[(\d{1,3}(?:\s*[-–—,，]\s*\d{1,3})*)\]`)
	auditRunTagRe       = regexp.MustCompile(`(?s)<w:r(?:\s[^>]*)?>.*?</w:r>`)
	auditInlineGuardRe  = regexp.MustCompile(`(?i)(?:参考文献|文献|参见|参考|引自|见|如|第|图|表|公式|式|颜色空间|色彩空间|空间|(?:范围|区间|取值|值域)为?|维度|向量|矩阵|数组|索引|下标|坐标|像素|通道|集合|列表|元素|参数|权重|阈值|等级|级别|阶段|步骤|属于|∈|=|:|：|references?|refs?\.?|fig\.?|table|eq\.?|\brange|\binterval|\bspace|\barray|\bindex|\bmatrix|\bvector|\bset|\bdim|\bshape|\bin)$`)
)

// TestHumanGradeProductionPipelineMultiDimAudit 按 paper_workflow_service.go 完整 12 步生产链路
// 在代表性高校模板 × 3 篇真实学生原稿上跑出 6 维人工审阅级体检雷达（只诊断、不跳过任何后置工序）。
func TestHumanGradeProductionPipelineMultiDimAudit(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow 12-step multi-dim audit in -short mode")
	}
	repoRoot := filepath.Join("..", "..")
	schoolByCode := map[string]multiSchoolCase{}
	for _, sc := range allWorkspaceSchoolBenchmarks {
		schoolByCode[sc.Code] = sc
	}

	pairs := []humanGradeAuditPair{
		{"LU_THESIS", "uploads/cq/19软工9半卢堰鑫.docx", "CQRWST"},
		{"LU_THESIS", "uploads/cq/19软工9半卢堰鑫.docx", "CQIE"},
		{"LU_THESIS", "uploads/cq/19软工9半卢堰鑫.docx", "ZJU"},
		{"LU_THESIS", "uploads/cq/19软工9半卢堰鑫.docx", "SEU"},
		{"USER_DOCX", "uploads/user.docx", "CQRWST"},
		{"USER_DOCX", "uploads/user.docx", "CQWU"},
		{"SONG_2024", "output/public-theses-20261001/song-2024-original.docx", "CQRWST"},
		{"SONG_2024", "output/public-theses-20261001/song-2024-original.docx", "NANKAI"},
	}

	ctx := context.Background()
	for _, pair := range pairs {
		sc, ok := schoolByCode[pair.SchoolCode]
		if !ok {
			t.Fatalf("unknown school code %s", pair.SchoolCode)
		}
		srcPath := filepath.Join(repoRoot, filepath.FromSlash(pair.ThesisRel))
		tplPath := filepath.Join(repoRoot, filepath.FromSlash(sc.Rel))
		if _, err := os.Stat(srcPath); err != nil {
			t.Logf("[SKIP] thesis missing: %s", srcPath)
			continue
		}
		if _, err := os.Stat(tplPath); err != nil {
			t.Logf("[SKIP] template missing: %s", tplPath)
			continue
		}
		name := pair.ThesisCode + "__" + pair.SchoolCode
		t.Run(name, func(t *testing.T) {
			runHumanGradeMultiDimAuditPair(t, ctx, pair, sc, srcPath, tplPath)
		})
	}
}

func runHumanGradeMultiDimAuditPair(
	t *testing.T,
	ctx context.Context,
	pair humanGradeAuditPair,
	sc multiSchoolCase,
	srcPath, tplPath string,
) {
	t.Helper()
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	outDocx := filepath.Join(t.TempDir(), pair.ThesisCode+"_"+sc.Code+"_final.docx")
	if err := os.WriteFile(outDocx, srcBytes, 0o644); err != nil {
		t.Fatalf("write copy: %v", err)
	}

	// 记录原稿基线（公式/图/AST）
	srcDocXML := readDocXMLFromPath(t, srcPath)
	srcOMathCount := len(auditOMathRe.FindAllString(srcDocXML, -1))
	srcDrawingCount := len(auditDrawingRe.FindAllString(srcDocXML, -1))
	srcPictCount := len(auditPictRe.FindAllString(srcDocXML, -1))

	beforeAST, err := paperast.Extract(srcPath)
	if err != nil {
		t.Fatalf("Extract beforeAST: %v", err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))

	profile, err := templateprofile.Build(ctx, tplPath, templateprofile.Options{})
	if err != nil {
		t.Fatalf("templateprofile.Build: %v", err)
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)

	var authorized []repaircontract.AuthorizedTextRewrite
	appendRewrites := func(rws []templateapply.NumberingRewrite) {
		for _, rw := range rws {
			authorized = append(authorized, repaircontract.AuthorizedTextRewrite{
				Before: rw.Before, After: rw.After, Reason: rw.Reason,
			})
		}
	}

	// ── 完整 12 步生产流水线（对齐 paper_workflow_service.go:1266-1465）──
	// 1. 拷贝模板页眉页脚
	if err := fileprocessor.CopyTemplateHeaderFooter(tplPath, outDocx, nil); err != nil {
		t.Fatalf("step1 CopyTemplateHeaderFooter: %v", err)
	}
	// 2. 页面设置与运行期页眉格式
	if _, err := templateapply.ApplyTemplateProfilePageSetup(ctx, outDocx, profile); err != nil {
		t.Fatalf("step2a ApplyTemplateProfilePageSetup: %v", err)
	}
	if _, err := templateapply.ApplyTemplateProfileRunningFormatting(ctx, outDocx, profile); err != nil {
		t.Fatalf("step2b ApplyTemplateProfileRunningFormatting: %v", err)
	}
	// 3. 脏格式清理
	beforeAlignAST, alignASTErr := paperast.Extract(outDocx)
	dirtyCleaned, dirtyRewrites, err := templateapply.CleanDirtyFormattingWithRewrites(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("step3 CleanDirtyFormattingWithRewrites: %v", err)
	}
	appendRewrites(dirtyRewrites)
	// 4. 标题/题注编号对齐
	alignedRewrites, err := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("step4 ApplyTemplateNumberingAndCaptionAlignment: %v", err)
	}
	appendRewrites(alignedRewrites)
	// 5. 学术文本微规范化
	microRewrites, err := templateapply.ApplyAcademicTextMicroNormalization(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("step5 ApplyAcademicTextMicroNormalization: %v", err)
	}
	appendRewrites(microRewrites)
	if (dirtyCleaned > 0 || len(alignedRewrites) > 0 || len(microRewrites) > 0) && alignASTErr == nil {
		if afterAlignAST, aErr := paperast.Extract(outDocx); aErr == nil {
			assignments = syncRoleAssignmentsAcrossInPlaceTextRewrite(beforeAlignAST, afterAlignAST, assignments)
		}
	}
	// 6. 正文末尾编号公式独立成段
	assignments, _, err = repairWorkflowNumberedMath(ctx, outDocx, assignments)
	if err != nil {
		t.Fatalf("step6 repairWorkflowNumberedMath: %v", err)
	}
	// 7. 应用 RoleFormatPlan + 幂等校验
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("step7a ApplyRoleFormatPlan: %v", err)
	}
	idempotentPending, err := templateapply.CheckRoleFormatPlan(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("step7b CheckRoleFormatPlan: %v", err)
	}
	// 8. 带圈注释与方括号文献引用上标
	circledChanges, err := templateapply.ApplyInlineCircledNoteSuperscripts(ctx, outDocx, assignments)
	if err != nil {
		t.Fatalf("step8a ApplyInlineCircledNoteSuperscripts: %v", err)
	}
	citationChanges, err := templateapply.ApplyInlineBracketCitationSuperscripts(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("step8b ApplyInlineBracketCitationSuperscripts: %v", err)
	}
	// 9. 就地结构微调
	beforePolishAST, polishASTErr := paperast.Extract(outDocx)
	polishRewrites, err := templateapply.PolishInPlaceParagraphsPreservingCount(ctx, outDocx, profile)
	if err != nil {
		t.Fatalf("step9 PolishInPlaceParagraphsPreservingCount: %v", err)
	}
	if len(polishRewrites) > 0 {
		appendRewrites(polishRewrites)
		if polishASTErr == nil {
			if afterPolishAST, aErr := paperast.Extract(outDocx); aErr == nil {
				assignments = syncRoleAssignmentsAcrossInPlaceTextRewrite(beforePolishAST, afterPolishAST, assignments)
			}
		}
	}
	// 10. 表格格式化 + 纯图段落居中归一化
	if _, err := templateapply.ApplyTableFormatting(ctx, outDocx, profile); err != nil {
		t.Fatalf("step10a ApplyTableFormatting: %v", err)
	}
	if _, err := templateapply.NormalizeStandaloneFigureParagraphs(ctx, outDocx, assignments, profile); err != nil {
		t.Fatalf("step10b NormalizeStandaloneFigureParagraphs: %v", err)
	}
	// 11. 多节页眉页脚与页码 + 独立公式双制表位 + 物理排版层 + 脚注
	if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("step11a ApplyMultiSectionHeaderFooterAndPageNumbering: %v", err)
	}
	_, formulaRewrites, err := templateapply.NormalizeDisplayFormulaTabStopsWithRewrites(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("step11b NormalizeDisplayFormulaTabStopsWithRewrites: %v", err)
	}
	appendRewrites(formulaRewrites)
	if _, err := templateapply.NormalizeDocumentPhysicalLayer(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("step11c NormalizeDocumentPhysicalLayer: %v", err)
	}
	if _, err := templateapply.FormatFootnotesInDOCX(ctx, outDocx, profile); err != nil {
		t.Fatalf("step11d FormatFootnotesInDOCX: %v", err)
	}
	// 12. 原生 TOC 重建 + NormalizeFinalDOCX + 重施表格 + 封面标题归一化 + 属性顺序修复
	if _, nextAssigns, err := templateapply.RebuildManualTOCToNativeField(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("step12a RebuildManualTOCToNativeField: %v", err)
	} else {
		assignments = nextAssigns
	}
	if _, err := transplant.NormalizeFinalDOCX(outDocx); err != nil {
		t.Fatalf("step12b NormalizeFinalDOCX: %v", err)
	}
	if _, err := templateapply.ApplyTableFormatting(ctx, outDocx, profile); err != nil {
		t.Fatalf("step12c ApplyTableFormatting(re-apply): %v", err)
	}
	if _, err := templateapply.NormalizeCoverTitleFormat(ctx, outDocx); err != nil {
		t.Fatalf("step12d NormalizeCoverTitleFormat: %v", err)
	}
	if _, err := templateapply.NormalizeCoverInfoTableAndDateFormat(ctx, outDocx, profile); err != nil {
		t.Fatalf("step12d2 NormalizeCoverInfoTableAndDateFormat: %v", err)
	}
	if _, err := ooxmlpkg.RepairPropertyOrder(outDocx); err != nil {
		t.Fatalf("step12e RepairPropertyOrder: %v", err)
	}

	// ── 读取终态产物 ──
	finalPkg, err := ooxmlpkg.Open(outDocx)
	if err != nil {
		t.Fatalf("open final docx: %v", err)
	}
	docBytes, ok := finalPkg.Get("word/document.xml")
	if !ok {
		t.Fatalf("final docx missing word/document.xml")
	}
	docXML := string(docBytes)
	relsBytes, _ := finalPkg.Get("word/_rels/document.xml.rels")
	relsMap := parseRelTargets(string(relsBytes))
	elems := auditTopLevelElemRe.FindAllString(docXML, -1)

	afterAST, err := paperast.Extract(outDocx)
	if err != nil {
		t.Fatalf("Extract afterAST: %v", err)
	}

	// ── D1: 终态内容保全 & RoleFormatPlan 终态合规率 & 幂等性 ──
	d1 := dimSummary{Name: "D1_RolePlanFinal"}
	contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeAST, afterAST, authorized)
	roleIssues, roleErr := templateapply.ValidateRoleFormatPlan(ctx, outDocx, profile, assignments)
	if roleErr != nil {
		t.Fatalf("final ValidateRoleFormatPlan: %v", roleErr)
	}
	badByNode := map[string]string{}
	for _, iss := range roleIssues {
		key := strings.ToUpper(iss.NodeID)
		if _, exists := badByNode[key]; !exists {
			badByNode[key] = fmt.Sprintf("%s(%s:want=%s,got=%s)", iss.Role, iss.Property, iss.Expected, iss.Actual)
		}
	}
	for _, a := range assignments {
		if a.Role == "" || a.Role == "unknown" || a.Role == "cover" || strings.Contains(a.Role, "declaration") {
			continue
		}
		bad, hasBad := badByNode[strings.ToUpper(a.NodeID)]
		d1.record(!hasBad, bad)
	}
	if len(contentIssues) > 0 {
		t.Errorf("[%s] D1 content preservation FAILED (%d issues): first=%+v", pair.ThesisCode+"__"+sc.Code, len(contentIssues), contentIssues[0])
	}

	// 建立 NodeID/Index -> role 映射
	roleByIndex := map[int]string{}
	for _, a := range assignments {
		roleByIndex[a.Index] = a.Role
	}
	paraIdxByID := map[string]int{}
	for _, n := range paperast.ExtractDocumentXML(docXML).Nodes {
		if n.NodeType == "paragraph" {
			paraIdxByID[strings.ToUpper(n.NodeID)] = n.Index
		}
	}
	roleByElem := map[int]string{}
	for _, a := range assignments {
		if idx, found := paraIdxByID[strings.ToUpper(a.NodeID)]; found {
			roleByElem[idx] = a.Role
		} else {
			roleByElem[a.Index] = a.Role
		}
	}

	// ── D2: 三线表出版级体检 ──
	d2 := dimSummary{Name: "D2_Tables"}
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:tbl") {
			continue
		}
		rows := auditTableRowRe.FindAllString(el, -1)
		if len(rows) < 2 {
			continue
		}
		maxCells := 0
		for _, r := range rows {
			if c := len(auditTableCellRe.FindAllString(r, -1)); c > maxCells {
				maxCells = c
			}
		}
		// 跳过所有行均为单列的代码框/文本框表
		if maxCells <= 1 {
			continue
		}
		firstRowCells := len(auditTableCellRe.FindAllString(rows[0], -1))
		// 排除前置审批/评语/签字/封面受保护表（与 table_format.go 保护规则一致）
		if i < 20 && firstRowCells <= 2 {
			continue
		}
		tblPlain := auditExtractPlainText(el)
		isProtectedApproval := false
		for _, mk := range []string{"指导教师评语", "评阅教师评语", "答辩情况", "答辩委员会", "作者签名", "导师签名", "设计（论文）题目", "课题论证", "开题报告"} {
			if strings.Contains(tblPlain, mk) {
				isProtectedApproval = true
				break
			}
		}
		if isProtectedApproval {
			continue
		}
		wantThreeLine := strings.EqualFold(strings.TrimSpace(profile.RulePack.TableStyle), "three-line")
		noVert := !wantThreeLine || (strings.Contains(el, `<w:left w:val="nil"`) && strings.Contains(el, `<w:right w:val="nil"`) && strings.Contains(el, `<w:insideV w:val="nil"`))
		hasHoriz := !wantThreeLine || (strings.Contains(el, `<w:top w:val="single"`) && strings.Contains(el, `<w:bottom w:val="single"`) &&
			(strings.Contains(el, `<w:insideH w:val="single"`) || strings.Contains(rows[0], `<w:bottom w:val="single"`)))
		hasHeader := strings.Contains(rows[0], `<w:tblHeader`)
		allCantSplit := true
		for _, r := range rows {
			if !strings.Contains(r, `<w:cantSplit`) {
				allCantSplit = false
				break
			}
		}
		captionOK := true
		if i > 0 && roleByElem[i-1] == "table_caption" && !strings.Contains(elems[i-1], `<w:keepNext`) {
			captionOK = false
		}
		ok := noVert && hasHoriz && hasHeader && allCantSplit && captionOK
		var errs []string
		if !noVert {
			errs = append(errs, "vertBorder")
		}
		if !hasHoriz {
			errs = append(errs, "horizBorder")
		}
		if !hasHeader {
			errs = append(errs, "tblHeader")
		}
		if !allCantSplit {
			errs = append(errs, "cantSplit")
		}
		if !captionOK {
			errs = append(errs, "capKeepNext")
		}
		d2.record(ok, fmt.Sprintf("tbl#%d(%s)", i, strings.Join(errs, ",")))
	}

	// ── D3: 多节页眉页脚与页码体检 ──
	d3 := dimSummary{Name: "D3_SectionsHF"}
	sects := auditSectPrRe.FindAllString(docXML, -1)
	oldCQLeak := false
	if sc.Code != "CQIE" {
		for _, part := range finalPkg.Names() {
			if strings.HasPrefix(part, "word/header") && strings.HasSuffix(part, ".xml") {
				if raw, ok := finalPkg.Get(part); ok && strings.Contains(string(raw), "重庆工程学院") {
					oldCQLeak = true
				}
			}
		}
	}
	d3.record(!oldCQLeak, "old_cqie_header_leak")
	if profile.PageSetup.MarginLeftTwips != "" {
		marginOKCount := 0
		for si, sp := range sects {
			ok := strings.Contains(sp, `w:left="`+profile.PageSetup.MarginLeftTwips+`"`) &&
				strings.Contains(sp, `w:top="`+profile.PageSetup.MarginTopTwips+`"`)
			if ok {
				marginOKCount++
			}
			d3.record(ok, fmt.Sprintf("sect#%d_margin_mismatch", si))
		}
	}
	if len(sects) > 0 {
		hasBodyDecimalStart1 := false
		for _, sp := range sects {
			if tag := auditPgNumTypeRe.FindString(sp); tag != "" && strings.Contains(tag, `w:fmt="decimal"`) && strings.Contains(tag, `w:start="1"`) {
				hasBodyDecimalStart1 = true
				break
			}
		}
		d3.record(hasBodyDecimalStart1, "missing_body_pgNumType_decimal_start_1")
	}
	// 当模板明确 TOCNoFooter==true 时，检查目录所在节的页脚不含 PAGE 域
	if profile.RulePack.TOCNoFooter {
		tocSecOK := true
		tocSecErr := ""
		// 按顶层段落推进识别节索引，找到首个 toc_title/toc_entry 所在节
		secIdx := 0
		tocSecIdx := -1
		for i, el := range elems {
			if tocSecIdx < 0 && (roleByElem[i] == "toc_title" || roleByElem[i] == "toc_entry") {
				tocSecIdx = secIdx
			}
			if strings.Contains(el, "<w:sectPr") {
				secIdx++
			}
		}
		if tocSecIdx >= 0 && tocSecIdx < len(sects) {
			for _, m := range auditFooterRefRe.FindAllStringSubmatch(sects[tocSecIdx], -1) {
				target := relsMap[m[1]]
				part := strings.TrimPrefix(target, "/")
				if !strings.HasPrefix(part, "word/") {
					part = "word/" + part
				}
				if raw, ok := finalPkg.Get(part); ok && strings.Contains(string(raw), " PAGE ") {
					tocSecOK = false
					tocSecErr = fmt.Sprintf("toc_sect#%d_footer_has_PAGE(%s)", tocSecIdx, part)
					break
				}
			}
		}
		d3.record(tocSecOK, tocSecErr)
	}

	// ── D4: 原生 TOC 与标题大纲级别体检 ──
	d4 := dimSummary{Name: "D4_OutlineTOC"}
	hasNativeTOC := false
	hasDirtyTOC := false
	for _, m := range auditInstrTextRe.FindAllStringSubmatch(docXML, -1) {
		if strings.Contains(strings.ToUpper(m[1]), "TOC ") || strings.TrimSpace(strings.ToUpper(m[1])) == "TOC" {
			hasNativeTOC = true
			break
		}
	}
	if hasNativeTOC {
		hasDirtyTOC = strings.Contains(docXML, `w:dirty="true"`) || strings.Contains(docXML, `<w:updateFields w:val="true"`)
		if rawSet, ok := finalPkg.Get("word/settings.xml"); ok && strings.Contains(string(rawSet), `updateFields`) {
			hasDirtyTOC = true
		}
	}
	d4.record(hasNativeTOC && hasDirtyTOC, fmt.Sprintf("nativeTOC=%t,dirty=%t", hasNativeTOC, hasDirtyTOC))
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		role := roleByElem[i]
		m := auditOutlineLvlRe.FindStringSubmatch(el)
		switch role {
		case "heading_1":
			ok := len(m) == 2 && m[1] == "0"
			d4.record(ok, fmt.Sprintf("h1#%d_outline=%v", i, m))
		case "heading_2":
			ok := len(m) == 2 && m[1] == "1"
			d4.record(ok, fmt.Sprintf("h2#%d_outline=%v", i, m))
		case "heading_3":
			ok := len(m) == 2 && m[1] == "2"
			d4.record(ok, fmt.Sprintf("h3#%d_outline=%v", i, m))
		case "body", "figure_caption", "table_caption":
			if len(m) == 2 && (m[1] == "0" || m[1] == "1" || m[1] == "2" || m[1] == "3") {
				d4.record(false, fmt.Sprintf("%s#%d_outline_leak=%s", role, i, m[1]))
			} else {
				d4.record(true, "")
			}
		}
	}

	// ── D5: 公式与图文保真体检 ──
	d5 := dimSummary{Name: "D5_MathFigure"}
	outOMathCount := len(auditOMathRe.FindAllString(docXML, -1))
	outDrawingCount := len(auditDrawingRe.FindAllString(docXML, -1))
	outPictCount := len(auditPictRe.FindAllString(docXML, -1))
	d5.record(outOMathCount == srcOMathCount, fmt.Sprintf("oMath:%d->%d", srcOMathCount, outOMathCount))
	d5.record(outDrawingCount >= srcDrawingCount, fmt.Sprintf("drawing:%d->%d", srcDrawingCount, outDrawingCount))
	d5.record(outPictCount >= srcPictCount, fmt.Sprintf("pict:%d->%d", srcPictCount, outPictCount))
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		if auditTallMathRe.MatchString(el) {
			d5.record(!auditLineRuleExact.MatchString(el), fmt.Sprintf("tallMath#%d_exact_clip", i))
		}
		txt := strings.TrimSpace(auditExtractPlainText(el))
		if (strings.Contains(el, "<w:drawing") || strings.Contains(el, "<w:pict")) && txt == "" {
			if roleByElem[i] != "cover" && i > 5 {
				d5.record(strings.Contains(el, `w:val="center"`), fmt.Sprintf("fig#%d_not_center", i))
			}
		}
	}

	// ── D6: 脏格式清零与学术微规范体检 ──
	d6 := dimSummary{Name: "D6_CleanMicro"}
	supCount := 0
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		if auditVertSupRe.MatchString(el) {
			supCount++
		}
		role := roleByElem[i]
		if role != "body" && role != "abstract_body" {
			continue
		}
		txt := auditExtractPlainText(el)
		if txt == "" {
			continue
		}
		hasDirtySpace := strings.HasPrefix(txt, "  ") || strings.HasPrefix(txt, "\u3000")
		hasZeroWidth := strings.ContainsRune(txt, '\u200b') || strings.ContainsRune(txt, '\ufeff')
		hasTailBr := auditDirtyBrTailRe.MatchString(el)
		var errs []string
		if hasDirtySpace {
			errs = append(errs, "leadSpace")
		}
		if hasZeroWidth {
			errs = append(errs, "zeroWidth")
		}
		if hasTailBr {
			errs = append(errs, "tailBr")
		}
		d6.record(len(errs) == 0, fmt.Sprintf("p#%d(%s):%q", i, strings.Join(errs, ","), truncateRunes(txt, 24)))
	}

	// ── D7: 页眉零脏占位符、引用上标生效与参考文献整洁度体检 ──
	d7 := dimSummary{Name: "D7_HeaderCiteRef"}
	badHeaderTokens := []string{"XXX", "××", "202X", "毕业论文（设计）题目", "毕业设计（论文）题目", "论文题目", "双击页眉", "修改此处", "（居中", "小四号）", "小五号）"}
	headerCount := 0
	for _, part := range finalPkg.Names() {
		if !strings.HasPrefix(part, "word/header") || !strings.HasSuffix(part, ".xml") {
			continue
		}
		raw, ok := finalPkg.Get(part)
		if !ok {
			continue
		}
		headerCount++
		hTxt := auditExtractPlainText(string(raw))
		if strings.TrimSpace(hTxt) == "" {
			continue
		}
		for _, tok := range badHeaderTokens {
			d7.record(!strings.Contains(hTxt, tok), fmt.Sprintf("hdr=%s has %q in %q", part, tok, truncateRunes(hTxt, 32)))
		}
	}
	if headerCount == 0 {
		d7.record(true, "")
	}
	if strings.EqualFold(strings.TrimSpace(profile.RulePack.CitationStyle), "superscript_bracket") {
		srcHasCite := false
		for _, el := range auditTopLevelElemRe.FindAllString(srcDocXML, -1) {
			if strings.HasPrefix(el, "<w:p") {
				tStr := strings.TrimSpace(auditExtractPlainText(el))
				if tStr != "" && !strings.HasPrefix(tStr, "[") && auditSingleRunCite.MatchString(tStr) {
					srcHasCite = true
					break
				}
			}
		}
		if srcHasCite {
			d7.record(supCount > 0, fmt.Sprintf("srcHasCite=true but supParas=%d", supCount))
		}
		unsupCiteLeft := 0
		for i, el := range elems {
			if !strings.HasPrefix(el, "<w:p") {
				continue
			}
			role := roleByElem[i]
			if role != "body" && role != "body_list" {
				continue
			}
			if strings.Contains(el, "<w:fldChar") || strings.Contains(el, "<w:instrText") || strings.Contains(el, "<m:oMath") {
				continue
			}
			txt := strings.TrimSpace(auditExtractPlainText(el))
			if txt == "" || strings.HasPrefix(txt, "[") || !auditSingleRunCite.MatchString(txt) {
				continue
			}
			var prefix strings.Builder
			for _, rXML := range auditRunTagRe.FindAllString(el, -1) {
				rt := auditExtractPlainText(rXML)
				if !auditVertSupRe.MatchString(rXML) {
					for _, loc := range auditSingleRunCite.FindAllStringIndex(rt, -1) {
						before := strings.TrimSpace(prefix.String() + rt[:loc[0]])
						if !auditInlineGuardRe.MatchString(before) {
							unsupCiteLeft++
						}
					}
				}
				prefix.WriteString(rt)
			}
		}
		d7.record(unsupCiteLeft == 0, fmt.Sprintf("unsupSingleRunCite=%d", unsupCiteLeft))
	}
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") || roleByElem[i] != "references" {
			continue
		}
		txt := auditExtractPlainText(el)
		if txt == "" {
			continue
		}
		hasDirty := strings.HasPrefix(txt, "  ") || strings.HasPrefix(txt, "\u3000") ||
			strings.ContainsRune(txt, '\u200b') || strings.ContainsRune(txt, '\ufeff')
		d7.record(!hasDirty, fmt.Sprintf("ref#%d dirty=%q", i, truncateRunes(txt, 24)))
	}
	// 页眉边框线保真：检查被 sectPr 实际引用的非空页眉
	if wantHdrLine := strings.TrimSpace(profile.RulePack.HeaderLine); wantHdrLine == "double" || wantHdrLine == "single" {
		nonEmptyRefHdrs := 0
		hasMatchedBorder := false
		seenHdrParts := map[string]bool{}
		for _, sp := range sects {
			for _, m := range auditHeaderRefRe.FindAllStringSubmatch(sp, -1) {
				target := relsMap[m[1]]
				if target == "" {
					continue
				}
				part := strings.TrimPrefix(target, "/")
				if !strings.HasPrefix(part, "word/") {
					part = "word/" + part
				}
				if seenHdrParts[part] {
					continue
				}
				seenHdrParts[part] = true
				raw, ok := finalPkg.Get(part)
				if !ok || strings.TrimSpace(auditExtractPlainText(string(raw))) == "" {
					continue
				}
				nonEmptyRefHdrs++
				if strings.Contains(string(raw), `w:val="`+wantHdrLine+`"`) {
					hasMatchedBorder = true
				}
			}
		}
		if nonEmptyRefHdrs > 0 {
			d7.record(hasMatchedBorder, fmt.Sprintf("hdrLineWant=%s missing in %d referenced headers", wantHdrLine, nonEmptyRefHdrs))
		}
	}
	// 中文总页数页脚合规：正文页脚须含 PAGE + SECTIONPAGES + center
	if profile.RulePack.BodyPageWrapper == "chinese_total" && len(sects) > 0 {
		bodySect := sects[len(sects)-1]
		hasChineseTotalFooter := false
		for _, m := range auditFooterRefRe.FindAllStringSubmatch(bodySect, -1) {
			target := relsMap[m[1]]
			part := strings.TrimPrefix(target, "/")
			if !strings.HasPrefix(part, "word/") {
				part = "word/" + part
			}
			if raw, ok := finalPkg.Get(part); ok {
				s := string(raw)
				if strings.Contains(s, " PAGE ") && strings.Contains(s, " SECTIONPAGES ") && strings.Contains(s, `<w:jc w:val="center"/>`) {
					hasChineseTotalFooter = true
					break
				}
			}
		}
		d7.record(hasChineseTotalFooter, "body footer missing PAGE+SECTIONPAGES+center")
	}
	// 无竞争 w:start/w:left 缩进属性残留
	competingIndCount := 0
	for _, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		for _, ind := range auditIndTagRe.FindAllString(el, -1) {
			hasLeft := strings.Contains(ind, `w:left="`) || strings.Contains(ind, `w:leftChars="`)
			hasStart := strings.Contains(ind, `w:start="`) || strings.Contains(ind, `w:startChars="`)
			if hasLeft && hasStart {
				competingIndCount++
			}
		}
	}
	d7.record(competingIndCount == 0, fmt.Sprintf("competingLeftStartInd=%d", competingIndCount))

	t.Logf("[AUDIT][%s__%s] ContentOK=%t IdempPending=%d Circled=%d Citation=%d SupParas=%d Sects=%d | %s | %s | %s | %s | %s | %s | %s",
		pair.ThesisCode, sc.Code,
		len(contentIssues) == 0, idempotentPending, circledChanges, citationChanges, supCount, len(sects),
		d1.format(), d2.format(), d3.format(), d4.format(), d5.format(), d6.format(), d7.format(),
	)
	for _, d := range []dimSummary{d1, d2, d3, d4, d5, d6, d7} {
		if len(d.Details) > 0 {
			t.Logf("  -> %s top issues: %v", d.Name, d.Details)
		}
	}
}

func readDocXMLFromPath(t *testing.T, path string) string {
	t.Helper()
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	b, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatalf("%s missing word/document.xml", path)
	}
	return string(b)
}

func parseRelTargets(relsXML string) map[string]string {
	out := map[string]string{}
	for _, m := range auditRelTargetRe.FindAllStringSubmatch(relsXML, -1) {
		out[m[1]] = m[2]
	}
	for _, m := range auditRelTargetAltRe.FindAllStringSubmatch(relsXML, -1) {
		out[m[2]] = m[1]
	}
	return out
}

func auditExtractPlainText(paraXML string) string {
	var b strings.Builder
	for _, m := range auditTextRe.FindAllStringSubmatch(paraXML, -1) {
		b.WriteString(m[1])
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "..."
}
