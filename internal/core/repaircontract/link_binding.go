package repaircontract

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// captureLinkBindings associates link text with its resolved destination. A TOC
// page cache after a tab is mutable, while its title-to-bookmark binding is not.
func captureLinkBindings(body []byte, relationships map[string]packageRelationship, snapshot *StructureSnapshot) error {
	decoder := xml.NewDecoder(strings.NewReader(string(body)))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("parse hyperlink binding: %w", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "hyperlink" {
			continue
		}
		identity := hyperlinkIdentity(start.Attr, relationships)
		depth := 1
		beforeTab := true
		var title strings.Builder
		var fieldCode strings.Builder
		for depth > 0 {
			token, err = decoder.Token()
			if err != nil {
				return fmt.Errorf("parse hyperlink label: %w", err)
			}
			switch v := token.(type) {
			case xml.StartElement:
				if v.Name.Local == "tab" {
					beforeTab = false
				}
				if v.Name.Local == "fldSimple" && strings.Contains(strings.ToUpper(attrValue(v.Attr, "instr")), "PAGEREF ") {
					beforeTab = false
				}
				if v.Name.Local == "instrText" {
					var code string
					if err := decoder.DecodeElement(&code, &v); err != nil {
						return fmt.Errorf("parse hyperlink field: %w", err)
					}
					fieldCode.WriteString(code)
					if strings.Contains(strings.ToUpper(fieldCode.String()), "PAGEREF ") {
						beforeTab = false
					}
					continue
				}
				if v.Name.Local == "t" {
					var text string
					if err := decoder.DecodeElement(&text, &v); err != nil {
						return fmt.Errorf("parse hyperlink text: %w", err)
					}
					if beforeTab {
						title.WriteString(text)
					}
				} else {
					depth++
				}
			case xml.EndElement:
				depth--
			}
		}
		text := strings.Join(strings.Fields(title.String()), " ")
		if text != "" {
			snapshot.LinkBindings[text+"\x1f"+identity]++
		}
	}
}
