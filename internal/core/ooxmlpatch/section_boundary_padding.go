package ooxmlpatch

import (
	"encoding/xml"
	"io"
	"strings"
)

// IsSectionBoundaryPadding permits a read-only search through empty paragraphs
// and zero-width markers. It must not be used to delete heading padding.
func IsSectionBoundaryPadding(raw string) bool {
	if !strings.HasPrefix(raw, "<w:p") || sectionPropertiesElement.MatchString(raw) {
		return false
	}
	decoder := xml.NewDecoder(strings.NewReader(raw))
	var stack []string
	seen := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return seen && len(stack) == 0
		}
		if err != nil {
			return false
		}
		switch token := token.(type) {
		case xml.StartElement:
			if token.Name.Space != "w" && token.Name.Space != "http://schemas.openxmlformats.org/wordprocessingml/2006/main" {
				return false
			}
			name := token.Name.Local
			if len(stack) == 0 {
				if seen || name != "p" {
					return false
				}
				seen = true
				stack = append(stack, name)
				continue
			}
			parent := stack[len(stack)-1]
			if parent == "p" && name == "pPr" || parent == "r" && name == "rPr" {
				// Paragraph/run properties cannot render body content.
				if err := decoder.Skip(); err != nil {
					return false
				}
				continue
			}
			if parent == "p" {
				switch name {
				case "bookmarkStart", "bookmarkEnd", "commentRangeStart", "commentRangeEnd", "proofErr":
					// Only leaf markers are safe to look past, not their content.
					for {
						child, err := decoder.Token()
						if err != nil {
							return false
						}
						if _, end := child.(xml.EndElement); end {
							break
						}
						if text, ok := child.(xml.CharData); !ok || strings.TrimSpace(string(text)) != "" {
							return false
						}
					}
					continue
				}
			}
			if parent != "p" || name != "r" {
				if parent != "r" || name != "t" {
					return false
				}
			}
			stack = append(stack, name)
		case xml.EndElement:
			if len(stack) == 0 {
				return false
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if strings.TrimSpace(string(token)) != "" {
				return false
			}
		default:
			return false
		}
	}
}
