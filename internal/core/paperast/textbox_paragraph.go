package paperast

import (
	"encoding/xml"
	"strings"
)

// The regex stops at the first text-box paragraph end. Recover the outer
// paragraph's full span so trailing body text is not lost. Nested matches keep
// their indices and are excluded by the existing text-box ownership check.
func completeTextboxParagraphs(document string, matches [][]int) [][]int {
	for _, match := range matches {
		raw := document[match[0]:match[1]]
		if !strings.HasPrefix(raw, "<w:p") || !strings.Contains(raw, "<w:txbxContent") {
			continue
		}
		decoder := xml.NewDecoder(strings.NewReader(document[match[0]:]))
		depth := 0
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			switch token.(type) {
			case xml.StartElement:
				depth++
			case xml.EndElement:
				depth--
			}
			if depth == 0 {
				match[1] = match[0] + int(decoder.InputOffset())
				break
			}
		}
	}
	return matches
}
