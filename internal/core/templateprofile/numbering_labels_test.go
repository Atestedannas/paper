package templateprofile

import (
	"fmt"
	"strings"
	"testing"
)

const labelStyles = `<w:styles><w:style w:styleId="Chapter"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="22"/></w:numPr></w:pPr></w:style><w:style w:styleId="Section"><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="22"/></w:numPr></w:pPr></w:style></w:styles>`
const labelDefinitions = `<w:numbering><w:abstractNum w:abstractNumId="9"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/></w:lvl><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1.%2"/></w:lvl></w:abstractNum><w:num w:numId="22"><w:abstractNumId w:val="9"/></w:num></w:numbering>`

func labelParagraph(style string) string {
	return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/></w:pPr><w:r><w:t>Title</w:t></w:r></w:p>`
}

func TestNumberingLabelsFollowSourceCounters(t *testing.T) {
	for _, tc := range []struct {
		name, definitions string
		want              []string
	}{
		{"default restart", labelDefinitions, []string{"1", "1.1", "1.2", "2", "2.1"}},
		{"never restart", strings.Replace(labelDefinitions, `<w:lvlText w:val="%1.%2"/>`, `<w:lvlText w:val="%1.%2"/><w:lvlRestart w:val="0"/>`, 1), []string{"1", "1.1", "1.2", "2", "2.3"}},
		{"instance start", strings.Replace(labelDefinitions, `</w:num>`, `<w:lvlOverride w:ilvl="0"><w:startOverride w:val="3"/></w:lvlOverride><w:lvlOverride w:ilvl="1"><w:startOverride w:val="7"/></w:lvlOverride></w:num>`, 1), []string{"3", "3.7", "3.8", "4", "4.7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xml := labelParagraph("Chapter") + labelParagraph("Section") + labelParagraph("Section") + labelParagraph("Chapter") + labelParagraph("Section")
			got := ResolveNumberingLabels(xml, labelStyles, tc.definitions)
			for i, want := range tc.want {
				if got[i].State != "resolved" || got[i].Value != want {
					t.Errorf("ResolveNumberingLabels(%s)[%d]=%+v, want %s", tc.name, i, got[i], want)
				}
			}
		})
	}
}

func TestNumberingLabelsCountTableParagraphsButKeepBodyIndices(t *testing.T) {
	xml := labelParagraph("Chapter") + `<w:tbl><w:tr><w:tc>` + labelParagraph("Section") + `</w:tc></w:tr></w:tbl>` + labelParagraph("Section")
	got := ResolveNumberingLabels(xml, labelStyles, labelDefinitions)
	if got[2].Value != "1.2" || len(got) != 2 {
		t.Errorf("ResolveNumberingLabels(table)=%v, want two body targets with final 1.2", got)
	}
}

func TestNumberingLabelsRequireInitializedParentAndSupportedFormat(t *testing.T) {
	for _, tc := range []struct{ name, body, definitions string }{
		{"missing parent", labelParagraph("Section"), labelDefinitions},
		{"unsupported format", labelParagraph("Chapter"), strings.ReplaceAll(labelDefinitions, `w:val="decimal"`, `w:val="upperRoman"`)},
		{"invalid override", labelParagraph("Chapter"), strings.Replace(labelDefinitions, `</w:num>`, `<w:lvlOverride w:ilvl="0"><w:startOverride w:val="bad"/></w:lvlOverride></w:num>`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveNumberingLabels(tc.body, labelStyles, tc.definitions)
			if got[0].State != "unresolved" || got[0].Value != "" {
				t.Errorf("ResolveNumberingLabels(%s)=%v, want unresolved without guessed value", tc.name, got)
			}
		})
	}
}

func TestNumberingLabelsKeepInstancesIndependentAndHonorCancellation(t *testing.T) {
	definitions := strings.Replace(labelDefinitions, `</w:numbering>`, `<w:num w:numId="23"><w:abstractNumId w:val="9"/></w:num></w:numbering>`, 1)
	paragraph := func(id int) string {
		return fmt.Sprintf(`<w:p><w:pPr><w:pStyle w:val="Chapter"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="%d"/></w:numPr></w:pPr><w:r><w:t>Title</w:t></w:r></w:p>`, id)
	}
	got := ResolveNumberingLabels(paragraph(22)+paragraph(23)+paragraph(0)+paragraph(22), labelStyles, definitions)
	if len(got) != 3 || got[0].Value != "1" || got[1].Value != "1" || got[3].Value != "2" {
		t.Errorf("ResolveNumberingLabels(independent instances)=%v, want 1/1/absent/2", got)
	}
}

func TestNumberingLabelsExcludeTextboxStoryWithoutShiftingBodyIndices(t *testing.T) {
	xml := labelParagraph("Chapter") + `<w:p><w:r><w:drawing><w:txbxContent>` + labelParagraph("Chapter") + labelParagraph("Chapter") + `</w:txbxContent></w:drawing></w:r></w:p>` + labelParagraph("Chapter")
	got := ResolveNumberingLabels(xml, labelStyles, labelDefinitions)
	if len(got) != 2 || got[0].Value != "1" || got[3].Value != "2" {
		t.Errorf("ResolveNumberingLabels(textboxes)=%v, want body labels 1/2 at original indices 0/3", got)
	}
}

func TestNumberingLabelsDoNotCountSectionBreakOnlyHeadingMarks(t *testing.T) {
	section := `<w:p><w:pPr><w:pStyle w:val="Chapter"/><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr></w:p>`
	got := ResolveNumberingLabels(section+labelParagraph("Chapter")+labelParagraph("Section")+section+labelParagraph("Chapter")+labelParagraph("Section"), labelStyles, labelDefinitions)
	if len(got) != 4 || got[1].Value != "1" || got[2].Value != "1.1" || got[4].Value != "2" || got[5].Value != "2.1" {
		t.Errorf("ResolveNumberingLabels(section marks)=%v, want section breaks excluded and chapter restart preserved", got)
	}
}

func TestNumberingLabelsDoNotGuessAcrossMissingStylesOrRevisions(t *testing.T) {
	for _, body := range []string{
		labelParagraph("MissingStyle") + labelParagraph("Chapter"),
		`<w:ins>` + labelParagraph("Chapter") + `</w:ins>` + labelParagraph("Chapter"),
	} {
		for _, label := range ResolveNumberingLabels(body, labelStyles, labelDefinitions) {
			if label.State != "unresolved" || label.Value != "" {
				t.Errorf("ResolveNumberingLabels(ambiguous source)=%+v, want unresolved", label)
			}
		}
	}
}
