package repaircontract

import (
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
)

func mathNamespace(space string) bool {
	return space == "http://schemas.openxmlformats.org/officeDocument/2006/math" || space == "http://purl.oclc.org/ooxml/officeDocument/math"
}

// captureFormulaContent fingerprints mathematical structure and text. Word run
// formatting is excluded; namespace prefixes and attribute order are immaterial.
func captureFormulaContent(part string, body []byte, snapshot *StructureSnapshot) error {
	decoder := xml.NewDecoder(strings.NewReader(string(body)))
	depth, skip, textDepth := 0, 0, 0
	var fingerprint, text strings.Builder
	flushText := func() {
		if text.Len() > 0 {
			fmt.Fprintf(&fingerprint, "T%q;", text.String())
			text.Reset()
		}
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("parse formula content in %s: %w", part, err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if skip > 0 {
				skip++
				continue
			}
			if depth == 0 {
				if value.Name.Local != "oMath" || !mathNamespace(value.Name.Space) {
					continue
				}
				fingerprint.Reset()
			}
			if value.Name.Local == "rPr" && (value.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" || value.Name.Space == "http://purl.oclc.org/ooxml/wordprocessingml/main") {
				skip = 1
				continue
			}
			flushText()
			depth++
			if value.Name.Local == "t" {
				textDepth = depth
			}
			fmt.Fprintf(&fingerprint, "S%q:%q;", value.Name.Space, value.Name.Local)
			attrs := make([]string, 0, len(value.Attr))
			for _, attr := range value.Attr {
				if attr.Name.Space == "xmlns" || (attr.Name.Space == "" && attr.Name.Local == "xmlns") {
					continue
				}
				attrs = append(attrs, fmt.Sprintf("%q:%q=%q", attr.Name.Space, attr.Name.Local, attr.Value))
			}
			sort.Strings(attrs)
			for _, attr := range attrs {
				fmt.Fprintf(&fingerprint, "A%s;", attr)
			}
		case xml.CharData:
			if depth > 0 && skip == 0 && (textDepth > 0 || strings.TrimSpace(string(value)) != "") {
				text.Write(value)
			}
		case xml.EndElement:
			if skip > 0 {
				skip--
				continue
			}
			if depth == 0 {
				continue
			}
			flushText()
			if depth == textDepth {
				textDepth = 0
			}
			fingerprint.WriteString("E;")
			depth--
			if depth == 0 {
				snapshot.FormulaContent[part+":"+contentHash([]byte(fingerprint.String()))]++
			}
		}
	}
}
