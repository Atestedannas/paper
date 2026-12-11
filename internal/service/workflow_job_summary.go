package service

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/templateskeleton"
	"github.com/paper-format-checker/backend/internal/core/verify"
)

// 统计口径（前端「修正概览」直接展示这些数字，不在浏览器里重算）：
//
//	TotalChanges  「23 处修改」——execution == writer_observed 且 before != written
//	              只数真正被写入器改掉的值；未命中/跳过/未观测都不算。
//	RulesChecked  「47 项规则」——参与审计的条目总数（规则 × 节点）。
//	RulesPassed   verification == pass
//	RulesReview   verification == review（需人工确认）
//	RulesFailed   verification == fail（写入后被后续阶段覆盖等）
//
// 分类按 rule_id 前缀判定，无法归类的一律进 "other"，绝不丢条目。

// 分类键，与前端图例一一对应。
const (
	summaryCategoryFont        = "font"          // 字体、字号、加粗、斜体
	summaryCategoryParagraph   = "paragraph"     // 对齐、行距、段前段后、缩进
	summaryCategoryHeaderFoot  = "header_footer" // 页眉页脚
	summaryCategoryFlow        = "flow"          // 分页、分节、空行
	summaryCategoryStyle       = "style"         // 无法细分到具体属性的样式项
	summaryCategorySection     = "section"
	summaryCategoryOther       = "other"
)

// buildWorkflowJobSummary 把规则审计聚合成一份可直接展示的统计。
func buildWorkflowJobSummary(audit workflowRuleAudit, result verify.Result) WorkflowJobSummary {
	summary := WorkflowJobSummary{
		ByCategory:       map[string]int{},
		ComplianceStatus: result.ComplianceStatus,
		Passed:           result.Passed,
	}
	if result.RenderResult != nil {
		summary.PageCount = result.RenderResult.PageCount
	}

	for _, entry := range audit.Entries {
		summary.RulesChecked++
		switch entry.Verification {
		case "pass":
			summary.RulesPassed++
		case "review":
			summary.RulesReview++
		case "fail":
			summary.RulesFailed++
		}
		if !workflowTraceChanged(entry) {
			continue
		}
		summary.TotalChanges++
		summary.ByCategory[workflowTraceCategory(entry.RuleID)]++
	}

	// 结论以下游 verify.Result 为准：它已经合并了合规判定与视觉复核。
	if result.Passed && summary.RulesFailed == 0 {
		summary.Passed = true
	} else {
		summary.Passed = false
	}
	if summary.ComplianceStatus == "" {
		summary.ComplianceStatus = "review_required"
	}
	return summary
}

// workflowTraceChanged 判断这条审计是否代表一次真实修改。
// 三态语义：before=改动前、written=写入器实际写下的、actual=最终文件里的。
func workflowTraceChanged(entry workflowRuleTrace) bool {
	if entry.Execution != "writer_observed" {
		return false
	}
	if entry.Written == nil {
		return false
	}
	// before 为 nil 表示原本没有该属性，写入即算一次新增。
	if entry.Before == nil {
		return true
	}
	return !reflect.DeepEqual(entry.Before, entry.Written)
}

// workflowTraceCategory 把 rule_id 映射到前端图例分类。
func workflowTraceCategory(ruleID string) string {
	switch {
	case strings.HasPrefix(ruleID, "style."):
		// style.<role>.<property> 或 style.<ruleKey>.<property>
		property := ruleID[strings.LastIndex(ruleID, ".")+1:]
		switch property {
		case "font_east_asia", "font_ascii", "font_hansi", "font_cs",
			"font_east_asia_theme", "font_ascii_theme", "font_hansi_theme", "font_cs_theme",
			"font_size_half_pt", "complex_size_half_pt", "bold", "italic", "font_hint":
			return summaryCategoryFont
		case "alignment", "line", "line_rule", "before_twips", "after_twips",
			"before_lines", "after_lines", "first_line_chars", "first_line_twips",
			"left_twips", "right_twips", "left_chars", "right_chars",
			"hanging_twips", "hanging_chars":
			return summaryCategoryParagraph
		case "keep_next", "keep_lines", "widow_control", "outline_level":
			return summaryCategoryParagraph
		default:
			return summaryCategoryStyle
		}
	case strings.HasPrefix(ruleID, "header."), strings.HasPrefix(ruleID, "footer."),
		strings.HasPrefix(ruleID, "header_first."), strings.HasPrefix(ruleID, "header_even."),
		strings.HasPrefix(ruleID, "footer_first."), strings.HasPrefix(ruleID, "footer_even."):
		return summaryCategoryHeaderFoot
	case strings.HasPrefix(ruleID, "flow."):
		return summaryCategoryFlow
	case strings.HasPrefix(ruleID, "section."):
		return summaryCategorySection
	default:
		return summaryCategoryOther
	}
}

// buildWorkflowJobSummaryWithSkeleton 在统计基础上附加模板前置骨架补齐动作与缺失封面字段提示。
func buildWorkflowJobSummaryWithSkeleton(audit workflowRuleAudit, result verify.Result, graftReport *templateskeleton.GraftReport) WorkflowJobSummary {
	summary := buildWorkflowJobSummary(audit, result)
	if graftReport != nil {
		if len(graftReport.AppliedActions) > 0 {
			summary.SkeletonActions = append([]string(nil), graftReport.AppliedActions...)
		}
		if len(graftReport.MissingCoverFields) > 0 {
			summary.MissingCoverFields = append([]string(nil), graftReport.MissingCoverFields...)
		}
	}
	return summary
}

// mustWorkflowJSON 序列化聚合统计。失败时返回 "{}" 而不是 panic：
// 统计是展示用数据，不能因为它把已经成功的修正稿卡掉。
func mustWorkflowJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
