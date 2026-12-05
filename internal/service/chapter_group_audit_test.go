package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestChapterGroupKeepNextAuditNamesTheObservedRelationship(t *testing.T) {
	profile := &templateprofile.Profile{}
	group := &paperast.ChapterHeadingGroup{ID: "chapter:1", PrimaryNodeID: "p:CN", MemberNodeIDs: []string{"p:CN", "p:EN"}, Evidence: []string{"numbering:chapter_1"}}
	plan := []templateapply.FormatPlanItem{{NodeID: "p:CN", Role: "heading_1", ChapterGroup: group, Flow: &templateapply.FlowPlan{KeepNext: true, Evidence: group.Evidence}}}
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "p:CN", Text: "第一章 绪论", EffectiveStyle: &templateprofile.StyleRule{KeepNextSet: true, KeepNext: true}}}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	found := false
	for _, entry := range audit.Entries {
		if entry.RuleID == "flow.toc_title_keep_next" {
			t.Fatal("chapter group was reported as a TOC title relationship")
		}
		if entry.RuleID == "flow.chapter_group_keep_next" {
			found = true
			if entry.Verification != "pass" {
				t.Fatalf("saved chapter group relationship not verified: %+v", entry)
			}
		}
	}
	if !found {
		t.Fatal("missing chapter group relationship audit")
	}
}
