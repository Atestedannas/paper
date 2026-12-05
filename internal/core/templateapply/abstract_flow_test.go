package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRolePlanChineseAbstractUsesItsOwnFlow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sections map[string]templateprofile.SectionRule
		wantCN   bool
		wantEN   bool
	}{
		{name: "Chinese evidence", sections: map[string]templateprofile.SectionRule{"abstract_cn": {PageBreakBefore: true, SectionBreak: true, SectionBreakType: "nextPage", DetectedFrom: "previous_paragraph"}}, wantCN: true},
		{name: "English evidence only", sections: map[string]templateprofile.SectionRule{"abstract_en": {PageBreakBefore: true, DetectedFrom: "previous_paragraph"}}, wantEN: true},
		{name: "no evidence", sections: map[string]templateprofile.SectionRule{"abstract_cn": {DetectedFrom: "not_found"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Sections: tc.sections}
			roles := []roleclassify.Assignment{
				{NodeID: "p:A00001", Role: "abstract_title", Text: "摘要", Index: 1, Trusted: true, Confidence: .95},
				{NodeID: "p:A00002", Role: "abstract_en_title", Text: "Abstract", Index: 2, Trusted: true, Confidence: .95},
			}
			plan := BuildRoleFormatPlan(profile, roles)
			if len(plan) != len(roles) {
				t.Fatalf("BuildRoleFormatPlan(%s) count = %d, want %d", tc.name, len(plan), len(roles))
			}
			for i, want := range []bool{tc.wantCN, tc.wantEN} {
				got := plan[i].Flow != nil && plan[i].Flow.PageBreakBefore
				if got != want {
					t.Errorf("BuildRoleFormatPlan(%s, %s).Flow.PageBreakBefore = %v, want %v", tc.name, roles[i].Role, got, want)
				}
			}
			// A preceding table cannot host a paragraph section break. The label's
			// pageBreakBefore still implements the explicit Chinese evidence safely.
			table := `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>评分表内容</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
			doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + table +
				`<w:p w14:paraId="A00001"><w:r><w:t>摘要</w:t></w:r></w:p>` +
				`<w:p w14:paraId="A00002"><w:r><w:t>Abstract</w:t></w:r></w:p></w:body></w:document>`
			after, _ := applyRoleFormatPlanToDocumentXML(doc, profile, roles)
			if !strings.Contains(after, table) {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s) table = changed, want original bytes", tc.name)
			}
			for i, ident := range []string{"A00001", "A00002"} {
				start := strings.Index(after, `<w:p w14:paraId="`+ident+`"`)
				if start < 0 {
					t.Fatalf("applyRoleFormatPlanToDocumentXML(%s) target %s = missing, want preserved paragraph", tc.name, ident)
				}
				end := strings.Index(after[start:], `</w:p>`)
				if end < 0 {
					t.Fatalf("applyRoleFormatPlanToDocumentXML(%s) target %s closing tag = missing, want preserved paragraph", tc.name, ident)
				}
				got := strings.Contains(after[start:start+end], `<w:pageBreakBefore`)
				want := []bool{tc.wantCN, tc.wantEN}[i]
				if got != want {
					t.Errorf("applyRoleFormatPlanToDocumentXML(%s, %s) pageBreakBefore = %v, want %v", tc.name, ident, got, want)
				}
			}
			if again, changed := applyRoleFormatPlanToDocumentXML(after, profile, roles); again != after || changed != 0 {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s, second pass) changed = %d, want unchanged/0", tc.name, changed)
			}
		})
	}
}
