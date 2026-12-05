package fileprocessor

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestWorkflowRoleDiffSampleRender(t *testing.T) {
	details := []RoleParaDetail{
		{
			NodeID: "P:A1B2C3", ParaIndex: 12, Role: "heading_1", Text: "1 绪论",
			Applied: true, RuleKey: "heading_1",
			Residual: []RolePropDiff{
				{Property: "fontSizeHalfPt", Expected: "32", Actual: "24"},
				{Property: "alignment", Expected: "center", Actual: "left"},
				{Property: "font.eastAsia", Expected: "黑体", Actual: "宋体"},
			},
		},
		{
			NodeID: "P:D9E8F7", ParaIndex: 45, Role: "body", Text: "随着深度学习的发展，自然语言处理技术在文本分类任务上取得了显著的进展。",
			Applied: true, RuleKey: "body",
			TemplateRule: &templateprofile.StyleRule{
				FontEastAsia:  "宋体",
				FontASCII:     "Times New Roman",
				FontSizeHalfPt: "24",
				Bold:          false,
				BoldSet:       true,
				Alignment:     "both",
				Line:          "400",
				LineRule:      "exact",
				FirstLineChars: "200",
			},
		},
		{
			NodeID: "P:0912AB", ParaIndex: 200, Role: "references", Text: "参考文献标题",
			Applied:  false,
			Reason:   "template_rule_missing_preserve_original",
		},
		{
			NodeID: "P:3C4D5E", ParaIndex: 201, Role: "heading_1", Text: "2 相关工作",
			Applied: true, RuleKey: "heading_1",
			Residual: []RolePropDiff{
				{Property: "beforeLines", Expected: "100", Actual: "0"},
				{Property: "line", Expected: "400", Actual: "414"},
			},
		},
	}
	var buf bytes.Buffer
	l := &formatRunLog{logger: log.New(&buf, "", 0)}
	ctx := withFormatRunLog(context.Background(), l)
	FormatLogRoleParaDiffs(ctx, "第5步：段落级格式差异明细（模板要求→修改后，供人工核查）", details)
	t.Logf("\n%s", buf.String())
	// 单元断言：仅确认渲染函数在空日志上下文下不崩溃，中文辅助函数输出正确。
	if got := localizeWorkflowPropValue("fontSizeHalfPt", "24"); got != "小四（12.0 磅）" {
		t.Fatalf("fontSizeHalfPt localize = %q", got)
	}
	if got := localizeWorkflowPropValue("alignment", "both"); got != "两端对齐" {
		t.Fatalf("alignment localize = %q", got)
	}
	if got := localizeWorkflowPropValue("bold", "true"); got != "是" {
		t.Fatalf("bold localize = %q", got)
	}
	if got := localizeWorkflowReason("unknown_or_low_confidence_preserve_original"); got == "" {
		t.Fatalf("reason localize empty")
	}
	if got := localizeWorkflowRole("heading_1"); got != "一级标题" {
		t.Fatalf("role localize = %q", got)
	}
	if !strings.Contains(buf.String(), "段落 #13，角色=一级标题") {
		t.Fatalf("rendered output missing expected line:\n%s", buf.String())
	}
}
