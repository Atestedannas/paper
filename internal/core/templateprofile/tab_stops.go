package templateprofile

import (
	"encoding/xml"
	"io"
	"sort"
	"strings"
)

// TabStop retains native OOXML positions; no default tab spacing is invented.
type TabStop struct {
	Position  int    `json:"position_twips"`
	Alignment string `json:"alignment"`
	Leader    string `json:"leader,omitempty"`
}

// TabStopSet is the additive result of the complete paragraph style hierarchy.
type TabStopSet struct {
	State string    `json:"state"`
	Stops []TabStop `json:"stops,omitempty"`
}

func declaredTabs(raw string) ([]TabStop, bool) {
	d := xml.NewDecoder(strings.NewReader(`<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + raw + `</root>`))
	for {
		token, err := d.Token()
		if err == io.EOF {
			return nil, true
		}
		if err != nil {
			return nil, false
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "pPr" {
			continue
		}
		var properties struct {
			Bidi *struct {
				Value string `xml:"val,attr"`
			} `xml:"bidi"`
			Tabs []struct {
				Entries []struct {
					Position  *int   `xml:"pos,attr"`
					Alignment string `xml:"val,attr"`
					Leader    string `xml:"leader,attr"`
				} `xml:"tab"`
			} `xml:"tabs"`
		}
		if err := d.DecodeElement(&properties, &start); err != nil || len(properties.Tabs) > 1 {
			return nil, false
		}
		if properties.Bidi != nil && properties.Bidi.Value != "0" && properties.Bidi.Value != "false" && properties.Bidi.Value != "off" {
			return nil, false
		}
		if len(properties.Tabs) == 0 {
			return nil, true
		}
		result := []TabStop{}
		seen := map[int]bool{}
		for _, tab := range properties.Tabs[0].Entries {
			if tab.Position == nil || seen[*tab.Position] {
				return nil, false
			}
			seen[*tab.Position] = true
			switch tab.Leader {
			case "", "none", "dot", "hyphen", "underscore", "heavy", "middleDot":
			default:
				return nil, false
			}
			switch tab.Alignment {
			case "left", "right", "center", "decimal", "bar", "clear", "start", "end":
			default:
				return nil, false
			}
			result = append(result, TabStop{Position: *tab.Position, Alignment: tab.Alignment, Leader: tab.Leader})
		}
		return result, true
	}
}

// ResolveDocumentTabStops applies docDefaults, basedOn ancestors and direct
// paragraph declarations. A clear removes only that inherited position.
func ResolveDocumentTabStops(documentXML, stylesXML string) map[int]TabStopSet {
	definitions := parseStyleDefinitions(stylesXML)
	result := map[int]TabStopSet{}
	for index, raw := range documentBodyNodePattern.FindAllString(documentXML, -1) {
		if !strings.HasPrefix(raw, "<w:p") {
			continue
		}
		id := definitions.DefaultParagraphStyle
		if m := paragraphStyleIDPattern.FindStringSubmatch(raw); len(m) == 2 {
			id = m[1]
		}
		chain := []string{}
		seen := map[string]bool{}
		valid := true
		for current := id; current != ""; current = definitions.BasedOn[current] {
			if seen[current] || definitions.Raw[current] == "" {
				valid = false
				break
			}
			seen[current] = true
			chain = append(chain, current)
		}
		positions := map[int]TabStop{}
		merge := func(scope string) {
			stops, ok := declaredTabs(scope)
			if !ok {
				valid = false
				return
			}
			for _, tab := range stops {
				if tab.Alignment == "clear" {
					delete(positions, tab.Position)
				} else {
					positions[tab.Position] = tab
				}
			}
		}
		merge(definitions.DocDefaultsXML)
		for i := len(chain) - 1; i >= 0; i-- {
			merge(definitions.Raw[chain[i]])
		}
		merge(raw)
		set := TabStopSet{State: "unresolved"}
		if valid {
			set.State = "resolved"
			for _, tab := range positions {
				set.Stops = append(set.Stops, tab)
			}
			sort.Slice(set.Stops, func(i, j int) bool { return set.Stops[i].Position < set.Stops[j].Position })
		}
		result[index] = set
	}
	return result
}
