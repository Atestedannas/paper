package templateapply

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNumberedBilingualChapterIsOneFlowGroup(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="AAAA0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>5 总结与展望</w:t></w:r></w:p>`+
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>5 Summary and Prospect</w:t></w:r></w:p>`)
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(numbered bilingual chapter) error = %v, want nil", err)
	}
	assignments := roleclassify.Freeze(snapshot.Nodes)
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{
		"heading_1": {PageBreakBefore: true, DetectedFrom: "explicit_requirement: 每一章应另起页"},
	}}
	plan := BuildRoleFormatPlan(profile, assignments)
	if group := assignments[0].ChapterGroup; group == nil || group.ID == "" || !slices.Equal(group.MemberNodeIDs, []string{"p:AAAA0001", "p:BBBB0001"}) || len(group.Evidence) < 3 || assignments[1].ChapterGroup == nil || assignments[1].ChapterGroup.ID != group.ID {
		t.Errorf("Freeze(numbered bilingual chapter).ChapterGroup = %+v, want two stable members and source evidence", group)
	}
	if plan[0].Flow == nil || !plan[0].Flow.KeepNext || !plan[0].Flow.PageBreakBefore {
		t.Errorf("BuildRoleFormatPlan(numbered bilingual chapter).first = %+v, want chapter page break and keep next title", plan[0].Flow)
	}
	if plan[1].Flow == nil || plan[1].Flow.PageBreakBefore || plan[1].Flow.ReviewRequired {
		t.Errorf("BuildRoleFormatPlan(numbered bilingual chapter).second = %+v, want same resolved chapter without another page break", plan[1].Flow)
	}
}

func TestChapterGroupSavedLayoutKeepsMembersAdjacent(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="AAAA0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>5 总结与展望</w:t></w:r></w:p>`+
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>5 Summary and Prospect</w:t></w:r></w:p>`+
		`<w:p><w:r><w:t>这是本章的正文内容。</w:t></w:r></w:p>`)
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(chapter group layout) error = %v, want nil", err)
	}
	assignments := roleclassify.Freeze(snapshot.Nodes)
	profile := &templateprofile.Profile{
		Styles:             map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "24"}},
		Sections:           map[string]templateprofile.SectionRule{"heading_1": {PageBreakBefore: true, DetectedFrom: "explicit_requirement: 每一章应另起页"}},
		HeadingBlankBefore: &templateprofile.StyleRule{Line: "400", LineRule: "exact"},
		HeadingBlankAfter:  &templateprofile.StyleRule{Line: "400", LineRule: "exact"},
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan(chapter group layout) error = %v, want nil", err)
	}
	final, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(saved chapter group layout) error = %v, want nil", err)
	}
	if final.Stats.BlankParagraphs != 2 {
		t.Errorf("ApplyRoleFormatPlan(chapter group layout).blankParagraphs = %d, want 2 around the whole group", final.Stats.BlankParagraphs)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved chapter group layout) = %v, %v, want no issues", issues, err)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Errorf("CheckRoleFormatPlan(saved chapter group layout) = %d, %v, want 0, nil", pending, err)
	}
}

func TestChapterGroupRequiresCorroboratingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
	}{
		{name: "scripts alone", first: "绪论", second: "Introduction"},
		{name: "different chapters", first: "1 绪论", second: "2 Methods"},
		{name: "same script", first: "1 Introduction", second: "1 Methods"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>`+tc.first+`</w:t></w:r></w:p><w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>`+tc.second+`</w:t></w:r></w:p>`)
			snapshot, err := paperast.Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			for _, assignment := range roleclassify.Freeze(snapshot.Nodes) {
				if assignment.ChapterGroup != nil {
					t.Errorf("Freeze(%s).ChapterGroup = %+v, want no inferred group", tc.name, assignment.ChapterGroup)
				}
			}
		})
	}
}

func TestChapterGroupUsesScopedTCNumbers(t *testing.T) {
	body := `<w:p w14:paraId="AAAA0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="cn"/><w:r><w:t>总结与展望</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TC "5 总结与展望" \f C \l 1 </w:instrText><w:fldChar w:fldCharType="end"/></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="2" w:name="en"/><w:r><w:t>Summary and Prospect</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TC "5 Summary and Prospect" \f E \l 1 </w:instrText><w:fldChar w:fldCharType="end"/></w:r><w:bookmarkEnd w:id="2"/></w:p>`
	path := writeCQRWSTDocx(t, body)
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(scoped TC chapter numbers) error = %v, want nil", err)
	}
	assignments := roleclassify.Freeze(snapshot.Nodes)
	if group := assignments[0].ChapterGroup; group == nil || !strings.Contains(strings.Join(group.Evidence, ";"), "ooxml:scoped_tc_chapter_number") {
		t.Errorf("Freeze(scoped TC chapter numbers).ChapterGroup = %+v, want source TC evidence", group)
	}
}

func TestChapterGroupUsesParallelNativeNumbering(t *testing.T) {
	body := `<w:p w14:paraId="AAAA0001"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>总结与展望</w:t></w:r></w:p>` +
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="2"/></w:numPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>Summary and Prospect</w:t></w:r></w:p>`
	numbering := `<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="5"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
	path := writeCQRWSTDocxWithEntries(t, body, map[string]string{"word/numbering.xml": numbering})
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(parallel native chapter numbering) error = %v, want nil", err)
	}
	assignments := roleclassify.Freeze(snapshot.Nodes)
	if len(assignments) != 2 {
		t.Fatalf("Freeze(parallel native chapter numbering).assignments = %v, want two headings", assignments)
	}
	if group := assignments[0].ChapterGroup; group == nil || !strings.Contains(strings.Join(group.Evidence, ";"), "ooxml:native_chapter_number") {
		t.Errorf("Freeze(parallel native chapter numbering).ChapterGroup = %+v, want native numbering evidence", group)
	}
	if assignments[0].Text != "总结与展望" || assignments[1].Text != "Summary and Prospect" {
		t.Errorf("Freeze(parallel native chapter numbering).text = %q / %q, want unchanged source labels", assignments[0].Text, assignments[1].Text)
	}
}

func TestLinkedChapterGroupRequiresResolvedSharedStyle(t *testing.T) {
	body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="chapter"><w:r><w:t>Summary and Prospect</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>53</w:t></w:r></w:hyperlink></w:p>` +
		`<w:p w14:paraId="AAAA0001"><w:pPr><w:pStyle w:val="Chapter"/><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter"/><w:r><w:t>总结与展望</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:pStyle w:val="Chapter"/><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>Summary and Prospect</w:t></w:r></w:p>`
	for _, tc := range []struct {
		name, styles string
		wantGroup    bool
	}{
		{name: "resolved style", styles: `<w:styles><w:style w:type="paragraph" w:styleId="Chapter"><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="TOC1"/></w:styles>`, wantGroup: true},
		{name: "missing style definition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCQRWSTDocxWithEntries(t, body, map[string]string{"word/styles.xml": tc.styles})
			snapshot, err := paperast.Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s linked chapter) error = %v, want nil", tc.name, err)
			}
			assignments := roleclassify.Freeze(snapshot.Nodes)
			if got := assignments[2].ChapterGroup != nil; got != tc.wantGroup {
				t.Errorf("Freeze(%s linked chapter).hasGroup = %t, want %t", tc.name, got, tc.wantGroup)
			}
		})
	}
}

func TestChapterGroupRequiresUniqueSourceIDs(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="AAAA0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>5 总结与展望</w:t></w:r></w:p>`+
		`<w:p w14:paraId="AAAA0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>5 Summary and Prospect</w:t></w:r></w:p>`)
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(duplicate chapter source IDs) error = %v, want nil", err)
	}
	for _, assignment := range roleclassify.Freeze(snapshot.Nodes) {
		if assignment.ChapterGroup != nil {
			t.Errorf("Freeze(duplicate chapter source IDs).ChapterGroup = %+v, want no inferred group", assignment.ChapterGroup)
		}
	}
}
