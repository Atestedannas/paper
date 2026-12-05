package service

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAuditFlowChecksCurrentSectionAndDoesNotCountOldSectionPadding(t *testing.T) {
	for _, tc := range []struct {
		start                 string
		blanks                int
		wantPage, wantPadding string
	}{
		{start: "nextPage", blanks: 1, wantPage: "pass", wantPadding: "pass"},
		{start: "oddPage", blanks: 1, wantPage: "pass", wantPadding: "pass"},
		{start: "evenPage", blanks: 1, wantPage: "pass", wantPadding: "pass"},
		{start: "continuous", blanks: 1, wantPage: "fail", wantPadding: "pass"},
		{start: "nextColumn", blanks: 1, wantPage: "fail", wantPadding: "pass"},
		{start: "nextPage", blanks: 3, wantPage: "pass", wantPadding: "fail"},
	} {
		t.Run(tc.start+tc.wantPadding, func(t *testing.T) {
			// Four blank paragraphs and the old section host belong to the
			// previous page scope. Only the target scope's blanks are padding.
			blank := `<w:p><w:r><w:t></w:t></w:r></w:p>`
			doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p><w:r><w:t>Previous section</w:t></w:r></w:p>` + strings.Repeat(blank, 4) + `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` + strings.Repeat(blank, tc.blanks) + `<w:p w14:paraId="ABC123"><w:r><w:t>References</w:t></w:r></w:p><w:sectPr><w:type w:val="` + tc.start + `"/></w:sectPr></w:body></w:document>`
			snapshot := paperast.ExtractDocumentXML(doc)
			var target paperast.Node
			for _, node := range snapshot.Nodes {
				if node.Text == "References" {
					target = node
				}
			}
			if target.NodeID == "" {
				t.Fatal("ExtractDocumentXML() lost References target")
			}
			profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {PageBreakBefore: true, BlankParagraphsBefore: 1}}}
			plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: target.NodeID, Role: "references_title", Index: target.Index, Text: target.Text, Trusted: true, Confidence: 1}})
			audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "", nil)
			found := map[string]workflowRuleTrace{}
			for _, entry := range audit.Entries {
				found[entry.RuleID] = entry
			}
			if entry := found["flow.page_break_before"]; entry.Verification != tc.wantPage || entry.Execution != "unchanged" {
				t.Errorf("audit current section %s pagination=%+v, want status %s and unchanged", tc.start, entry, tc.wantPage)
			}
			if entry := found["flow.blank_paragraphs_before"]; entry.Verification != tc.wantPadding || entry.Actual != tc.blanks || entry.Expected != 1 {
				t.Errorf("audit current section %s blank count=%+v, want actual %d, expected 1 and status %s", tc.start, entry, tc.blanks, tc.wantPadding)
			}
		})
	}
}
