package ooxmlpatch

import (
	"encoding/xml"
	"io"
	"strings"
)

const wordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const wordFragmentPrefix = `<root xmlns:w="` + wordNamespace + `" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">`

// Locate a direct child without matching the same property in character
// defaults or revision history. Byte offsets preserve all unrelated XML.
func directPropertyRange(body, name string) (start, end int, valid bool) {
	prefix := wordFragmentPrefix
	d := xml.NewDecoder(strings.NewReader(prefix + body + `</root>`))
	depth, found := 0, -1
	start, end = -1, -1
	local := strings.TrimPrefix(name, "w:")
	for {
		offset := int(d.InputOffset()) - len(prefix)
		token, err := d.Token()
		if err == io.EOF {
			return start, end, true
		}
		if err != nil {
			return -1, -1, false
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 1 && !canonicalWordElement(body, offset, value) {
				return -1, -1, false
			}
			if depth == 2 && value.Name.Space == wordNamespace && value.Name.Local == local {
				if start >= 0 {
					return -1, -1, false
				}
				found = offset
			}
		case xml.EndElement:
			if depth == 2 && found >= 0 {
				start, end = found, int(d.InputOffset())-len(prefix)
				found = -1
			}
			depth--
		}
	}
}

// The byte-preserving writers use the conventional w prefix. Unsupported
// namespace aliases are left for review instead of emitting mismatched tags
// or duplicate attributes with the same expanded name.
func canonicalWordElement(fragment string, offset int, element xml.StartElement) bool {
	if (element.Name.Space == "" || unresolvedNamespace(element.Name.Space)) && wordPropertyName(element.Name.Local) {
		return false
	}
	if element.Name.Space == wordNamespace && (offset < 0 || !strings.HasPrefix(fragment[offset:], "<w:"+element.Name.Local)) {
		return false
	}
	for _, attr := range element.Attr {
		if attr.Name.Space == "xmlns" && ((attr.Name.Local == "w" && attr.Value != wordNamespace) || (attr.Name.Local != "w" && attr.Value == wordNamespace)) {
			return false
		}
		if element.Name.Space == wordNamespace && unresolvedNamespace(attr.Name.Space) && wordPropertyAttribute(attr.Name.Local) {
			return false
		}
	}
	return true
}

// Extracted paragraphs can omit namespace declarations inherited from the
// document root. A bare prefix in encoding/xml's namespace slot is unresolved;
// it may alias Word itself, so do not add a second property/attribute beside it.
func unresolvedNamespace(namespace string) bool {
	return namespace != "" && namespace != "xmlns" && !strings.Contains(namespace, ":")
}

func wordPropertyName(local string) bool {
	switch local {
	case "pPr", "rPr", "spacing", "ind", "jc", "pStyle", "outlineLvl", "rFonts", "sz", "szCs", "b", "bCs", "i", "iCs", "color", "vertAlign", "keepLines", "keepNext", "pageBreakBefore", "widowControl", "snapToGrid", "adjustRightInd":
		return true
	}
	return false
}

func wordPropertyAttribute(local string) bool {
	switch local {
	case "val", "line", "lineRule", "before", "after", "beforeLines", "afterLines", "beforeAutospacing", "afterAutospacing", "left", "right", "start", "end", "leftChars", "rightChars", "startChars", "endChars", "firstLine", "firstLineChars", "hanging", "hangingChars", "ascii", "hAnsi", "cs", "eastAsia", "asciiTheme", "hAnsiTheme", "cstheme", "eastAsiaTheme", "hint":
		return true
	}
	return false
}

func validWordContainer(fragment, local string) bool {
	prefix := wordFragmentPrefix
	d := xml.NewDecoder(strings.NewReader(prefix + fragment + `</root>`))
	depth, roots := 0, 0
	for {
		offset := int(d.InputOffset()) - len(prefix)
		token, err := d.Token()
		if err == io.EOF {
			return roots == 1
		}
		if err != nil {
			return false
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 1 && !canonicalWordElement(fragment, offset, value) {
				return false
			}
			if depth == 2 {
				roots++
				if value.Name.Space != wordNamespace || value.Name.Local != local {
					return false
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 1 && strings.TrimSpace(string(value)) != "" {
				return false
			}
		}
	}
}
