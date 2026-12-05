package repaircontract

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// captureTableTopology preserves row/cell nesting and merge relationships while
// permitting width, border, font and spacing changes. Nested tables stay attached
// to their containing cell instead of being compared only by global counts.
func captureTableTopology(body []byte, snapshot *StructureSnapshot) error {
	decoder := xml.NewDecoder(strings.NewReader(string(body)))
	depth := 0
	var shape strings.Builder
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("parse table topology: %w", err)
		}
		switch v := token.(type) {
		case xml.StartElement:
			word := v.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" || v.Name.Space == "http://purl.oclc.org/ooxml/wordprocessingml/main"
			if depth == 0 {
				if !word || v.Name.Local != "tbl" {
					continue
				}
				shape.Reset()
			}
			depth++
			if !word {
				continue
			}
			switch v.Name.Local {
			case "tbl", "tr", "tc", "gridCol":
				fmt.Fprintf(&shape, "<%s>", v.Name.Local)
			case "gridSpan", "vMerge", "hMerge", "gridBefore", "gridAfter":
				value := attrValue(v.Attr, "val")
				if v.Name.Local == "gridSpan" && value == "1" {
					continue
				}
				if (v.Name.Local == "gridBefore" || v.Name.Local == "gridAfter") && value == "0" {
					continue
				}
				if (v.Name.Local == "vMerge" || v.Name.Local == "hMerge") && value == "" {
					value = "continue"
				}
				fmt.Fprintf(&shape, "%s=%q;", v.Name.Local, value)
			}
		case xml.EndElement:
			if depth == 0 {
				continue
			}
			if v.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" || v.Name.Space == "http://purl.oclc.org/ooxml/wordprocessingml/main" {
				switch v.Name.Local {
				case "tbl", "tr", "tc", "gridCol":
					fmt.Fprintf(&shape, "</%s>", v.Name.Local)
				}
			}
			depth--
			if depth == 0 {
				snapshot.TableTopology[contentHash([]byte(shape.String()))]++
			}
		}
	}
}
