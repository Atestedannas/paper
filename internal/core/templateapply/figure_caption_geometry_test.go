package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestSingleFigureFlowWidthProtectsExtentAndNeighborGeometry(t *testing.T) {
	for _, tc := range []struct {
		name, image, pageWidth, sectionExtra, styles string
		wantInline, clearFirst, clearHanging         bool
	}{
		{name: "fits retains first line", image: singleFigureImage, pageWidth: "12240", wantInline: true},
		{name: "only first line overflows", image: singleFigureImage, pageWidth: "10735", wantInline: true, clearFirst: true},
		{name: "only hanging crosses left boundary", image: strings.Replace(singleFigureImage, `w:firstLine="420"`, `w:hanging="420"`, 1), pageWidth: "12240", wantInline: true, clearHanging: true},
		{name: "retains valid left right", image: strings.Replace(singleFigureImage, `w:firstLine="420"`, `w:firstLine="420" w:left="100" w:right="200"`, 1), pageWidth: "12240", wantInline: true},
		{name: "right indent leaves insufficient width", image: strings.Replace(singleFigureImage, `w:firstLine="420"`, `w:firstLine="420" w:right="2000"`, 1), pageWidth: "12240"},
		{name: "picture itself exceeds page", image: singleFigureImage, pageWidth: "10000"},
		{name: "unknown section width", image: singleFigureImage, pageWidth: "invalid"},
		{name: "multiple columns", image: singleFigureImage, pageWidth: "12240", sectionExtra: `<w:cols w:num="2"/>`},
		{name: "vertical writing", image: singleFigureImage, pageWidth: "12240", sectionExtra: `<w:textDirection w:val="tbRl"/>`},
		{name: "character indent lacks font metrics", image: strings.Replace(singleFigureImage, `w:firstLine="420"`, `w:firstLine="420" w:firstLineChars="200"`, 1), pageWidth: "10735"},
		{name: "missing inherited style", image: strings.Replace(singleFigureImage, `<w:pPr>`, `<w:pPr><w:pStyle w:val="Missing"/>`, 1), pageWidth: "10735"},
		{name: "resolved inherited first line", image: strings.Replace(singleFigureImage, `<w:ind w:firstLine="420"/>`, `<w:pStyle w:val="Picture"/>`, 1), pageWidth: "10735", styles: `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Picture"><w:name w:val="Picture"/><w:pPr><w:ind w:firstLine="420"/></w:pPr></w:style></w:styles>`, wantInline: true, clearFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			neighbor := `<w:p w14:paraId="ABC120"><w:pPr><w:ind w:firstLine="420"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t>相邻正文和行距保持不变。</w:t></w:r></w:p>`
			doc := singleFigureDocument(neighbor + singleFigureCaption + tc.image + neighbor)
			doc = strings.Replace(doc, `w:w="12240"`, `w:w="`+tc.pageWidth+`"`, 1)
			doc = strings.Replace(doc, `</w:sectPr>`, tc.sectionExtra+`</w:sectPr>`, 1)
			parts := map[string]string{"word/document.xml": doc}
			if tc.styles != "" {
				parts["word/styles.xml"] = tc.styles
			}
			path := writeCQRWSTDocxWithEntries(t, "", parts)
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}, Styles: map[string]templateprofile.StyleRule{"figure_caption": {Alignment: "center"}}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true, Index: 1}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
				t.Fatalf("ApplyRoleFormatPlan(%s) error = %v, want nil", tc.name, err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if inline := strings.Contains(got, `<wp:inline`); inline != tc.wantInline {
				t.Errorf("ApplyRoleFormatPlan(%s) inline = %t, want %t", tc.name, inline, tc.wantInline)
			}
			if strings.Count(got, neighbor) != 2 || !strings.Contains(got, singleFigureGraphic) || !strings.Contains(got, `<wp:extent cx="5290820" cy="1744980"/>`) {
				t.Errorf("ApplyRoleFormatPlan(%s) changed adjacent prose, graphic or extent, want original XML", tc.name)
			}
			_, nodes, err := readSplitMathElements(got)
			if err != nil {
				t.Fatalf("readSplitMathElements(%s) error = %v, want valid XML", tc.name, err)
			}
			for _, p := range nodes {
				if p.attr("http://schemas.microsoft.com/office/word/2010/wordml", "paraId") != "ABC124" {
					continue
				}
				image := got[p.start:p.end]
				if tc.clearFirst && (!strings.Contains(image, `w:firstLine="0"`) || !strings.Contains(image, `w:firstLineChars="0"`)) {
					t.Errorf("ApplyRoleFormatPlan(%s) picture first-line indent not cleared after proven overflow", tc.name)
				}
				if tc.clearHanging && (!strings.Contains(image, `w:hanging="0"`) || !strings.Contains(image, `w:hangingChars="0"`)) {
					t.Errorf("ApplyRoleFormatPlan(%s) picture hanging indent not cleared after proven overflow", tc.name)
				}
				if tc.name == "retains valid left right" && (!strings.Contains(image, `w:left="100"`) || !strings.Contains(image, `w:right="200"`)) {
					t.Errorf("ApplyRoleFormatPlan(%s) changed left/right indent, want retained", tc.name)
				}
				if tc.name == "fits retains first line" && !strings.Contains(image, `w:firstLine="420"`) {
					t.Errorf("ApplyRoleFormatPlan(%s) cleared a fitting first line, want 420 retained", tc.name)
				}
			}
		})
	}
}
