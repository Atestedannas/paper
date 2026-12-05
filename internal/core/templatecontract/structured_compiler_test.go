package templatecontract

import (
	"context"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type structuredCompilerClient string

func (c structuredCompilerClient) ChatCompletion(string) (string, error) { return string(c), nil }

func structuredCompilerRules() RuleSet {
	return Build(&templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"heading_1": {Label: "heading_1", FontEastAsia: "SimHei", FontSizeHalfPt: "32", Alignment: "center"},
	}})
}

func structuredCompilerTemplate() paperast.Snapshot {
	return paperast.Snapshot{Nodes: []paperast.Node{{
		NodeID: "body:p:000214", NodeType: "paragraph", Text: "Chapter One", SemanticRole: "heading", LogicalLevel: 1, Confidence: .99,
	}}}
}

func TestCompileStructuredCandidatesAppliesOnlyMatchingDeterministicRule(t *testing.T) {
	rules, outcomes := CompileStructuredCandidates(context.Background(), structuredCompilerClient(`{"rule_id":"H1","selector":{"role":"heading_1"},"constraints":{"font":{"east_asia":"SimHei"},"size_pt":16,"alignment":"center"},"source_evidence_ids":["ev:ooxml:font-east-asia","ev:ooxml:size","ev:ooxml:alignment"],"confidence":0.98}`), "template", structuredCompilerTemplate(), structuredCompilerRules(), nil)
	if len(outcomes) != 1 || !outcomes[0].Applied || rules.Evidence["candidate.H1"] == "" {
		t.Fatalf("outcomes=%#v evidence=%#v", outcomes, rules.Evidence)
	}
}

func TestCompileStructuredCandidatesRecordsConflictWithoutOverwritingOOXML(t *testing.T) {
	rules, outcomes := CompileStructuredCandidates(context.Background(), structuredCompilerClient(`{"rule_id":"H1.CONFLICT","selector":{"role":"heading_1"},"constraints":{"size_pt":12},"source_evidence_ids":["ev:ooxml:size"],"confidence":0.98}`), "template", structuredCompilerTemplate(), structuredCompilerRules(), nil)
	if len(outcomes) != 1 || outcomes[0].Applied || outcomes[0].Reason == "" {
		t.Fatalf("outcomes=%#v", outcomes)
	}
	if got := rules.Styles["heading_1"].FontSizeHalfPt; got != "32" {
		t.Fatalf("deterministic size overwritten: %q", got)
	}
	if rules.Evidence["candidate_rejected.heading_1"] == "" {
		t.Fatalf("rejection evidence missing: %#v", rules.Evidence)
	}
}

func TestRoleEvidenceTypesTemplateTableTextAsRequirement(t *testing.T) {
	subject := paperast.Node{NodeID: "p:1", NodeType: "paragraph", Text: "Heading"}
	items := roleEvidence("heading_1", templateprofile.StyleRule{}, subject, []paperast.Node{
		{NodeID: "body:table:1:row:1:cell:1:p:0", NodeType: "table_cell_paragraph", Text: "Heading requirements", Confidence: .99},
		{NodeID: "textbox:000001", ParentNodeID: "p:1", NodeType: "instruction_textbox", Text: "Leave one line", Confidence: .9},
		{NodeID: "textbox:000002", ParentNodeID: "p:other", NodeType: "instruction_textbox", Text: "Unrelated", Confidence: .9},
	}, map[string][]evidence.Item{
		"textbox:000001": {{Property: "bbox", Page: 2, BBox: []float64{10, 20, 40, 30}}},
		"p:1":            {{Property: "bbox", Page: 2, BBox: []float64{10, 40, 80, 55}}},
	})
	if len(items) != 3 || items[0].SourceType != "requirement_text" || items[1].SourceType != "instruction_textbox" || items[2].Property != "bbox" {
		t.Fatalf("evidence types=%#v", items)
	}
	if items[1].Relation != "above" || items[1].Page != 2 || len(items[1].BBox) != 4 {
		t.Fatalf("instruction evidence=%#v want positioned above subject", items[1])
	}
}

func TestRoleEvidenceCarriesTypedPageBreakBefore(t *testing.T) {
	items := roleEvidence("heading_1", templateprofile.StyleRule{}, paperast.Node{NodeID: "p:1", NodeType: "paragraph", Text: "Heading", PageBreakBefore: true}, nil, nil)
	for _, item := range items {
		if item.Property == "page_break_before" && item.Normalized == true && item.SourceType == "ooxml_observation" {
			return
		}
	}
	t.Fatalf("typed page-break evidence missing: %#v", items)
}

func TestRoleEvidenceExcludesRequirementTextForAnotherRole(t *testing.T) {
	subject := paperast.Node{NodeID: "p:1", NodeType: "paragraph", Text: "Heading"}
	items := roleEvidence("heading_1", templateprofile.StyleRule{}, subject, []paperast.Node{
		{NodeID: "body:table:1:row:1:cell:1:p:0", NodeType: "table_cell_paragraph", Text: "正文：小四号宋体", Confidence: .99},
		{NodeID: "body:table:1:row:2:cell:1:p:0", NodeType: "table_cell_paragraph", Text: "一级标题：三号黑体居中", Confidence: .99},
	}, nil)
	if len(items) != 1 || items[0].SourceNodeID != "body:table:1:row:2:cell:1:p:0" {
		t.Fatalf("role-scoped requirement evidence = %#v", items)
	}
}

func TestRoleVariantUsesHeadingNumberingInsteadOfStyle(t *testing.T) {
	if got := roleVariant("heading_1", "\u4e00 Literature Review"); got != "humanities" {
		t.Fatalf("humanities variant=%q", got)
	}
	if got := roleVariant("heading_1", "1 Introduction"); got != "science" {
		t.Fatalf("science variant=%q", got)
	}
	if got := roleVariant("body", "1 Introduction"); got != "" {
		t.Fatalf("body variant=%q", got)
	}
}
