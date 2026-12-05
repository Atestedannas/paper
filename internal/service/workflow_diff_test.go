package service

import (
	"encoding/json"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/verify"
)

func trace(ruleID, execution, verification string, before, written, actual any) workflowRuleTrace {
	return workflowRuleTrace{
		RuleID: ruleID, Execution: execution, Verification: verification,
		Before: before, Written: written, Actual: actual,
	}
}

// 「23 处修改」必须只数真正被写入器改掉的值。
func TestBuildWorkflowJobSummaryCountsOnlyRealChanges(t *testing.T) {
	audit := workflowRuleAudit{Entries: []workflowRuleTrace{
		// 真的改了：24 → 21
		trace("style.header.font_size_half_pt", "writer_observed", "pass", "24", "21", "21"),
		// 本来就对，没改
		trace("style.body.font_size_half_pt", "writer_observed", "pass", "21", "21", "21"),
		// 写入器没动（unchanged）
		trace("style.body.bold", "unchanged", "pass", "true", "true", "true"),
		// 被跳过
		trace("style.body.italic", "skipped", "review", nil, nil, nil),
		// 写入未观测
		trace("style.body.alignment", "write_unobserved", "review", "left", nil, nil),
		// 原本没有该属性，写入即算一次新增
		trace("style.heading_1.bold", "writer_observed", "pass", nil, "true", "true"),
	}}
	summary := buildWorkflowJobSummary(audit, verify.Result{Passed: true, ComplianceStatus: "pass"})

	if summary.TotalChanges != 2 {
		t.Fatalf("TotalChanges = %d, want 2 (only real writes)", summary.TotalChanges)
	}
	if summary.RulesChecked != 6 {
		t.Fatalf("RulesChecked = %d, want 6", summary.RulesChecked)
	}
	if summary.RulesPassed != 4 {
		t.Fatalf("RulesPassed = %d, want 4", summary.RulesPassed)
	}
	if summary.RulesReview != 2 {
		t.Fatalf("RulesReview = %d, want 2", summary.RulesReview)
	}
	if !summary.Passed {
		t.Fatal("Passed = false, want true")
	}
}

func TestBuildWorkflowJobSummaryNotPassedWhenAnyRuleFails(t *testing.T) {
	audit := workflowRuleAudit{Entries: []workflowRuleTrace{
		trace("style.body.font_size_half_pt", "writer_observed", "fail", "24", "21", "24"),
	}}
	summary := buildWorkflowJobSummary(audit, verify.Result{Passed: true, ComplianceStatus: "pass"})

	if summary.Passed {
		t.Fatal("Passed = true, but one rule failed; must not claim compliance")
	}
	if summary.RulesFailed != 1 {
		t.Fatalf("RulesFailed = %d, want 1", summary.RulesFailed)
	}
}

func TestWorkflowTraceCategoryMapping(t *testing.T) {
	cases := map[string]string{
		"style.header.font_size_half_pt":  summaryCategoryFont,
		"style.body.font_east_asia":       summaryCategoryFont,
		"style.body.alignment":            summaryCategoryParagraph,
		"style.body.line":                 summaryCategoryParagraph,
		"style.body.first_line_chars":     summaryCategoryParagraph,
		"style.body.some_unknown_thing":   summaryCategoryStyle,
		"header.text":                     summaryCategoryHeaderFoot,
		"footer.page_number_format":       summaryCategoryHeaderFoot,
		"header_even.text":                summaryCategoryHeaderFoot,
		"flow.page_break_before":          summaryCategoryFlow,
		"flow.section_break":              summaryCategoryFlow,
		"section.body":                    summaryCategorySection,
		"role.heading_1":                  summaryCategoryOther,
	}
	for ruleID, want := range cases {
		if got := workflowTraceCategory(ruleID); got != want {
			t.Errorf("workflowTraceCategory(%q) = %q, want %q", ruleID, got, want)
		}
	}
}

// 三态审计的核心价值：写入器写对了，但最终文件被后续阶段覆盖。
func TestBuildWorkflowDiffPageDetectsOverwrittenValues(t *testing.T) {
	audit := workflowRuleAudit{Entries: []workflowRuleTrace{
		// 期望 21、写入器写了 21、但最终文件仍是 24 → 被后续阶段覆盖
		{RuleID: "style.body.font_size_half_pt", Execution: "writer_observed", Verification: "pass",
			Expected: "21", Before: "24", Written: "21", Actual: "24"},
		// 期望 center、写入 center、最终也是 center → 正常
		{RuleID: "style.body.alignment", Execution: "writer_observed", Verification: "pass",
			Expected: "center", Before: "left", Written: "center", Actual: "center"},
	}}
	raw, err := json.Marshal(audit)
	if err != nil {
		t.Fatalf("marshal audit: %v", err)
	}

	page := BuildWorkflowDiffPage("job-1", string(raw), nil, "", "", 1, 20)
	if page.Total != 2 {
		t.Fatalf("Total = %d, want 2", page.Total)
	}

	var overwritten *WorkflowDiffEntry
	for i := range page.Entries {
		if page.Entries[i].RuleID == "style.body.font_size_half_pt" {
			overwritten = &page.Entries[i]
		}
	}
	if overwritten == nil {
		t.Fatal("expected entry for style.body.font_size_half_pt")
	}
	if !overwritten.Overwritten {
		t.Fatal("Overwritten = false; expected true (written=21 but actual=24)")
	}
	if overwritten.Severity != DiffSeverityError {
		t.Fatalf("Severity = %q, want %q", overwritten.Severity, DiffSeverityError)
	}
}

func TestBuildWorkflowDiffPagePaginates(t *testing.T) {
	entries := make([]workflowRuleTrace, 0, 25)
	for i := 0; i < 25; i++ {
		entries = append(entries, trace("style.body.font_size_half_pt", "writer_observed", "pass", "24", "21", "21"))
	}
	raw, _ := json.Marshal(workflowRuleAudit{Entries: entries})

	first := BuildWorkflowDiffPage("job-1", string(raw), nil, "", "", 1, 10)
	if first.Total != 25 || first.TotalPages != 3 {
		t.Fatalf("Total=%d TotalPages=%d, want 25/3", first.Total, first.TotalPages)
	}
	if len(first.Entries) != 10 {
		t.Fatalf("page 1 len = %d, want 10", len(first.Entries))
	}

	last := BuildWorkflowDiffPage("job-1", string(raw), nil, "", "", 3, 10)
	if len(last.Entries) != 5 {
		t.Fatalf("page 3 len = %d, want 5", len(last.Entries))
	}

	// 越界页返回空列表而不是 panic
	beyond := BuildWorkflowDiffPage("job-1", string(raw), nil, "", "", 99, 10)
	if len(beyond.Entries) != 0 {
		t.Fatalf("beyond page len = %d, want 0", len(beyond.Entries))
	}
}

func TestBuildWorkflowDiffPageClampsPageSize(t *testing.T) {
	raw, _ := json.Marshal(workflowRuleAudit{Entries: []workflowRuleTrace{
		trace("style.body.bold", "writer_observed", "pass", "false", "true", "true"),
	}})
	page := BuildWorkflowDiffPage("job-1", string(raw), nil, "", "", 1, 99999)
	if page.PageSize != workflowDiffMaxPageSize {
		t.Fatalf("PageSize = %d, want clamped %d", page.PageSize, workflowDiffMaxPageSize)
	}
}

func TestBuildWorkflowDiffPageHandlesCorruptAudit(t *testing.T) {
	page := BuildWorkflowDiffPage("job-1", "{not json", nil, "", "", 1, 20)
	if page.Total != 0 {
		t.Fatalf("Total = %d, want 0 for corrupt audit", page.Total)
	}
	if page.Entries == nil {
		t.Fatal("Entries must be an empty slice, not nil")
	}
}

func TestAttachWorkflowTraceLocationsFillsFromSnapshot(t *testing.T) {
	entries := []workflowRuleTrace{
		{RuleID: "style.body.bold", NodeID: "p:ABC123"},
		{RuleID: "style.body.bold", NodeID: "p:missing"},
		{RuleID: "flow.page_break_before"},
	}
	snapshot := paperastSnapshotForTest()
	attachWorkflowTraceLocations(entries, snapshot)

	if entries[0].OfficePath != "/word/document.xml/p[1]" {
		t.Fatalf("OfficePath = %q", entries[0].OfficePath)
	}
	if entries[0].ParaIndex != 3 {
		t.Fatalf("ParaIndex = %d, want 3", entries[0].ParaIndex)
	}
	if entries[0].Section != "heading_1" {
		t.Fatalf("Section = %q", entries[0].Section)
	}
	// 未命中快照的条目保持空值，绝不编造位置
	if entries[1].OfficePath != "" || entries[1].ParaIndex != 0 {
		t.Fatalf("unmatched node must stay empty, got %+v", entries[1])
	}
	// 没有 NodeID 的条目直接跳过
	if entries[2].OfficePath != "" {
		t.Fatalf("entry without NodeID must stay empty, got %+v", entries[2])
	}
}

// paperastSnapshotForTest 构造一个最小快照用于定位回填测试。
func paperastSnapshotForTest() paperast.Snapshot {
	return paperast.Snapshot{
		Version: paperast.Version,
		Nodes: []paperast.Node{
			{
				NodeID:       "p:ABC123",
				OfficePath:   "/word/document.xml/p[1]",
				ParaID:       "ABC123",
				Index:        3,
				NodeType:     "paragraph",
				SemanticRole: "heading_1",
				Text:         "第一章 绪论",
				SourcePart:   "word/document.xml",
			},
		},
	}
}

func TestWorkflowTextPreviewTruncatesByRune(t *testing.T) {
	// 中文按 rune 截断，不能按字节，否则会出现半个汉字
	text := "第一章绪论这是一段很长的正文内容用于测试截断行为是否正确处理中文字符"
	got := workflowTextPreview(text, 10)
	if got == "" {
		t.Fatal("preview is empty")
	}
	runes := []rune(got)
	// 10 个汉字 + 省略号
	if len(runes) != 11 {
		t.Fatalf("preview rune len = %d, want 11 (10 + ellipsis); got %q", len(runes), got)
	}
	if workflowTextPreview("short", 60) != "short" {
		t.Fatal("short text must be returned unchanged")
	}
}
