package ooxmlpkg

import (
	"encoding/xml"
	"io"
	"strings"
)

// XMLSpan addresses an element in the original serialized XML.
type XMLSpan struct{ Start, End int }

// LeafWordElements returns non-overlapping WordprocessingML elements without
// a nested element of the same name (e.g. text-box paragraphs/runs). Original
// bytes and namespace declarations are preserved for surgical edits.
func LeafWordElements(raw, name string) ([]XMLSpan, error) {
	d := xml.NewDecoder(strings.NewReader(raw))
	type frame struct {
		start int
		child bool
	}
	var stack []frame
	var spans []XMLSpan
	for {
		start := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			return spans, nil
		}
		if err != nil {
			return nil, err
		}
		switch e := token.(type) {
		case xml.StartElement:
			if e.Name.Local == name && (e.Name.Space == "w" || e.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main") {
				if len(stack) > 0 {
					stack[len(stack)-1].child = true
				}
				stack = append(stack, frame{start: start})
			}
		case xml.EndElement:
			if e.Name.Local == name && (e.Name.Space == "w" || e.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main") && len(stack) > 0 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if !f.child {
					spans = append(spans, XMLSpan{Start: f.start, End: int(d.InputOffset())})
				}
			}
		}
	}
}
