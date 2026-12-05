package ooxmlpatch

import (
	"encoding/xml"
	"strings"
)

// ParagraphPageBreakBefore reads the direct on/off property, including explicit
// false values. Merely finding the element is not evidence of pagination.
func ParagraphPageBreakBefore(paragraph string) bool {
	decoder := xml.NewDecoder(strings.NewReader(paragraphPropertiesElement.FindString(paragraph)))
	depth := 0
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch element := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 && element.Name.Local == "pageBreakBefore" {
				for _, attr := range element.Attr {
					if attr.Name.Local == "val" {
						switch strings.ToLower(attr.Value) {
						case "0", "false", "off":
							return false
						}
					}
				}
				return true
			}
		case xml.EndElement:
			depth--
		}
	}
}
