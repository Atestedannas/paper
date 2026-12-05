package templateprofile

import (
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// HeaderFooterSlot is an active, relationship-resolved section slot. Missing
// references inherit the preceding section; inactive first/even slots do not.
type HeaderFooterSlot struct {
	Section               int
	Kind, Variant, Target string
	Rule                  HeaderFooterRule
	Error                 string
	TextSignature         string
}

var slotReference = regexp.MustCompile(`<w:(header|footer)Reference\b[^>]*/>`)

// ReadHeaderFooterSlots observes the actual final package, not the writer plan.
func ReadHeaderFooterSlots(filename string) ([]HeaderFooterSlot, error) {
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		return nil, err
	}
	parts, err := extractTemplateParts(pkg)
	if err != nil {
		return nil, err
	}
	var rels struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
			Type   string `xml:"Type,attr"`
		} `xml:"Relationship"`
	}
	if parts.DocumentRelationships.XML != "" {
		if err := xml.Unmarshal([]byte(parts.DocumentRelationships.XML), &rels); err != nil {
			return nil, fmt.Errorf("read document relationships: %w", err)
		}
	}
	byID := map[string]string{}
	kinds := map[string]string{}
	for _, r := range rels.Items {
		if r.Mode == "External" || !(strings.HasSuffix(r.Type, "/header") || strings.HasSuffix(r.Type, "/footer")) {
			continue
		}
		target := path.Clean(path.Join("word", r.Target))
		if strings.HasPrefix(r.Target, "/") {
			target = path.Clean(strings.TrimPrefix(r.Target, "/"))
		}
		if strings.HasPrefix(target, "word/") {
			byID[r.ID] = target
			kinds[r.ID] = path.Base(r.Type)
		}
	}
	theme := extractThemeFontResolverFromXML(parts.Theme.XML, parts.Styles.XML)
	defs := parseStyleDefinitions(materializeThemeFonts(parts.Styles.XML, theme))
	settings, _ := pkg.Get("word/settings.xml")
	even, _ := parseOnOffElement(regexp.MustCompile(`<w:evenAndOddHeaders\b[^>]*/>`).FindString(string(settings)))
	current := map[string]string{}
	var slots []HeaderFooterSlot
	for index, section := range sectPrPattern.FindAllString(parts.Document.XML, -1) {
		for _, ref := range slotReference.FindAllStringSubmatch(section, -1) {
			a := attrs(ref[0])
			current[ref[1]+":"+a["w:type"]] = a["r:id"]
		}
		first, _ := parseOnOffElement(regexp.MustCompile(`<w:titlePg\b[^>]*/>`).FindString(section))
		for _, kind := range []string{"header", "footer"} {
			for _, variant := range []string{"default", "first", "even"} {
				if variant == "first" && !first || variant == "even" && !even {
					continue
				}
				slot := HeaderFooterSlot{Section: index, Kind: kind, Variant: variant}
				id := current[kind+":"+variant]
				slot.Target = byID[id]
				if id != "" {
					raw, ok := pkg.Get(slot.Target)
					if !ok || slot.Target == "" || kinds[id] != kind {
						slot.Error = "missing_header_footer_relationship_or_part"
					} else {
						content := materializeThemeFonts(string(raw), theme)
						slot.Rule = extractHeaderFooterRule(content)
						slot.TextSignature, err = runningTextSignature(content)
						if err != nil {
							slot.Error = "invalid_running_field_xml"
						}
						// Font observations must agree across all visible runs/paragraphs.
						values := map[string]string{}
						seen := map[string]bool{}
						paragraphs, parseErr := ooxmlpkg.LeafWordElements(content, "p")
						if parseErr != nil {
							slot.Error = "invalid_running_part_xml"
						}
						for _, span := range paragraphs {
							paragraph := content[span.Start:span.End]
							if strings.TrimSpace(extractText(paragraph)) == "" {
								continue
							}
							s := resolveEffectiveFormatting(StyleRule{}, paragraph, defs, nil)
							for name, value := range map[string]string{"ea": s.FontEastAsia, "ascii": s.FontASCII, "size": s.FontSizeHalfPt} {
								if seen[name] && values[name] != value {
									values[name] = "mixed"
								} else if !seen[name] {
									values[name] = value
								}
								seen[name] = true
							}
						}
						slot.Rule.FontEastAsia, slot.Rule.FontAscii, slot.Rule.FontSizeHalfPt = values["ea"], values["ascii"], values["size"]
					}
				}
				slots = append(slots, slot)
			}
		}
	}
	return slots, nil
}

// Ignore cached field results and the AlternateContent fallback when comparing
// running text. PAGE 3 and PAGE 4 have the same field contract, not different
// literal text requirements. Unbalanced fields are never accepted.
func runningTextSignature(raw string) (string, error) {
	d := xml.NewDecoder(strings.NewReader(raw))
	var literal, instruction strings.Builder
	var codes []string
	fieldDepth, fallbackDepth := 0, 0
	inText, inInstruction := false, false
	recorded := false
	for {
		token, err := d.Token()
		if err == io.EOF {
			if fieldDepth != 0 {
				return "", fmt.Errorf("unbalanced running field")
			}
			return strings.Join(codes, ";") + "|" + strings.Join(strings.Fields(literal.String()), ""), nil
		}
		if err != nil {
			return "", err
		}
		switch e := token.(type) {
		case xml.StartElement:
			if e.Name.Local == "Fallback" {
				fallbackDepth++
			}
			if fallbackDepth > 0 {
				continue
			}
			if e.Name.Local == "fldSimple" {
				if fieldDepth != 0 {
					return "", fmt.Errorf("nested running fields require review")
				}
				fieldDepth++
				for _, a := range e.Attr {
					if a.Name.Local == "instr" {
						codes = append(codes, strings.Join(strings.Fields(a.Value), " "))
					}
				}
			}
			if e.Name.Local == "fldChar" {
				for _, a := range e.Attr {
					if a.Name.Local == "fldCharType" {
						switch a.Value {
						case "begin":
							if fieldDepth != 0 {
								return "", fmt.Errorf("nested running fields require review")
							}
							fieldDepth++
							instruction.Reset()
							recorded = false
						case "separate":
							if fieldDepth != 1 || instruction.Len() == 0 {
								return "", fmt.Errorf("invalid running field separator")
							}
							codes = append(codes, strings.Join(strings.Fields(instruction.String()), " "))
							recorded = true
						case "end":
							if !recorded {
								if instruction.Len() == 0 {
									return "", fmt.Errorf("missing running field instruction")
								}
								codes = append(codes, strings.Join(strings.Fields(instruction.String()), " "))
							}
							fieldDepth--
							if fieldDepth < 0 {
								return "", fmt.Errorf("unexpected field end")
							}
						}
					}
				}
			}
			inText = e.Name.Local == "t"
			inInstruction = e.Name.Local == "instrText"
		case xml.EndElement:
			if e.Name.Local == "Fallback" {
				fallbackDepth--
				continue
			}
			if fallbackDepth > 0 {
				continue
			}
			if e.Name.Local == "fldSimple" {
				fieldDepth--
			}
			if e.Name.Local == "t" {
				inText = false
			}
			if e.Name.Local == "instrText" {
				inInstruction = false
			}
		case xml.CharData:
			if fallbackDepth == 0 {
				if inText && fieldDepth == 0 {
					literal.Write(e)
				}
				if inInstruction {
					instruction.Write(e)
				}
			}
		}
	}
}
