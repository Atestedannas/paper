package templateprofile

import (
	"html"
	"strings"
)

// The first content run may be Chinese while a later run supplies the only
// actual Latin glyphs. Sample the complete suffix through the normal cascade.
func extractTrailingContentEffectiveStyle(label, raw string, definitions styleDefinitionSet, numbering *NumberingProfile) (StyleRule, bool) {
	runs := runElementPattern.FindAllString(raw, -1)
	var text strings.Builder
	for _, run := range runs {
		text.WriteString(extractText(run))
	}
	boundary := frontmatterContentOffset(text.String(), label)
	if boundary < 0 {
		return StyleRule{}, false
	}
	offset := 0
	content := runElementPattern.ReplaceAllStringFunc(raw, func(run string) string {
		text := extractText(run)
		start := offset
		offset += len(text)
		if offset <= boundary {
			return ""
		}
		if start >= boundary {
			return run
		}
		tail, first := text[boundary-start:], true
		return textPattern.ReplaceAllStringFunc(run, func(string) string {
			if !first {
				return ""
			}
			first = false
			return `<w:t xml:space="preserve">` + html.EscapeString(tail) + `</w:t>`
		})
	})
	style := resolveEffectiveFormatting(StyleRule{Label: label}, content, definitions, numbering)
	style.Bold, style.BoldSet, style.BoldEvidence = resolveParagraphBold(content, definitions)
	style.Italic, style.ItalicSet, style.ItalicEvidence = resolveParagraphEmphasis(content, definitions, true)
	return style, true
}
