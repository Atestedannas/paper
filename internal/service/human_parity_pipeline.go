package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/transplant"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

// HumanParityOptions 控制人工级确定性排版流水线的分科偏好与本地真实渲染分页开关。
type HumanParityOptions struct {
	PreferredSample       string
	EnableLocalPagination bool
}

// HumanParityResult 汇总全流水线输出，供上层业务与双层验收核验使用。
type HumanParityResult struct {
	OutputPath    string
	Profile       *templateprofile.Profile
	Skeleton      *roleclassify.DocumentSkeleton
	NormReport    *templateapply.StructuralNormReport
	TOCEntries    int
	TOCVerified   int
	TOCReason     string
	RenderedPages int
	RoleIssues    []templateapply.RolePlanValidationIssue
}

// ExecuteHumanParityFormatPipeline 统一收敛单条 100% 纯确定性人工级排版核心流水线：
// 1. 预扫学生原稿结构骨架，自动结合专业名与序号特征匹配范本分科；
// 2. 构建并编译模板说明书（templateprofile + templatecontract）；
// 3. 分区双策略结构整形（模板封面+声明骨架克隆填槽；摘要拆分/关键词双样式/野生空行清理/手工续表原生合并/标题题注字符微调/组合图画布保护）；
// 4. 页面设置与污点空格清洗、编号与正文交叉引用对齐、OOXML 结构体原位角色格式化、三线表重构；
// 5. 生成原生自动 Word TOC 目录域、章前章后标准“空一行”与按章分节、注入干净 Word 样式集、生成每章动态右制表位页眉；
// 6. 可选调用本地 LibreOffice 只读渲染实测真实页码（更新目录 PAGEREF 缓存 + 依据 50 页等阈值自动切换单/双面页眉）。
func ExecuteHumanParityFormatPipeline(
	ctx context.Context,
	studentPath string,
	templatePath string,
	outputPath string,
	opts HumanParityOptions,
) (*HumanParityResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(studentPath) == "" || strings.TrimSpace(templatePath) == "" || strings.TrimSpace(outputPath) == "" {
		return nil, fmt.Errorf("studentPath, templatePath and outputPath are required")
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}

	// 1. 预扫学生结构，结合专业与标题序号自动选定范本分科（如理工 1/1.1 vs 文科 一/（一））
	preSkel, err := roleclassify.AnalyzeDocumentSkeleton(studentPath, nil)
	if err != nil {
		return nil, fmt.Errorf("analyze source skeleton: %w", err)
	}
	preferredSample := strings.TrimSpace(opts.PreferredSample)
	if preferredSample == "" {
		var headingSamples []string
		for _, n := range preSkel.Nodes {
			if n.Role == "heading_1" || n.Role == "heading_2" {
				headingSamples = append(headingSamples, n.Text)
			}
		}
		preferredSample = templateprofile.DetectStudentPreferredSampleWithMajor(preSkel.Cover.Major, headingSamples)
	}

	// 2. 提取并编译目标学校模板说明书（绝不调用外部 LLM）
	profile, err := templateprofile.Build(ctx, templatePath, templateprofile.Options{
		PreferredSample: preferredSample,
	})
	if err != nil {
		return nil, fmt.Errorf("build template profile: %w", err)
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)

	// 3. 带着模板所需封面字段复核全篇结构索引与只告警清单
	skeleton, err := roleclassify.AnalyzeDocumentSkeleton(studentPath, profile)
	if err != nil {
		return nil, fmt.Errorf("analyze template-aware skeleton: %w", err)
	}

	// 4. 分区双策略结构归一化（生成输出文件底座）
	normReport, err := templateapply.NormalizeDocumentStructureToTemplate(ctx, studentPath, templatePath, outputPath, profile, preferredSample)
	if err != nil {
		return nil, fmt.Errorf("normalize document structure: %w", err)
	}

	// 5. 页面几何、污点伪缩进清洗与标题/题注编号对齐
	if _, err := templateapply.ApplyTemplateProfilePageSetup(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("apply page setup: %w", err)
	}
	ast, err := paperast.Extract(outputPath)
	if err != nil {
		return nil, fmt.Errorf("extract post-norm AST: %w", err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
	if _, err := templateapply.CleanDirtyFormatting(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("clean dirty formatting: %w", err)
	}
	if _, err := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("align numbering and captions: %w", err)
	}
	if _, err := templateapply.ApplyAcademicTextMicroNormalization(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("apply academic text micro normalization: %w", err)
	}

	// 6. Run 级原位角色样式规划应用与三线表格式化
	ast, err = paperast.Extract(outputPath)
	if err != nil {
		return nil, fmt.Errorf("re-extract AST for role plan: %w", err)
	}
	assignments = roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("apply role format plan: %w", err)
	}
	if _, err := templateapply.ApplyInlineCircledNoteSuperscripts(ctx, outputPath, assignments); err != nil {
		return nil, fmt.Errorf("apply circled note superscripts: %w", err)
	}
	if _, err := templateapply.ApplyInlineBracketCitationSuperscripts(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("apply bracket citation superscripts: %w", err)
	}
	if _, err := templateapply.ApplyTableFormatting(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("apply table formatting: %w", err)
	}
	if _, err := templateapply.NormalizeStandaloneFigureParagraphs(ctx, outputPath, assignments, profile); err != nil {
		return nil, fmt.Errorf("normalize standalone figure paragraphs: %w", err)
	}

	// 7. 生成原生 Word TOC 自动目录域（含参考文献/致谢）
	tocEntries, assignments, err := templateapply.RebuildManualTOCToNativeField(ctx, outputPath, profile, assignments)
	if err != nil {
		return nil, fmt.Errorf("rebuild native TOC: %w", err)
	}

	// 8. 章前章后标准“空一行”与按章独立分节
	if _, err := templateapply.ApplyChapterSectionBreaksAndBlankLines(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("apply chapter section breaks and blank lines: %w", err)
	}

	// 9. 注入干净 Word 角色命名样式集（0zw/0bt1..3/0tbw/TOC1..3）
	if _, err := templateapply.InjectCleanRoleStyles(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("inject clean role styles: %w", err)
	}

	// 10. 应用动态每章右制表位页眉与前置罗马/正文阿拉伯页码（非动态页眉模板回退既有复制+分节映射）
	if profile.RulePack.DynamicChapterHeader {
		if _, err := templateapply.ApplyDynamicPerChapterHeadersAndFooters(ctx, outputPath, profile, 0); err != nil {
			return nil, fmt.Errorf("apply dynamic per-chapter headers: %w", err)
		}
	} else {
		if err := fileprocessor.CopyTemplateHeaderFooter(templatePath, outputPath, nil); err != nil {
			return nil, fmt.Errorf("copy template header/footer: %w", err)
		}
		if _, err := templateapply.ApplyTemplateProfileRunningFormatting(ctx, outputPath, profile); err != nil {
			return nil, fmt.Errorf("apply running formatting: %w", err)
		}
		if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outputPath, profile, assignments); err != nil {
			return nil, fmt.Errorf("apply multi-section header/footer: %w", err)
		}
	}

	if _, err := templateapply.NormalizeDisplayFormulaTabStops(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("normalize display formula tab stops: %w", err)
	}
	if _, err := templateapply.NormalizeDocumentPhysicalLayer(ctx, outputPath, profile, assignments); err != nil {
		return nil, fmt.Errorf("normalize document physical layer: %w", err)
	}
	if _, err := templateapply.FormatFootnotesInDOCX(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("format footnotes: %w", err)
	}

	if _, err := transplant.NormalizeFinalDOCX(outputPath); err != nil {
		return nil, fmt.Errorf("normalize final DOCX: %w", err)
	}
	// NormalizeFinalDOCX 会清洗部分表格标记，重刷一次表格规则以保留 <w:tblHeader/>、<w:cantSplit/> 与准确三线表线宽
	if _, err := templateapply.ApplyTableFormatting(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("re-apply table formatting: %w", err)
	}
	if _, err := templateapply.NormalizeCoverTitleFormat(ctx, outputPath); err != nil {
		return nil, fmt.Errorf("normalize cover title format: %w", err)
	}
	if _, err := templateapply.NormalizeCoverInfoTableAndDateFormat(ctx, outputPath, profile); err != nil {
		return nil, fmt.Errorf("normalize cover info table and date format: %w", err)
	}
	if _, err := ooxmlpkg.RepairPropertyOrder(outputPath); err != nil {
		return nil, fmt.Errorf("repair property order: %w", err)
	}

	res := &HumanParityResult{
		OutputPath: outputPath,
		Profile:    profile,
		Skeleton:   skeleton,
		NormReport: normReport,
		TOCEntries: tocEntries,
	}

	// 11. 可选本地 LibreOffice 真实分页：更新目录真实页码并按总页数与 50 页阈值校验单/双面页眉
	if opts.EnableLocalPagination {
		tocReport, pagErr := refreshHumanParityTOCAndPageCount(ctx, outputPath)
		if pagErr != nil {
			res.TOCReason = pagErr.Error()
		} else {
			res.TOCVerified = tocReport.Verified
			res.RenderedPages = tocReport.PageCount
			res.TOCReason = tocReport.Reason
			if tocReport.Reason == "" && len(tocReport.Unverified) > 0 {
				res.TOCReason = strings.Join(tocReport.Unverified, "; ")
			}
			if profile.RulePack.DynamicChapterHeader && profile.RulePack.DuplexPageThreshold > 0 && tocReport.PageCount >= profile.RulePack.DuplexPageThreshold {
				if _, err := templateapply.ApplyDynamicPerChapterHeadersAndFooters(ctx, outputPath, profile, tocReport.PageCount); err != nil {
					return nil, fmt.Errorf("switch duplex headers for >=%d pages: %w", profile.RulePack.DuplexPageThreshold, err)
				}
				_, _ = ooxmlpkg.RepairPropertyOrder(outputPath)
			}
		}
	}

	// 12. 最终角色计划核验快照
	finalAST, err := paperast.Extract(outputPath)
	if err == nil {
		finalAssigns := roleclassify.Freeze(roleclassify.EnforceDocumentTree(finalAST.Nodes))
		if issues, valErr := templateapply.ValidateRoleFormatPlan(ctx, outputPath, profile, finalAssigns); valErr == nil {
			res.RoleIssues = issues
		}
	}
	return res, nil
}
