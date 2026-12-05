package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRoleSectionBreakPreservesExistingRunningLayout(t *testing.T) {
	for _, oldType := range []string{`<w:type w:val="nextPage"/>`, `<w:type w:val="continuous"/>`, ""} {
		section := `<w:sectPr><w:headerReference w:type="default" r:id="headerTOC"/><w:footerReference w:type="default" r:id="footerRoman"/>` + oldType + `<w:pgSz w:w="11906" w:h="16838"/><w:pgNumType w:fmt="upperRoman" w:start="3"/><w:titlePg/><w:cols w:num="2"/></w:sectPr>`
		doc := `<w:document><w:body><w:p><w:pPr>` + section + `</w:pPr></w:p><w:p w14:paraId="ABC123"><w:r><w:t>1 Introduction</w:t></w:r></w:p></w:body></w:document>`
		profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"body_start": {SectionBreak: true, SectionBreakType: "nextPage"}}}
		assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "heading_1", Text: "1 Introduction", Index: 1, Trusted: true, Confidence: 1}}
		got, _ := applySectionBreaksToDocumentXML(doc, profile, assignments)
		for _, preserved := range []string{`r:id="headerTOC"`, `r:id="footerRoman"`, `<w:pgNumType w:fmt="upperRoman" w:start="3"/>`, `<w:titlePg/>`, `<w:cols w:num="2"/>`} {
			if !strings.Contains(got, preserved) {
				t.Errorf("applySectionBreaksToDocumentXML(type=%q) lost %s", oldType, preserved)
			}
		}
		if again, count := applySectionBreaksToDocumentXML(got, profile, assignments); again != got || count != 0 {
			t.Errorf("applySectionBreaksToDocumentXML(type=%q) second change count=%d, want unchanged/0", oldType, count)
		}
	}
}

func TestRolePaginationRecognizesExistingSectionBoundary(t *testing.T) {
	for _, kind := range []string{"nextPage", "oddPage", "evenPage", "continuous", "nextColumn"} {
		body := `<w:p><w:pPr><w:sectPr><w:type w:val="` + kind + `"/></w:sectPr></w:pPr><w:r><w:t>Previous content</w:t></w:r></w:p><w:p/><w:p w14:paraId="ABC123"><w:r><w:t>References</w:t></w:r></w:p>`
		doc := `<w:document><w:body>` + body + `<w:sectPr><w:type w:val="` + kind + `"/></w:sectPr></w:body></w:document>`
		profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {PageBreakBefore: true}}}
		assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "references_title", Text: "References", Index: 2, Trusted: true, Confidence: 1}}
		got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
		wantAdded := kind == "continuous" || kind == "nextColumn"
		if added := strings.Contains(got, "<w:pageBreakBefore"); added != wantAdded {
			t.Errorf("applyRoleFormatPlanToDocumentXML(%s) adds page break=%v, want %v", kind, added, wantAdded)
		}
	}
}
