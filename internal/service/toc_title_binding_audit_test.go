package service

import (
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCTitleBindingAuditChecksFinalFileDespiteMissingFontRule(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{
		{NodeID: "p:AB001001", Role: "toc_title", Text: "Contents", Index: 0, Trusted: true, Confidence: 1},
		{NodeID: "p:AB001002", Role: "toc_entry", Text: "1 Introduction1", Index: 1, Trusted: true, Confidence: 1},
	})
	snapshot := func(keep bool) paperast.Snapshot {
		properties := ""
		if keep {
			properties = `<w:pPr><w:keepNext/></w:pPr>`
		}
		path := filepath.Join(t.TempDir(), "snapshot.docx")
		writeWorkflowDocxPackage(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p w14:paraId="AB001001">` + properties + `<w:r><w:t>Contents</w:t></w:r></w:p><w:p w14:paraId="AB001002"><w:r><w:t>1 Introduction1</w:t></w:r></w:p></w:body></w:document>`})
		result, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, finalKeep := range []bool{false, true} {
		audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot(false), snapshot(true), snapshot(finalKeep), "final", "", nil)
		found := false
		for _, entry := range audit.Entries {
			if entry.RuleID != "flow.toc_title_keep_next" {
				continue
			}
			found = true
			want := "review"
			if finalKeep {
				want = "pass"
			}
			if entry.Verification != want {
				t.Errorf("audit final keepNext=%t: %+v, want %s", finalKeep, entry, want)
			}
		}
		if !found {
			t.Error("missing independent TOC title binding audit")
		}
	}
}

func TestBilingualChapterBoundaryRemainsVisibleInRuleAudit(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "24"}},
		Sections: map[string]templateprofile.SectionRule{"heading_1": {PageBreakBefore: true, DetectedFrom: "explicit_requirement: 每一章应另起页"}}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{
		{NodeID: "p:CN01", Role: "heading_1", Text: "绪论", Index: 0, Trusted: true, Confidence: 1},
		{NodeID: "p:EN01", Role: "heading_1", Text: "1 Introduction", Index: 1, Trusted: true, Confidence: 1},
	})
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{
		{NodeID: "p:CN01", Text: "绪论", EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: "24"}},
		{NodeID: "p:EN01", Text: "1 Introduction", EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: "24"}},
	}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "", nil)
	found := false
	for _, entry := range audit.Entries {
		if entry.NodeID == "p:EN01" && entry.RuleID == "flow.boundary_unresolved" {
			found = entry.Verification == "review" && entry.Execution == "skipped"
		}
	}
	if !found {
		t.Error("font compliance hid the unresolved bilingual chapter boundary")
	}
}
