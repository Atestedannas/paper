package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCTitleStaysWithFirstEntryWithoutInventingFontRule(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{}}
	roles := []roleclassify.Assignment{
		{NodeID: "p:AB001001", Role: "toc_title", Text: "Contents", Index: 0, Trusted: true, Confidence: 1},
		{NodeID: "p:AB001002", Role: "toc_entry", Text: "1 Introduction1", Index: 1, Trusted: true, Confidence: 1},
	}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="AB001001"><w:bookmarkStart w:id="1" w:name="title"/><w:r><w:t>Contents</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p><w:p w14:paraId="AB001002"><w:r><w:instrText>TOC</w:instrText></w:r><w:r><w:t>1 Introduction1</w:t></w:r></w:p>`)
	issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || len(issues) != 1 || issues[0].Property != "tocTitleKeepNext" {
		t.Errorf("ValidateRoleFormatPlan(unbound TOC title) = %+v,%v, want missing TOC title binding", issues, err)
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, `<w:keepNext`) || !strings.Contains(got, `w:name="title"`) || !strings.Contains(got, `TOC`) || strings.Contains(got, `<w:rFonts`) || strings.Contains(got, `<w:pageBreakBefore`) {
		t.Errorf("saved TOC title binding = %s, want keepNext without font, page-break or field changes", got)
	}
	if issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved title binding) = %+v,%v", issues, err)
	}
	if plan := BuildRoleFormatPlan(profile, roles); plan[0].Apply || plan[0].Reason != "template_rule_missing_preserve_original" {
		t.Errorf("font rule gap was cleared by structural binding: %+v", plan[0])
	}
}

func TestTOCTitleBindingPreservesOtherScopesAndExplicitOptOut(t *testing.T) {
	for _, tc := range []struct {
		name          string
		entryRole     string
		entryIndex    int
		trusted       bool
		explicitFalse bool
	}{
		{"body next", "body", 1, true, false},
		{"distant entry", "toc_entry", 3, true, false},
		{"untrusted entry", "toc_entry", 1, false, false},
		{"explicit opt out", "toc_entry", 1, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{}}
			if tc.explicitFalse {
				profile.Styles["toc_title_en"] = templateprofile.StyleRule{KeepNextSet: true, PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext": {State: "resolved", Value: "false", Source: "explicit_requirement: 目录标题不与下段同页"},
				}}
			}
			plan := BuildRoleFormatPlan(profile, []roleclassify.Assignment{
				{NodeID: "p:AB001001", Role: "toc_title", Text: "Contents", Index: 0, Trusted: true, Confidence: 1},
				{NodeID: "p:AB001002", Role: tc.entryRole, Index: tc.entryIndex, Trusted: tc.trusted, Confidence: 1},
			})
			if plan[0].Flow != nil && plan[0].Flow.KeepNext {
				t.Errorf("BuildRoleFormatPlan(%s) created unsupported title binding: %+v", tc.name, plan[0])
			}
		})
	}
}
