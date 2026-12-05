package templateapply

import (
	"slices"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRolePlanCachedPaddingNeedsReviewAndPreservesSourceBlanks(t *testing.T) {
	const blank = `<w:p><w:r><w:t></w:t></w:r></w:p>`
	const reason = "observed_blank_paragraphs_cross_leading_rendered_page_cache"
	profile := &templateprofile.Profile{
		Sections: map[string]templateprofile.SectionRule{"abstract_en": {ObservedBlankParagraphsBefore: 16, ReviewRequired: true, ReviewReason: reason, DetectedFrom: "not_found"}},
		Styles:   map[string]templateprofile.StyleRule{"abstract_en": {FontSizeHalfPt: "30"}},
	}
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "abstract_en_title", Text: "Abstract", Index: 4, Trusted: true, Confidence: .95}}
	plan := BuildRoleFormatPlan(profile, roles)
	if len(plan) != 1 || plan[0].Flow == nil {
		t.Fatalf("BuildRoleFormatPlan(cached padding) = %+v, want one flow", plan)
	}
	flow := plan[0].Flow
	if !flow.ReviewRequired || flow.BlankParagraphsBefore != 0 || flow.PageBreakBefore || flow.SectionBreakType != "" ||
		!slices.Contains(flow.Evidence, reason) || !slices.Contains(flow.Evidence, "observed_blank_paragraphs_before:16") {
		t.Errorf("BuildRoleFormatPlan(cached padding).Flow = %+v, want review/observed16/executable0 and no hard boundary", flow)
	}
	hard := `<w:p><w:r><w:br w:type="page"/></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + hard + strings.Repeat(blank, 3) +
		`<w:p w14:paraId="ABC123"><w:r><w:t>Abstract</w:t></w:r></w:p></w:body></w:document>`
	after, _ := applyRoleFormatPlanToDocumentXML(doc, profile, roles)
	if !strings.Contains(after, hard+strings.Repeat(blank, 3)) || strings.Count(after, blank) != 3 || strings.Contains(after, `<w:pageBreakBefore`) {
		t.Errorf("applyRoleFormatPlanToDocumentXML(cached padding) = %s, want original hard break and three blanks with no added boundary/padding", after)
	}
	if !strings.Contains(after, `<w:sz w:val="30"/>`) {
		t.Errorf("applyRoleFormatPlanToDocumentXML(cached padding) = %s, want independent known title formatting applied", after)
	}
	if again, count := applyRoleFormatPlanToDocumentXML(after, profile, roles); again != after || count != 0 {
		t.Errorf("applyRoleFormatPlanToDocumentXML(cached padding, second pass) changed = %d, want unchanged/0", count)
	}
}

func TestRolePlanExplicitBlankCountStillAppliesWithCachedTarget(t *testing.T) {
	const blank = `<w:p><w:r><w:t></w:t></w:r></w:p>`
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"abstract_en": {BlankParagraphsBefore: 2}}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "abstract_en_title", Text: "Abstract", Index: 1, Trusted: true, Confidence: .95}}
	target := `<w:p w14:paraId="ABC123"><w:r><w:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p><w:r><w:t>Previous</w:t></w:r></w:p>` + target + `</w:body></w:document>`
	after, _ := applyRoleFormatPlanToDocumentXML(doc, profile, roles)
	if strings.Count(after, blank) != 2 || !strings.Contains(after, target) {
		t.Errorf("applyRoleFormatPlanToDocumentXML(explicit two blanks) = %s, want two blanks and unchanged cached target", after)
	}
	plan := BuildRoleFormatPlan(profile, roles)
	if len(plan) != 1 || plan[0].Flow == nil || plan[0].Flow.ReviewRequired {
		t.Errorf("BuildRoleFormatPlan(explicit two blanks) = %+v, want executable flow without review", plan)
	}
}
