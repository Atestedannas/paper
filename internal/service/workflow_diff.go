package service

import (
	"encoding/json"
	"strings"
)

// 差异明细视图。数据源是 job 的 rule_audit.entries + verify_result 的问题列表，
// 不碰 check_results（那是 v1 引擎的表，v2 闭环从不写它）。
//
// 为什么不复用 v1 的 diff_report：v1 只记录「旧值 → 新值」两态，
// v2 的 before/written/actual 三态能区分「写进去了但被后续阶段覆盖」，
// 这是 v1 报告根本发现不了的一类问题。

const (
	// DiffSeverityError 最终值不满足模板要求
	DiffSeverityError = "error"
	// DiffSeverityWarning 需人工确认
	DiffSeverityWarning = "warning"
	// DiffSeverityInfo 已正确修改
	DiffSeverityInfo = "info"
)

// WorkflowDiffEntry 是前端可定位、可展示的单条差异。
type WorkflowDiffEntry struct {
	RuleID     string `json:"rule_id"`
	Category   string `json:"category"`
	Severity   string `json:"severity"`
	Execution  string `json:"execution"`
	Verified   string `json:"verification"`
	Reason     string `json:"reason,omitempty"`
	NodeID     string `json:"node_id,omitempty"`
	OfficePath string `json:"office_path,omitempty"`
	ParaID     string `json:"para_id,omitempty"`
	ParaIndex  int    `json:"para_index,omitempty"`
	Section    string `json:"section,omitempty"`
	TextPreview string `json:"text_preview,omitempty"`
	Expected   any    `json:"expected,omitempty"`
	Before     any    `json:"before,omitempty"`
	Written    any    `json:"written,omitempty"`
	Actual     any    `json:"actual,omitempty"`
	// Changed 标记这次是否真的改了值，前端据此决定要不要高亮。
	Changed bool `json:"changed"`
	// Overwritten 表示写入器写对了、但最终文件里被后续阶段改掉——
	// 这是 v2 相对 v1 的独有能力，前端应单独标红提示。
	Overwritten bool `json:"overwritten"`
}

// WorkflowDiffPage 分页结果。明细可能上千条，必须分页，
// 否则一次响应几百 KB 会把轮询接口拖垮。
type WorkflowDiffPage struct {
	JobID      string              `json:"job_id"`
	Total      int                 `json:"total"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"page_size"`
	TotalPages int                 `json:"total_pages"`
	Categories map[string]int      `json:"categories"`
	Severities map[string]int      `json:"severities"`
	Entries    []WorkflowDiffEntry `json:"entries"`
	Summary    *WorkflowJobSummary `json:"summary,omitempty"`
}

// 分页边界：页大小上限 200，避免被当成导出接口用。
const (
	workflowDiffDefaultPageSize = 20
	workflowDiffMaxPageSize     = 200
)

// BuildWorkflowDiffPage 从已持久化的 rule_audit 构建分页差异。
//
// category / severity 为空表示不过滤。分页在过滤之后进行，
// 保证 total 与前端看到的条目数一致。
func BuildWorkflowDiffPage(jobID string, ruleAuditJSON string, summary *WorkflowJobSummary, category, severity string, page, pageSize int) WorkflowDiffPage {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = workflowDiffDefaultPageSize
	}
	if pageSize > workflowDiffMaxPageSize {
		pageSize = workflowDiffMaxPageSize
	}

	result := WorkflowDiffPage{
		JobID:      jobID,
		Page:       page,
		PageSize:   pageSize,
		Categories: map[string]int{},
		Severities: map[string]int{},
		Entries:    []WorkflowDiffEntry{},
		Summary:    summary,
	}

	var audit workflowRuleAudit
	if raw := strings.TrimSpace(ruleAuditJSON); raw != "" && raw != "{}" {
		if err := json.Unmarshal([]byte(raw), &audit); err != nil {
			// 审计数据损坏时不返回 500：前端应看到「无差异数据」而不是整页崩掉。
			return result
		}
	}

	filtered := make([]WorkflowDiffEntry, 0, len(audit.Entries))
	for _, trace := range audit.Entries {
		entry := workflowDiffFromTrace(trace)
		// 只返回「改过的」或「需要人看的」，把纯 not_assessed 噪音滤掉。
		if !entry.Changed && entry.Severity == DiffSeverityInfo {
			continue
		}
		result.Categories[entry.Category]++
		result.Severities[entry.Severity]++
		filtered = append(filtered, entry)
	}

	if category = strings.TrimSpace(category); category != "" {
		filtered = filterDiffEntries(filtered, func(e WorkflowDiffEntry) bool { return e.Category == category })
	}
	if severity = strings.TrimSpace(severity); severity != "" {
		filtered = filterDiffEntries(filtered, func(e WorkflowDiffEntry) bool { return e.Severity == severity })
	}

	result.Total = len(filtered)
	result.TotalPages = (result.Total + pageSize - 1) / pageSize
	if result.TotalPages == 0 {
		result.TotalPages = 0
	}

	start := (page - 1) * pageSize
	if start < result.Total && start >= 0 {
		end := start + pageSize
		if end > result.Total {
			end = result.Total
		}
		result.Entries = filtered[start:end]
	}
	return result
}

// workflowDiffFromTrace 把一条审计记录转成前端可用的差异条目。
func workflowDiffFromTrace(trace workflowRuleTrace) WorkflowDiffEntry {
	entry := WorkflowDiffEntry{
		RuleID:      trace.RuleID,
		Category:    workflowTraceCategory(trace.RuleID),
		Execution:   trace.Execution,
		Verified:    trace.Verification,
		Reason:      trace.Reason,
		NodeID:      trace.NodeID,
		OfficePath:  trace.OfficePath,
		ParaID:      trace.ParaID,
		ParaIndex:   trace.ParaIndex,
		Section:     trace.Section,
		TextPreview: trace.TextPreview,
		Expected:    trace.Expected,
		Before:      trace.Before,
		Written:     trace.Written,
		Actual:      trace.Actual,
		Changed:     workflowTraceChanged(trace),
	}
	entry.Severity = workflowDiffSeverity(trace)
	entry.Overwritten = workflowTraceOverwritten(trace)
	return entry
}

// workflowDiffSeverity 决定这条差异在页面上的严重级别。
func workflowDiffSeverity(trace workflowRuleTrace) string {
	switch trace.Verification {
	case "fail":
		return DiffSeverityError
	case "review":
		return DiffSeverityWarning
	case "pass":
		if workflowTraceOverwritten(trace) {
			// 写入对了但被覆盖：最终文件不达标，按错误处理。
			return DiffSeverityError
		}
		return DiffSeverityInfo
	default:
		// not_assessed 等：不谎报为通过，也不吓用户，按提示处理。
		return DiffSeverityInfo
	}
}

// workflowTraceOverwritten 判定「写入器写对了，但最终文件被后续阶段改掉」。
// 这是 v2 三态审计独有的价值点。
func workflowTraceOverwritten(trace workflowRuleTrace) bool {
	if trace.Expected == nil || trace.Written == nil || trace.Actual == nil {
		return false
	}
	return workflowValuesEqual(trace.Expected, trace.Written) && !workflowValuesEqual(trace.Expected, trace.Actual)
}

// workflowValuesEqual 比较两个 JSON 反序列化后的值。
// 数字统一按 float64 比较，避免 int/float 类型差异造成误判。
func workflowValuesEqual(left, right any) bool {
	leftNum, leftIsNum := workflowToFloat(left)
	rightNum, rightIsNum := workflowToFloat(right)
	if leftIsNum && rightIsNum {
		return leftNum == rightNum
	}
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	if leftErr != nil || rightErr != nil {
		return false
	}
	return string(leftJSON) == string(rightJSON)
}

func workflowToFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func filterDiffEntries(entries []WorkflowDiffEntry, keep func(WorkflowDiffEntry) bool) []WorkflowDiffEntry {
	out := make([]WorkflowDiffEntry, 0, len(entries))
	for _, entry := range entries {
		if keep(entry) {
			out = append(out, entry)
		}
	}
	return out
}
