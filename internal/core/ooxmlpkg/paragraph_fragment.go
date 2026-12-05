package ooxmlpkg

import (
	"encoding/xml"
	"io"
	"strings"
)

const legacyParagraphPrefix = `<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">`

// LegacyParagraphTargetRange preserves the shared regex/index contract while
// isolating the actual paragraph behind a prefix of self-closing empty w:p.
// shortcut: the shared regex extractor still groups those siblings; replace this
// adapter only when AST, effective-style and writer extraction migrate together.
// The legacy OfficePath remains approximate and is not a write authority.
func LegacyParagraphTargetRange(fragment string) (int, int, bool) {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	decoder := xml.NewDecoder(strings.NewReader(legacyParagraphPrefix + fragment + `</root>`))
	type rootRange struct {
		start, end  int
		selfClosing bool
	}
	var roots []rootRange
	depth := 0
	for {
		offset := int(decoder.InputOffset()) - len(legacyParagraphPrefix)
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, false
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 {
				if value.Name.Space != wordNS || value.Name.Local != "p" || !strings.HasPrefix(fragment[offset:], "<w:p") {
					return 0, 0, false
				}
				openingEnd := int(decoder.InputOffset()) - len(legacyParagraphPrefix)
				roots = append(roots, rootRange{start: offset, selfClosing: strings.HasSuffix(fragment[offset:openingEnd], "/>")})
			}
		case xml.EndElement:
			if depth == 2 {
				roots[len(roots)-1].end = int(decoder.InputOffset()) - len(legacyParagraphPrefix)
			}
			depth--
		case xml.CharData:
			if depth == 1 && strings.TrimSpace(string(value)) != "" {
				return 0, 0, false
			}
		}
	}
	if len(roots) == 0 {
		return 0, 0, false
	}
	for _, root := range roots[:len(roots)-1] {
		if !root.selfClosing {
			return 0, 0, false
		}
	}
	target := roots[len(roots)-1]
	if len(roots) > 1 && target.selfClosing {
		return 0, 0, false
	}
	return target.start, target.end, true
}

// ParagraphParaID reads only the actual target paragraph's opening attributes.
// Empty-prefix siblings and descendant paragraphs never supply its identity.
func ParagraphParaID(fragment string) string {
	start, end, valid := LegacyParagraphTargetRange(fragment)
	if !valid {
		return ""
	}
	decoder := xml.NewDecoder(strings.NewReader(legacyParagraphPrefix + fragment[start:end] + `</root>`))
	if _, err := decoder.Token(); err != nil {
		return ""
	}
	token, err := decoder.Token()
	if err != nil {
		return ""
	}
	paragraph, ok := token.(xml.StartElement)
	if !ok {
		return ""
	}
	id := ""
	for _, attr := range paragraph.Attr {
		if attr.Name.Local != "paraId" || (attr.Name.Space != "http://schemas.microsoft.com/office/word/2010/wordml" && attr.Name.Space != "http://schemas.openxmlformats.org/wordprocessingml/2006/main") {
			continue
		}
		if id != "" || attr.Value == "" {
			return ""
		}
		for _, c := range attr.Value {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return ""
			}
		}
		id = attr.Value
	}
	return id
}
