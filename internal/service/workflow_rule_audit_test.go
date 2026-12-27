package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestRuleAuditDoesNotTreatBoldEvidenceAsFormatting(t *testing.T) {
	style := templateprofile.StyleRule{Bold: false, BoldSet: true, BoldEvidence: "resolved_samples=23 bold=0 nonbold=23"}
	got := auditStyleProperties(&style)
	if _, exists := got["bold_evidence"]; exists {
		t.Fatalf("audit properties include diagnostic evidence: %v", got)
	}
	if got["bold"] != false {
		t.Fatalf("audit properties=%v, want explicit bold=false", got)
	}
}

func TestRuleAuditFallbackPlanIsSafeForPostgresJSON(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontSizeHalfPt: "24"}}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:ABCD", Role: "acknowledgements", Trusted: true}})
	if !strings.ContainsRune(plan[0].RuleKey, 0) {
		t.Fatal("fixture must exercise internal fallback separator")
	}
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:ABCD", Text: "感谢老师", SourcePart: "word/document.xml", EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: "24"}}}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	result := workflow.RunResult{}
	if err := attachWorkflowRuleAudit(&result, audit); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(result.VerifyResult)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), `\u0000`) {
		t.Fatal("serialized verify result contains a NUL escape rejected by PostgreSQL JSONB")
	}
	if !strings.ContainsRune(plan[0].RuleKey, 0) {
		t.Fatal("audit serialization changed the executable fallback plan")
	}
}

func TestRuleAuditDetectsLaterWriterAndInvalidatesOldVisualPass(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontSizeHalfPt: "24"}}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:ABCD", Role: "body", Trusted: true}})
	snapshot := func(size string) paperast.Snapshot {
		return paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:ABCD", SourcePart: "word/document.xml", Text: "正文内容", SemanticRole: "body_paragraph", EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: size}}}}
	}
	for _, tc := range []struct {
		name, finalSize, visualSHA, wantStatus string
		wantReview                             bool
	}{
		{"same final artifact", "24", "final", "pass", false},
		{"later writer regressed font", "28", "final", "fail", true},
		{"old rendered artifact", "24", "old", "pass", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot("20"), snapshot("24"), snapshot(tc.finalSize), "final", tc.visualSHA, &PythonVisualReport{VisualVerdict: "pass"})
			if len(audit.Entries) != 1 || audit.Entries[0].Verification != tc.wantStatus || audit.NeedsReview != tc.wantReview {
				t.Fatalf("audit = %#v, want property=%s review=%t", audit, tc.wantStatus, tc.wantReview)
			}
			result := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
			if err := attachWorkflowRuleAudit(&result, audit); err != nil {
				t.Fatal(err)
			}
			if tc.wantReview && (result.VerifyResult.Passed || result.Status != workflow.StatusManualReview) {
				t.Fatalf("final gate = %#v, want manual_review and passed=false", result)
			}
		})
	}
}

func TestAuditDoesNotTreatChangedIndexesAsStableIdentity(t *testing.T) {
	source := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "index:1", Text: "目标段落"}}}
	final := paperast.Snapshot{Nodes: []paperast.Node{
		{NodeID: "index:1", Text: "另一段落", SourcePart: "word/document.xml"},
		{NodeID: "index:2", Text: "目标段落", SourcePart: "word/document.xml"},
	}}
	if node := auditNode(final, source, "index:1"); node == nil || node.NodeID != "index:2" {
		t.Fatalf("auditNode after index shift = %#v, want index:2", node)
	}
	final.Nodes = append(final.Nodes, paperast.Node{NodeID: "index:3", Text: "目标段落", SourcePart: "word/document.xml"})
	if node := auditNode(final, source, "missing"); node != nil {
		t.Fatalf("missing source = %#v, want nil", node)
	}
	if node := auditNode(final, source, "index:1"); node != nil {
		t.Fatalf("ambiguous fallback = %#v, want nil", node)
	}
}

func TestAuditReportsSkippedPaginationSeparatelyFromSectionReview(t *testing.T) {
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"acknowledgements_title": {PageBreakBefore: true, SectionBreak: true, SectionBreakType: "nextPage", DetectedFrom: "template:p:42"}}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:ABCD", Role: "acknowledgements_title", Trusted: true}})
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:ABCD", Text: "致谢", PageBreakBefore: true}}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	statuses := map[string]string{}
	for _, entry := range audit.Entries {
		statuses[entry.RuleID] = entry.Verification
	}
	if statuses["flow.page_break_before"] != "pass" || statuses["flow.section_break"] != "review" || !audit.NeedsReview {
		t.Fatalf("pagination/section outcomes = %#v, want pass/review with review gate", statuses)
	}
}

func TestRuleAuditResolvesBlankParagraphsBefore(t *testing.T) {
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {BlankParagraphsBefore: 2, DetectedFrom: "template:p:9"}}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:REF", Role: "references_title", Trusted: true}})
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{
		{NodeID: "P:A", Text: "正文", SourcePart: "word/document.xml", Index: 0, NodeType: "paragraph"},
		{NodeID: "P:B", Text: "", SourcePart: "word/document.xml", Index: 1, NodeType: "paragraph"},
		{NodeID: "P:C", Text: "", SourcePart: "word/document.xml", Index: 2, NodeType: "paragraph"},
		{NodeID: "P:REF", Text: "参考文献", SourcePart: "word/document.xml", Index: 3, NodeType: "paragraph"},
	}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	found := false
	for _, entry := range audit.Entries {
		if entry.RuleID != "flow.blank_paragraphs_before" {
			continue
		}
		found = true
		if entry.Verification != "pass" || entry.Actual != 2 {
			t.Fatalf("blank paragraphs entry = %#v, want pass actual=2", entry)
		}
	}
	if !found {
		t.Fatalf("missing flow.blank_paragraphs_before entry: %#v", audit.Entries)
	}
	if audit.NeedsReview {
		t.Fatalf("resolved blank-paragraph requirement still forced review: %#v", audit)
	}
}

func TestRuleAuditCompactSerializationAvoidsExplosionAndSummarizesLog(t *testing.T) {
	// 模拟 300 个正文段落 × 多条样本来源与编译器证据，验证不再在每条 entry 中重复深拷贝导致数十 MB 膨胀
	sources := make([]templateprofile.StyleSource, 0, 40)
	for i := 0; i < 40; i++ {
		sources = append(sources, templateprofile.StyleSource{
			Part: "word/document.xml",
			Text: strings.Repeat("示例段落文本用于模拟真实高校模板长证据链条", 8),
		})
	}
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "360",
				LineRule:       "auto",
				Alignment:      "both",
				FirstLineChars: "200",
				Sources:        sources,
			},
		},
		Requirements: []string{"正文宋体小四号1.5倍行距"},
	}
	rules := templatecontract.Build(profile)
	assigns := make([]roleclassify.Assignment, 0, 300)
	nodes := make([]paperast.Node, 0, 300)
	for i := 0; i < 300; i++ {
		id := "P:NODE" + strings.Repeat("A", 1) + string(rune('0'+(i%10))) + "_" + strings.Repeat("0", 3)
		nodeID := id + string(rune('A'+(i%26)))
		assigns = append(assigns, roleclassify.Assignment{NodeID: nodeID, Role: "body", Index: i, Trusted: true})
		nodes = append(nodes, paperast.Node{
			NodeID:       nodeID,
			Text:         "正文内容示例",
			SourcePart:   "word/document.xml",
			SemanticRole: "body_paragraph",
			EffectiveStyle: &templateprofile.StyleRule{
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "360",
				LineRule:       "auto",
				Alignment:      "both",
				FirstLineChars: "200",
			},
		})
	}
	snap := paperast.Snapshot{Nodes: nodes}
	plan := templateapply.BuildRoleFormatPlan(profile, assigns)
	audit := buildWorkflowRuleAudit(profile, rules, plan, snap, snap, snap, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	if len(audit.Entries) == 0 {
		t.Fatal("expected audit entries")
	}
	for _, e := range audit.Entries {
		if m, ok := e.Source.(map[string]any); ok {
			if _, hasSamples := m["samples"]; hasSamples {
				t.Fatal("entry.Source must not duplicate full samples slice")
			}
			if _, hasCompilerEv := m["compiler_evidence"]; hasCompilerEv {
				t.Fatal("entry.Source must not duplicate full compiler_evidence")
			}
		}
	}
	raw, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= 2*1024*1024 {
		t.Fatalf("compact RuleAudit JSON unexpectedly large: %d bytes (want < 2MB)", len(raw))
	}
	// 顶层仍保留完整样本来源
	if len(audit.Rules.Styles["body"].Sources) != 40 {
		t.Fatalf("top-level audit.Rules.Styles[body].Sources lost: got %d", len(audit.Rules.Styles["body"].Sources))
	}
	summaryLog := summarizeRuleAuditForLog(audit)
	if len(summaryLog) >= 4096 {
		t.Fatalf("log summary too large: %d bytes", len(summaryLog))
	}
	if !strings.Contains(summaryLog, `"entry_total"`) {
		t.Fatalf("log summary missing entry_total: %s", summaryLog)
	}
}
