package paperast

import (
	"encoding/xml"
	"io"
	"strings"
	"unicode"
)

// Inline math does not define its host paragraph's layout. Require independent
// prose and body context before assigning the ordinary body role.
func classifyMathParagraph(raw string, inBody bool) (string, string) {
	const mathNS = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	decoder := xml.NewDecoder(strings.NewReader(`<root xmlns:w="` + wordNS + `" xmlns:m="` + mathNS + `">` + raw + `</root>`))
	mathDepth := 0
	display, inline, inText, unsafe := false, false, false, false
	var ordinary strings.Builder
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "unknown", "conflict:malformed_math_paragraph"
		}
		switch element := token.(type) {
		case xml.StartElement:
			if mathDepth > 0 {
				mathDepth++
				continue
			}
			if element.Name.Space == mathNS || element.Name.Space == "http://purl.oclc.org/ooxml/officeDocument/math" {
				if element.Name.Local == "oMathPara" || element.Name.Local == "oMath" {
					display = display || element.Name.Local == "oMathPara"
					inline = true
					mathDepth = 1
					continue
				}
			}
			if element.Name.Space == wordNS || element.Name.Space == "http://purl.oclc.org/ooxml/wordprocessingml/main" {
				switch element.Name.Local {
				case "t":
					inText = true
				case "del", "ins", "moveFrom", "moveTo", "drawing", "object", "txbxContent":
					unsafe = true
				}
			}
		case xml.EndElement:
			if mathDepth > 0 {
				mathDepth--
			} else if element.Name.Local == "t" {
				inText = false
			}
		case xml.CharData:
			if mathDepth == 0 && inText {
				ordinary.Write(element)
			}
		}
	}
	if display || inline && strings.TrimSpace(ordinary.String()) == "" {
		return "formula", "ooxml:omml_formula"
	}
	if !inline {
		return "", ""
	}
	if inBody && !unsafe && inlineMathBodyProse(ordinary.String()) {
		return "body_paragraph", "ooxml:inline_math_body_prose"
	}
	return "unknown", "review:inline_math_paragraph"
}

func inlineMathBodyProse(text string) bool {
	compact := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, text)
	if len([]rune(compact)) < 12 {
		return false
	}
	if hasHan(text) && strings.ContainsAny(text, "。！？；;，,：:") {
		return true
	}
	return len(strings.Fields(text)) >= 4 && strings.ContainsAny(text, ".!?;:")
}
