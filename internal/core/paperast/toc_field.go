package paperast

import (
	"encoding/xml"
	"strings"
)

// tocFieldParagraphs follows complex field nesting across paragraphs. Style
// names and visible dot leaders are not required to identify a TOC result.
type tocFieldMatch struct {
	Evidence, Identifier string
	ID                   int
}

func tocFieldParagraphs(documentXML string, matches [][]int) map[int]tocFieldMatch {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	type field struct {
		instruction string
		result      bool
		paragraphs  map[int]bool
		id          int
	}
	var stack []*field
	result, outside := map[int]tocFieldMatch{}, map[int]bool{}
	fieldID := 0
	decoder := xml.NewDecoder(strings.NewReader(documentXML))
	index, textboxDepth := 0, 0
	inText, inInstruction := false, false
	isTOC := func(f *field) bool {
		words := strings.Fields(f.instruction)
		return f.result && len(words) > 0 && strings.EqualFold(words[0], "TOC")
	}
	finish := func(f *field, evidence string) {
		if isTOC(f) {
			for i := range f.paragraphs {
				if _, exists := result[i]; exists {
					result[i] = tocFieldMatch{Evidence: "conflict:multiple_toc_fields"}
				} else {
					result[i] = tocFieldMatch{Evidence: evidence, Identifier: tocTCIdentifier(f.instruction), ID: f.id}
				}
			}
		}
	}
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err != nil {
			break
		}
		for index < len(matches) && offset >= matches[index][1] {
			index++
		}
		switch v := token.(type) {
		case xml.StartElement:
			if v.Name.Space != wordNS {
				continue
			}
			if v.Name.Local == "txbxContent" {
				textboxDepth++
			}
			if textboxDepth > 0 {
				continue
			}
			switch v.Name.Local {
			case "t":
				inText = true
			case "instrText":
				inInstruction = true
			case "fldChar":
				for _, attr := range v.Attr {
					if attr.Name.Space != wordNS || attr.Name.Local != "fldCharType" {
						continue
					}
					switch attr.Value {
					case "begin":
						fieldID++
						stack = append(stack, &field{paragraphs: map[int]bool{}, id: fieldID})
					case "separate":
						if len(stack) > 0 {
							stack[len(stack)-1].result = true
						}
					case "end":
						if len(stack) > 0 {
							finish(stack[len(stack)-1], "ooxml:toc_field_result")
							stack = stack[:len(stack)-1]
						}
					}
				}
			}
		case xml.EndElement:
			if v.Name.Space != wordNS {
				continue
			}
			if v.Name.Local == "txbxContent" {
				textboxDepth--
			}
			if v.Name.Local == "t" {
				inText = false
			}
			if v.Name.Local == "instrText" {
				inInstruction = false
			}
		case xml.CharData:
			if textboxDepth > 0 {
				continue
			}
			if inInstruction && len(stack) > 0 && !stack[len(stack)-1].result {
				stack[len(stack)-1].instruction += string(v)
			}
			if !inText || strings.TrimSpace(string(v)) == "" || index >= len(matches) || offset < matches[index][0] {
				continue
			}
			inside := false
			for _, f := range stack {
				if isTOC(f) {
					f.paragraphs[index], inside = true, true
				}
			}
			if !inside {
				outside[index] = true
			}
		}
	}
	for _, f := range stack {
		finish(f, "conflict:unclosed_toc_field")
	}
	for i := range result {
		if outside[i] {
			result[i] = tocFieldMatch{Evidence: "conflict:mixed_toc_field_paragraph"}
		}
		if result[i].Evidence != "ooxml:toc_field_result" {
			result[i] = tocFieldMatch{Evidence: result[i].Evidence}
		}
	}
	return result
}
