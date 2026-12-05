package templateprofile

import (
	"regexp"
	"strings"
)

func hasBlankLineAnnotation(raw string) bool {
	for _, box := range textBoxContentPattern.FindAllString(raw, -1) {
		if strings.TrimSpace(extractText(box)) == "空一行" {
			return true
		}
	}
	return false
}

var protectedBlankContent = regexp.MustCompile(`<(?:[^ \t\r\n<>/:]+:)?(?:sectPr|br|cr|pageBreakBefore|lastRenderedPageBreak|object|fldChar|fldSimple|instrText|tab|ptab|sym|noBreakHyphen|softHyphen|blip|oMath|oMathPara|hyperlink|bookmarkStart|bookmarkEnd|commentRangeStart|commentRangeEnd|commentReference|footnoteReference|endnoteReference|footnoteRef|endnoteRef|permStart|permEnd|moveFromRangeStart|moveFromRangeEnd|moveToRangeStart|moveToRangeEnd|ins|del|delText)(?:[ \t\r\n/>])`)
var blankDrawingContent = regexp.MustCompile(`<(?:[^ \t\r\n<>/:]+:)?(?:drawing|pict)(?:[ \t\r\n/>])`)

// isPureBlankParagraph excludes layout hosts and content-bearing objects even
// when they contain no w:t text. A table cell is never body-line spacing.
func isPureBlankParagraph(p paragraph) bool {
	if p.InTable || strings.TrimSpace(p.Text) != "" || protectedBlankContent.MatchString(p.XML) || strings.Contains(p.XML, `r:id=`) {
		return false
	}
	return p.BlankLineAnnotation || !blankDrawingContent.MatchString(p.XML)
}

// headingBlankStyle reads an adjacent blank without copying template drawings,
// bookmarks or relationships. Its properties are used to write a real paragraph.
func headingBlankStyle(paras []paragraph, index int, definitions styleDefinitionSet, numbering *NumberingProfile) *StyleRule {
	if index < 0 || index >= len(paras) {
		return nil
	}
	p := paras[index]
	if !isPureBlankParagraph(p) {
		return nil
	}
	style := extractEffectiveParagraphStyle("heading_blank", p.XML, definitions, numbering)
	style = recordStyleSource(style, index, p)
	return &style
}
