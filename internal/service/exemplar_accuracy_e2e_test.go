package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

func TestExemplarPipelineAchievesOver95PercentComplianceOnCorruptedThesis(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	cqTpl := filepath.Join("..", "..", "uploads", "cq", "template.docx")
	if _, err := os.Stat(cqTpl); err != nil {
		t.Skipf("real CQ template unavailable: %v", err)
	}

	tmpDir := t.TempDir()
	studentSrc := filepath.Join(tmpDir, "student_corrupted.docx")
	outputDocx := filepath.Join(tmpDir, "student_formatted.docx")

	// 构造一篇包含真实学生全部典型错误格式的完整毕业论文：
	// - 双字标题未空两格（“摘要”、“目录”、“致谢”）
	// - 手敲全角空格伪缩进（“　　”）
	// - 手敲点线假目录（无原生 TOC 域）
	// - 章节标题写成“第一章/第二章”（模板要求“1 / 2 ”）
	// - 图表题注写成“图1-1 / 表2-1”且正文引用写“见图1-1 / 如表 2-1”（模板要求小数点分隔符）
	// - 1x1 代码框表 + 跨页多行全框线越界宽表 + 用例长文本表
	// - 错误字体（楷体/微软雅黑）与错误字号（14pt/16pt）及单倍行距
	studentBody := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="10000001"><w:r><w:t>重庆工程学院本科毕业设计（论文）</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000002"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>题目：基于微服务的教务管理系统设计与实现</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000003"><w:r><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="28"/></w:rPr><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000004"><w:r><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="28"/></w:rPr><w:t>　　针对传统单体教务系统在高并发选课场景下响应缓慢的问题，本文设计并实现了一套高可用分布式教务管理平台。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000005"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>关键词：微服务；高并发；负载均衡</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000006"><w:r><w:t>目录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000007"><w:r><w:t>第一章 绪论…………………………………………………………1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000008"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>第二章 系统详细设计………………………………………………5</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000009"><w:r><w:rPr><w:rFonts w:eastAsia="微软雅黑"/><w:sz w:val="36"/></w:rPr><w:t>第一章 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000010"><w:r><w:t>1.1 研究背景与意义</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000011"><w:r><w:rPr><w:rFonts w:eastAsia="微软雅黑"/><w:sz w:val="28"/></w:rPr><w:t>　　随着高校信息化规模持续扩大，系统总体架构如图1-1所示，核心性能对比指标如表 2-1 所列。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000012"><w:r><w:drawing><w:inline/></w:drawing></w:r></w:p>` +
		`<w:p w14:paraId="10000013"><w:r><w:t>图1-1 分布式教务平台总体架构图</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000014"><w:r><w:t>第二章 系统详细设计</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000015"><w:r><w:t>2.1 核心网关限流算法</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:left w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="8000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:shd w:fill="F5F5F5"/></w:tcPr><w:p w14:paraId="10000016"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>func AllowRequest() bool { return true }</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:p w14:paraId="10000017"><w:r><w:t>表 2-1 核心模块压力测试与功能验证表</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="13000" w:type="dxa"/><w:tblBorders><w:left w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="3000"/><w:gridCol w:w="10000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p w14:paraId="10000018"><w:r><w:rPr><w:b/></w:rPr><w:t>测试模块</w:t></w:r></w:p></w:tc><w:tc><w:p w14:paraId="10000019"><w:r><w:rPr><w:b/></w:rPr><w:t>详细验证流程与预期响应表现</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p w14:paraId="10000020"><w:r><w:t>选课中心</w:t></w:r></w:p></w:tc><w:tc><w:p w14:paraId="10000021"><w:r><w:t>模拟五千名学生同时发起抢课请求，验证消息队列削峰填谷与库存原子扣减无超卖且平均延迟低于五十毫秒。</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>` +
		`<w:p w14:paraId="10000022"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>　　实验结果表明系统各项指标均满足设计要求。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000023"><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000024"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>[1] 王珊,萨师煊.数据库系统概论[M].北京:高等教育出版社,2014.</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000025"><w:r><w:t>致谢</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000026"><w:r><w:t>　　感谢指导教师在毕业设计期间给予的悉心指导与帮助。</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/></w:sectPr>` +
		`</w:body></w:document>`

	writeWorkflowDocxPackage(t, studentSrc, map[string]string{
		"word/document.xml":            studentBody,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"></Relationships>`,
		"word/settings.xml":            `<?xml version="1.0" encoding="UTF-8"?><w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:defaultTabStop w:val="420"/></w:settings>`,
	})
	srcBytes, err := os.ReadFile(studentSrc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outputDocx, srcBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// 1. 从用户上传的真实范例 cq/template.docx 提取规则（零硬编码）
	profile, err := templateprofile.Build(ctx, cqTpl, templateprofile.Options{})
	if err != nil {
		t.Fatalf("templateprofile.Build(cq) error = %v", err)
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)

	// 2. 提取学生原稿 AST 与角色计划
	beforeAST, err := paperast.Extract(studentSrc)
	if err != nil {
		t.Fatalf("paperast.Extract(studentSrc) error = %v", err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))

	// 3. 克隆净化后的页眉页脚 + 页面设置 + 脏格式清洗 + 模板编号同步 + 角色样式 + 表格四分类跨页三线表 + 多节页码 + 原生 TOC 重建
	if err := fileprocessor.CopyTemplateHeaderFooter(cqTpl, outputDocx, map[string]string{"title": "基于微服务的教务管理系统设计与实现"}); err != nil {
		t.Fatalf("CopyTemplateHeaderFooter error = %v", err)
	}
	if _, err := templateapply.ApplyTemplateProfilePageSetup(ctx, outputDocx, profile); err != nil {
		t.Fatalf("ApplyTemplateProfilePageSetup error = %v", err)
	}
	if _, err := templateapply.CleanDirtyFormatting(ctx, outputDocx, profile, assignments); err != nil {
		t.Fatalf("CleanDirtyFormatting error = %v", err)
	}
	rewrites, err := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outputDocx, profile, assignments)
	if err != nil {
		t.Fatalf("ApplyTemplateNumberingAndCaptionAlignment error = %v", err)
	}
	var authRewrites []repaircontract.AuthorizedTextRewrite
	for _, rw := range rewrites {
		authRewrites = append(authRewrites, repaircontract.AuthorizedTextRewrite{Before: rw.Before, After: rw.After, Reason: rw.Reason})
	}
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, outputDocx, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan error = %v", err)
	}
	if pending, err := templateapply.CheckRoleFormatPlan(ctx, outputDocx, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan idempotency = (pending=%d, err=%v), want (0, nil)", pending, err)
	}
	if _, err := templateapply.ApplyTableFormatting(ctx, outputDocx, profile); err != nil {
		t.Fatalf("ApplyTableFormatting error = %v", err)
	}
	if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outputDocx, profile, assignments); err != nil {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering error = %v", err)
	}
	tocCount, updatedAssignments, err := templateapply.RebuildManualTOCToNativeField(ctx, outputDocx, profile, assignments)
	if err != nil {
		t.Fatalf("RebuildManualTOCToNativeField error = %v", err)
	}

	// 4. 逐项量化核验整篇论文格式合规率
	totalChecks := 0
	passedChecks := 0
	recordCheck := func(name string, ok bool, detail string) {
		totalChecks++
		if ok {
			passedChecks++
		} else {
			t.Logf("[FAIL CHECK] %s: %s", name, detail)
		}
	}

	// 核验 A：学术内容保全门禁（零串味、零删词）
	afterAST, err := paperast.Extract(outputDocx)
	if err != nil {
		t.Fatal(err)
	}
	contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeAST, afterAST, authRewrites)
	recordCheck("content_preservation_zero_contamination", len(contentIssues) == 0, "content issues")

	// 核验 B：逐段落角色样式计划验证（每个受控段落记 1 项核心合格点）
	roleIssues, err := templateapply.ValidateRoleFormatPlan(ctx, outputDocx, profile, updatedAssignments)
	if err != nil {
		t.Fatal(err)
	}
	issueByNode := map[string]string{}
	for _, iss := range roleIssues {
		issueByNode[strings.ToUpper(iss.NodeID)] = iss.Property + ":" + iss.Actual
	}
	planItems := templateapply.BuildRoleFormatPlan(profile, updatedAssignments)
	for _, item := range planItems {
		if !item.Apply {
			continue
		}
		detail, bad := issueByNode[strings.ToUpper(item.NodeID)]
		recordCheck("role_style_"+item.Role+"_"+item.NodeID, !bad, detail)
	}

	// 核验 C：输出 OOXML 深度专项检查（页面边距、无批注污染、段首伪空格清除、双字标题间隔、章节与图表编号及引用同步、代码框保护、三线表跨页封线、用例表左对齐、原生 TOC 域与 updateFields）
	outPkg, err := ooxmlpkg.Open(outputDocx)
	if err != nil {
		t.Fatal(err)
	}
	outDocBytes, _ := outPkg.Get("word/document.xml")
	outDoc := string(outDocBytes)
	outSettingsBytes, _ := outPkg.Get("word/settings.xml")
	outSettings := string(outSettingsBytes)

	recordCheck("page_setup_a4_margins", strings.Contains(outDoc, `w:w="11906"`) && strings.Contains(outDoc, `w:top="1418"`), "A4 & 2.5cm margins from CQ template")
	recordCheck("zero_template_callout_leak", !strings.Contains(outDoc, "中间间隔两字符") && !strings.Contains(outDoc, "农夫山泉") && !strings.Contains(outDoc, "钇铝石榴石"), "no exemplar leak")
	recordCheck("dirty_leading_spaces_cleaned", !strings.Contains(outDoc, "　　针对") && !strings.Contains(outDoc, "　　随着") && !strings.Contains(outDoc, "　　感谢"), "full-width spaces cleaned")
	recordCheck("two_char_titles_spaced", strings.Contains(outDoc, "摘  要") && strings.Contains(outDoc, "目  录") && strings.Contains(outDoc, "致  谢"), "two-char titles spaced")
	recordCheck("heading1_numbering_aligned", strings.Contains(outDoc, ">1 绪论<") && strings.Contains(outDoc, ">2 系统详细设计<"), "heading1 aligned to decimal_space")
	recordCheck("caption_separator_aligned", strings.Contains(outDoc, ">图1.1 分布式教务平台总体架构图<") && strings.Contains(outDoc, ">表2.1 核心模块压力测试与功能验证表<"), "captions aligned to dot separator")
	recordCheck("body_crossref_synced", strings.Contains(outDoc, "如图1.1所示，核心性能对比指标如表2.1所列"), "cross-references synced in body")
	recordCheck("code_box_protected", strings.Contains(outDoc, `w:fill="F5F5F5"`) && strings.Contains(outDoc, "func AllowRequest()"), "1x1 code box shading & borders preserved")
	recordCheck("three_line_table_crosspage_safe", !strings.Contains(outDoc, `<w:bottom w:val="nil"/>`) && strings.Contains(outDoc, `<w:tblHeader/>`) && strings.Contains(outDoc, `<w:tblW w:w="9070"`), "cross-page safe three-line borders & fitted width")
	recordCheck("use_case_long_text_left_aligned", strings.Contains(outDoc, `<w:jc w:val="left"/>`), "long-text cell left alignment preserved")
	recordCheck("caption_and_figure_keep_next", strings.Count(outDoc, `<w:keepNext/>`) >= 2, "keepNext on table caption and figure")

	tocTargets, tocInspErr := templateapply.InspectTOCPageCaches(outDoc)
	allTOCValid := tocInspErr == nil && tocCount >= 5 && len(tocTargets) == tocCount
	for _, tgt := range tocTargets {
		if tgt.ReviewReason != "" {
			allTOCValid = false
		}
	}
	recordCheck("native_toc_field_and_bookmarks_valid", allTOCValid, "native TOC field & PAGEREF bookmarks valid")
	recordCheck("settings_update_fields_fallback", strings.Contains(outSettings, `<w:updateFields`), "w:updateFields enabled")

	complianceRate := float64(passedChecks) * 100.0 / float64(totalChecks)
	t.Logf("Exemplar closed-loop compliance score: %d/%d (%.2f%%)", passedChecks, totalChecks, complianceRate)
	if complianceRate < 95.0 {
		t.Fatalf("compliance rate = %.2f%% (%d/%d), want >= 95.0%%", complianceRate, passedChecks, totalChecks)
	}
}

func TestMultiSchoolExemplarDynamicExtractionZeroHardcoding(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	samples := []struct {
		name string
		rel  string
	}{
		{"CQ_Official_GuideAndDualExemplar", filepath.Join("..", "..", "uploads", "cq", "template.docx")},
		{"CQ_Lu_PureStudentExemplar", filepath.Join("..", "..", "uploads", "cq", "19软工9半卢堰鑫.docx")},
		{"HEBTU_Template", filepath.Join("..", "..", "uploads", "local_e2e_hebtu_20261030", "hebtu-template.docx")},
		{"USTC_Template", filepath.Join("..", "..", "uploads", "local_e2e_ustc_20261030", "ustc-template.docx")},
		{"CQRWST_Placeholder_Template", filepath.Join("..", "..", "uploads", "template.docx")},
	}

	available := 0
	for _, tc := range samples {
		if _, err := os.Stat(tc.rel); err != nil {
			continue
		}
		available++
		t.Run(tc.name, func(t *testing.T) {
			prof, err := templateprofile.Build(context.Background(), tc.rel, templateprofile.Options{})
			if err != nil {
				t.Fatalf("Build(%s) error = %v", tc.rel, err)
			}
			if prof.PageSetup.PageWidthTwips == "" || prof.PageSetup.MarginLeftTwips == "" {
				t.Errorf("%s missing dynamic page setup: %+v", tc.name, prof.PageSetup)
			}
			if body, ok := prof.Styles["body"]; !ok || body.FontSizeHalfPt == "" {
				t.Errorf("%s missing dynamic body FontSizeHalfPt: %+v", tc.name, body)
			}
		})
	}
	if available == 0 {
		t.Skip("no real templates available in workspace")
	}
}

func TestRealStudentThesisWithCQExemplarAchievesOver95Percent(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	cqTpl := filepath.Join("..", "..", "uploads", "cq", "template.docx")
	luSrc := filepath.Join("..", "..", "uploads", "cq", "19软工9半卢堰鑫.docx")
	if _, err := os.Stat(cqTpl); err != nil {
		t.Skipf("real CQ template unavailable: %v", err)
	}
	if _, err := os.Stat(luSrc); err != nil {
		t.Skipf("real student thesis unavailable: %v", err)
	}

	outDocx := filepath.Join(t.TempDir(), "lu_formatted.docx")
	srcBytes, err := os.ReadFile(luSrc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outDocx, srcBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	profile, err := templateprofile.Build(ctx, cqTpl, templateprofile.Options{})
	if err != nil {
		t.Fatalf("Build(cq) error = %v", err)
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)

	beforeAST, err := paperast.Extract(luSrc)
	if err != nil {
		t.Fatalf("Extract(luSrc) error = %v", err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))

	if err := fileprocessor.CopyTemplateHeaderFooter(cqTpl, outDocx, nil); err != nil {
		t.Fatalf("CopyTemplateHeaderFooter(qin) error = %v", err)
	}
	if _, err := templateapply.ApplyTemplateProfilePageSetup(ctx, outDocx, profile); err != nil {
		t.Fatalf("ApplyTemplateProfilePageSetup(qin) error = %v", err)
	}
	if _, err := templateapply.CleanDirtyFormatting(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("CleanDirtyFormatting(qin) error = %v", err)
	}
	rewrites, err := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("ApplyTemplateNumberingAndCaptionAlignment(qin) error = %v", err)
	}
	assignments, _, err = repairWorkflowNumberedMath(ctx, outDocx, assignments)
	if err != nil {
		t.Fatalf("repairWorkflowNumberedMath(qin) error = %v", err)
	}
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan(qin) error = %v", err)
	}
	if _, err := templateapply.ApplyTableFormatting(ctx, outDocx, profile); err != nil {
		t.Fatalf("ApplyTableFormatting(qin) error = %v", err)
	}
	if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outDocx, profile, assignments); err != nil {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering(qin) error = %v", err)
	}
	_, assignments, err = templateapply.RebuildManualTOCToNativeField(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("RebuildManualTOCToNativeField(qin) error = %v", err)
	}

	var authRewrites []repaircontract.AuthorizedTextRewrite
	for _, rw := range rewrites {
		authRewrites = append(authRewrites, repaircontract.AuthorizedTextRewrite{Before: rw.Before, After: rw.After, Reason: rw.Reason})
	}
	afterAST, err := paperast.Extract(outDocx)
	if err != nil {
		t.Fatalf("Extract(outDocx) error = %v", err)
	}
	if contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeAST, afterAST, authRewrites); len(contentIssues) != 0 {
		t.Fatalf("Qin visible content preservation failed: %+v", contentIssues[0])
	}

	roleIssues, err := templateapply.ValidateRoleFormatPlan(ctx, outDocx, profile, assignments)
	if err != nil {
		t.Fatalf("ValidateRoleFormatPlan(qin) error = %v", err)
	}
	failedNodes := map[string]bool{}
	for _, iss := range roleIssues {
		failedNodes[strings.ToUpper(iss.NodeID)] = true
	}

	totalRoleNodes := 0
	passedRoleNodes := 0
	for _, a := range assignments {
		if a.Role == "" || a.Role == "unknown" || a.Role == "cover" || strings.Contains(a.Role, "declaration") {
			continue
		}
		totalRoleNodes++
		if !failedNodes[strings.ToUpper(a.NodeID)] {
			passedRoleNodes++
		}
	}
	rate := float64(passedRoleNodes) * 100.0 / float64(totalRoleNodes)
	t.Logf("Real Lu thesis compliance across classified academic nodes: %d/%d (%.2f%%), rewrites=%d", passedRoleNodes, totalRoleNodes, rate, len(rewrites))
	if rate < 95.0 {
		t.Fatalf("Real Lu thesis compliance rate = %.2f%% (%d/%d), want >= 95.0%%", rate, passedRoleNodes, totalRoleNodes)
	}
}
