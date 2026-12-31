package verify

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/renderverify"
)

func TestIssueFromLayoutDefectPreservesLocationAndTruncatesExcerpt(t *testing.T) {
	longAnchor := strings.Repeat("图题摘录测试", 20) // 120 runes
	defect := renderverify.LayoutDefect{
		Kind:        "rendered_caption_orphan",
		Severity:    renderverify.SeverityError,
		Page:        14,
		Pages:       []int{13, 14},
		Message:     "第 14 页图题与上一页图片跨页分离",
		AutoFixable: true,
		Target:      "word/document.xml",
		AnchorText:  "  " + longAnchor + "  ",
	}

	got := IssueFromLayoutDefect(defect)
	if got.Kind != defect.Kind || got.Severity != "error" || got.Message != defect.Message || got.Target != defect.Target {
		t.Fatalf("basic fields mismatch: %+v", got)
	}
	if got.Page != 14 || len(got.Pages) != 2 || got.Pages[0] != 13 || got.Pages[1] != 14 {
		t.Fatalf("page fields mismatch: %+v", got)
	}
	if len([]rune(got.Excerpt)) != 80 {
		t.Fatalf("expected Excerpt truncated to 80 runes, got %d", len([]rune(got.Excerpt)))
	}
	if got.RuleSource != "render_layout_audit" || !got.AutoFixable || got.Suggestion == "" {
		t.Fatalf("expected RuleSource/AutoFixable/Suggestion populated: %+v", got)
	}
	// 修改原 defect.Pages 不应污染已生成的 Issue
	defect.Pages[0] = 99
	if got.Pages[0] != 13 {
		t.Fatalf("expected Pages slice copied defensively, got %v", got.Pages)
	}

	// JSON 序列化应同时包含旧字段（kind/severity/message/target）与新增可选字段
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"kind", "severity", "message", "target", "page", "pages", "excerpt", "rule_source", "suggestion", "auto_fixable"} {
		if _, ok := m[key]; !ok {
			t.Errorf("JSON output missing key %q: %s", key, string(data))
		}
	}

	// 去重校验
	res := &Result{}
	appendLayoutIssueDedup(res, renderverify.SeverityError, got)
	appendLayoutIssueDedup(res, renderverify.SeverityError, got)
	if len(res.RepairableIssues) != 1 {
		t.Fatalf("expected deduplicated RepairableIssues length 1, got %d", len(res.RepairableIssues))
	}
}
