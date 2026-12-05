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
