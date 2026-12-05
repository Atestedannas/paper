package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRoleSectionStartTypeBelongsToTargetSection(t *testing.T) {
	old := `<w:sectPr><w:headerReference w:type="default" r:id="tocHeader"/><w:type w:val="continuous"/><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr>`
	tail := `<w:sectPr><w:headerReference w:type="default" r:id="bodyHeader"/><w:type w:val="nextPage"/><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p><w:pPr>` + old + `</w:pPr><w:r><w:t>Previous section</w:t></w:r></w:p><w:p/><w:p w14:paraId="ABC123"><w:r><w:t>1 Introduction</w:t></w:r></w:p>` + tail + `</w:body></w:document>`
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"body_start": {SectionBreak: true, SectionBreakType: "oddPage"}}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Text: "1 Introduction", Role: "heading_1", Index: 2, Confidence: 1, Trusted: true}}
	got, _ := applySectionBreaksToDocumentXML(doc, profile, roles)
	if !strings.Contains(got, old) {
		t.Errorf("applySectionBreaksToDocumentXML(oddPage) changed previous section properties, want original header, numbering and continuous type")
	}
	assertSectionStartForText(t, got, "1 Introduction", "oddPage")
	if !strings.Contains(got, `r:id="bodyHeader"`) || !strings.Contains(got, `<w:pgNumType w:fmt="decimal" w:start="1"/>`) {
		t.Errorf("applySectionBreaksToDocumentXML(oddPage) lost target section running references or numbering")
	}
	if again, count := applySectionBreaksToDocumentXML(got, profile, roles); again != got || count != 0 {
		t.Errorf("applySectionBreaksToDocumentXML(oddPage, second pass) changed=%d, want unchanged/0", count)
	}
}

func TestRoleSectionSplitCopiesOldScopeBeforeChangingNewStart(t *testing.T) {
	section := `<w:sectPr><w:headerReference w:type="default" r:id="bodyHeader"/><w:type w:val="continuous"/><w:pgNumType w:fmt="decimal"/><w:cols w:num="2"/></w:sectPr>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p><w:r><w:t>Previous content</w:t></w:r></w:p><w:p w14:paraId="ABC123"><w:r><w:t>1 Introduction</w:t></w:r></w:p>` + section + `</w:body></w:document>`
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"body_start": {SectionBreak: true, SectionBreakType: "oddPage"}}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Text: "1 Introduction", Role: "heading_1", Index: 1, Confidence: 1, Trusted: true}}
	got, _ := applySectionBreaksToDocumentXML(doc, profile, roles)
	assertSectionStartForText(t, got, "Previous content", "continuous")
	assertSectionStartForText(t, got, "1 Introduction", "oddPage")
	if strings.Count(got, `r:id="bodyHeader"`) != 2 || strings.Count(got, `<w:cols w:num="2"/>`) != 2 {
		t.Errorf("applySectionBreaksToDocumentXML(split section) lost copied layout: %s", got)
	}
	if again, count := applySectionBreaksToDocumentXML(got, profile, roles); again != got || count != 0 {
		t.Errorf("applySectionBreaksToDocumentXML(split section, second pass) changed=%d, want unchanged/0", count)
	}
}

func TestRolePaginationReadsCurrentSectionRatherThanPreviousType(t *testing.T) {
	for _, tc := range []struct {
		previous, current string
		wantPageBreak     bool
	}{
		{previous: "nextPage", current: "continuous", wantPageBreak: true},
		{previous: "continuous", current: "nextPage", wantPageBreak: false},
		{previous: "oddPage", current: "nextColumn", wantPageBreak: true},
		{previous: "continuous", current: "oddPage", wantPageBreak: false},
	} {
		t.Run(tc.previous+"/"+tc.current, func(t *testing.T) {
			doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p><w:pPr><w:sectPr><w:type w:val="` + tc.previous + `"/></w:sectPr></w:pPr><w:r><w:t>Previous section</w:t></w:r></w:p><w:p/><w:p w14:paraId="ABC123"><w:r><w:t>References</w:t></w:r></w:p><w:sectPr><w:type w:val="` + tc.current + `"/></w:sectPr></w:body></w:document>`
			profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {PageBreakBefore: true}}}
			roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Text: "References", Role: "references_title", Index: 2, Confidence: 1, Trusted: true}}
			got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, roles)
			if added := strings.Contains(got, "<w:pageBreakBefore"); added != tc.wantPageBreak {
				t.Errorf("applyRoleFormatPlanToDocumentXML(previous=%s,current=%s) adds pageBreakBefore=%t, want %t", tc.previous, tc.current, added, tc.wantPageBreak)
			}
		})
	}
}

func assertSectionStartForText(t *testing.T, document, text, want string) {
	t.Helper()
	snapshot := paperast.ExtractDocumentXML(document)
	for _, node := range snapshot.Nodes {
		if node.Text != text {
			continue
		}
		for _, section := range snapshot.Sections {
			if section.ID == node.PageSectionID {
				if section.BreakType != want {
					t.Errorf("section containing %q start type=%s, want %s", text, section.BreakType, want)
				}
				return
			}
		}
	}
	t.Errorf("section containing %q not found, want %s", text, want)
}
