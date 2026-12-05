package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRolePlanReusesSectionBoundaryAcrossBlankBookmarkParagraphs(t *testing.T) {
	const previous = `<w:sectPr><w:headerReference w:type="default" r:id="previousHeader"/><w:footerReference w:type="default" r:id="romanFooter"/><w:type w:val="oddPage"/><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr>`
	const current = `<w:sectPr><w:headerReference w:type="default" r:id="currentHeader"/><w:type w:val="nextPage"/><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr>`
	const padding = `<w:p w14:paraId="BEEF0001"><w:pPr><w:tabs><w:tab w:val="left" w:pos="720"/></w:tabs></w:pPr><w:bookmarkStart w:id="7" w:name="target"/></w:p><w:p><w:r><w:rPr><w:i/></w:rPr><w:t xml:space="preserve"> </w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, `<w:p><w:pPr>`+previous+`</w:pPr></w:p>`+padding+`<w:p w14:paraId="ABCD1234"><w:r><w:t>参考文献</w:t></w:r><w:bookmarkEnd w:id="7"/></w:p>`+current)
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {SectionBreak: true, SectionBreakType: "nextPage", PageBreakBefore: true}}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "references_title", Text: "参考文献", Index: 3, Trusted: true, Confidence: 1}}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if count := strings.Count(got, "<w:sectPr"); count != 2 {
		t.Errorf("ApplyRoleFormatPlan(existing boundary with padding) sections = %d, want original 2: %s", count, got)
	}
	for _, preserved := range []string{previous, current, padding, `<w:bookmarkEnd w:id="7"/>`} {
		if !strings.Contains(got, preserved) {
			t.Errorf("ApplyRoleFormatPlan(existing boundary with padding) lost original %s: %s", preserved, got)
		}
	}
	if strings.Contains(got, "<w:pageBreakBefore") {
		t.Errorf("ApplyRoleFormatPlan(existing boundary with padding) added duplicate paragraph pagination: %s", got)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(existing boundary with padding) = %v, %v, want no issues", issues, err)
	}
	if count, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 0 {
		t.Errorf("CheckRoleFormatPlan(existing boundary with padding) = %d, %v, want 0, nil", count, err)
	}
}

func TestRolePlanStillAddsMissingSectionBoundaryWithBlankPadding(t *testing.T) {
	const tail = `<w:sectPr><w:headerReference w:type="default" r:id="bodyHeader"/><w:pgNumType w:fmt="decimal"/><w:cols w:num="2"/></w:sectPr>`
	path := writeCQRWSTDocx(t, `<w:p><w:r><w:t>Previous content</w:t></w:r></w:p><w:p><w:bookmarkStart w:id="7" w:name="target"/></w:p><w:p w14:paraId="ABCD1234"><w:r><w:t>参考文献</w:t></w:r><w:bookmarkEnd w:id="7"/></w:p>`+tail)
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {SectionBreak: true, SectionBreakType: "nextPage", PageBreakBefore: true}}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "references_title", Text: "参考文献", Index: 2, Trusted: true, Confidence: 1}}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if count := strings.Count(got, "<w:sectPr"); count != 2 || !strings.Contains(got, tail) {
		t.Errorf("ApplyRoleFormatPlan(missing boundary with padding) sections = %d, want a new boundary and original running layout: %s", count, got)
	}
	if strings.Contains(got, "<w:pageBreakBefore") {
		t.Errorf("ApplyRoleFormatPlan(missing boundary with padding) added pagination after the new section: %s", got)
	}
}

func TestRolePlanUpgradesCurrentSectionTypeWithoutDuplicatingBoundary(t *testing.T) {
	const previous = `<w:sectPr><w:headerReference w:type="default" r:id="previousHeader"/><w:type w:val="continuous"/><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr>`
	const tail = `<w:sectPr><w:headerReference w:type="default" r:id="targetHeader"/><w:footerReference w:type="default" r:id="targetFooter"/><w:type w:val="continuous"/><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr>`
	for _, kind := range []string{"nextPage", "oddPage", "evenPage"} {
		t.Run(kind, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p><w:pPr>`+previous+`</w:pPr></w:p><w:p><w:bookmarkStart w:id="7" w:name="target"/></w:p><w:p w14:paraId="ABCD1234"><w:r><w:t>参考文献</w:t></w:r><w:bookmarkEnd w:id="7"/></w:p>`+tail)
			profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {SectionBreak: true, SectionBreakType: kind, PageBreakBefore: true}}}
			roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "references_title", Text: "参考文献", Index: 2, Trusted: true, Confidence: 1}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
				t.Fatal(err)
			}
			got := readCQRWSTDocumentXML(t, path)
			wantTail := strings.Replace(tail, `w:val="continuous"`, `w:val="`+kind+`"`, 1)
			if count := strings.Count(got, "<w:sectPr"); count != 2 || !strings.Contains(got, previous) || !strings.Contains(got, wantTail) || strings.Contains(got, "<w:pageBreakBefore") {
				t.Errorf("ApplyRoleFormatPlan(current continuous -> %s) = %s, want existing two scopes and preserved running references/numbering", kind, got)
			}
			if count, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 0 {
				t.Errorf("CheckRoleFormatPlan(current continuous -> %s) = %d, %v, want 0, nil", kind, count, err)
			}
		})
	}
}

func TestSectionBoundarySearchDoesNotCrossVisibleOrObjectParagraphs(t *testing.T) {
	const previous = `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`
	const tail = `<w:sectPr><w:type w:val="nextPage"/><w:pgNumType w:fmt="decimal"/></w:sectPr>`
	for _, barrier := range []string{
		`<w:p><w:r><w:t>Visible content</w:t></w:r></w:p>`,
		`<w:p><w:r><w:drawing/></w:r></w:p>`,
		`<w:p><w:r><w:pict/></w:r></w:p>`,
		`<w:p><w:r><w:object/></w:r></w:p>`,
		`<w:p><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath></w:p>`,
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText>REF x</w:instrText><w:fldChar w:fldCharType="end"/></w:r></w:p>`,
		`<w:p><w:r><w:tab/></w:r></w:p>`,
		`<w:p><w:r><w:br/></w:r></w:p>`,
	} {
		path := writeCQRWSTDocx(t, previous+barrier+`<w:p><w:bookmarkStart w:id="7" w:name="target"/></w:p><w:p w14:paraId="ABCD1234"><w:r><w:t>参考文献</w:t></w:r><w:bookmarkEnd w:id="7"/></w:p>`+tail)
		profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"references_title": {SectionBreak: true, SectionBreakType: "nextPage", PageBreakBefore: true}}}
		roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "references_title", Text: "参考文献", Index: 3, Trusted: true, Confidence: 1}}
		if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
			t.Fatal(err)
		}
		got := readCQRWSTDocumentXML(t, path)
		if count := strings.Count(got, "<w:sectPr"); count != 3 || !strings.Contains(got, previous) {
			t.Errorf("ApplyRoleFormatPlan(barrier %s) sections = %d, want separate new boundary after the barrier: %s", barrier, count, got)
		}
	}
	for _, barrier := range []string{`<w:tbl><w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`, `<w:p><w:bookmarkStart w:id="7"><w:drawing/></w:bookmarkStart></w:p>`} {
		if ooxmlpatch.IsSectionBoundaryPadding(barrier) {
			t.Errorf("ooxmlpatch.IsSectionBoundaryPadding(%s) = true, want false for table/non-leaf marker", barrier)
		}
	}
}

func TestHeadingBlankFormattingDoesNotDeleteBoundaryBookmarks(t *testing.T) {
	const previous = `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`
	const markerBefore = `<w:p><w:bookmarkStart w:id="7" w:name="chapter"/></w:p>`
	const markerAfter = `<w:p><w:bookmarkEnd w:id="7"/></w:p>`
	path := writeCQRWSTDocx(t, previous+markerBefore+`<w:p w14:paraId="ABCD1234"><w:r><w:t>1 Introduction</w:t></w:r></w:p>`+markerAfter+`<w:p><w:r><w:t>Chapter body.</w:t></w:r></w:p><w:sectPr><w:type w:val="nextPage"/></w:sectPr>`)
	blank := &templateprofile.StyleRule{Line: "400", LineRule: "exact"}
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"body_start": {SectionBreak: true, SectionBreakType: "nextPage", PageBreakBefore: true}}, HeadingBlankBefore: blank, HeadingBlankAfter: blank}
	roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "heading_1", Text: "1 Introduction", Index: 2, Trusted: true, Confidence: 1}}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, markerBefore) || !strings.Contains(got, markerAfter) || strings.Count(got, "<w:sectPr") != 2 {
		t.Errorf("ApplyRoleFormatPlan(heading blank rules) = %s, want original bookmark paragraphs and section count", got)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(heading blank rules) = %v, %v, want no issues", issues, err)
	}
	if count, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 0 {
		t.Errorf("CheckRoleFormatPlan(heading blank rules) = %d, %v, want 0, nil", count, err)
	}
}
