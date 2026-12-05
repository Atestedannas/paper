package templateprofile

import (
	"encoding/xml"
	"io"
	"strings"
)

// Run declarations remain tri-state. A missing declaration inherits; it does
// not mean an unresolved effective value. Paragraph-mark rPr is deliberately
// excluded from this reader.
type boldProperties struct {
	b, csBold, i, csItalic, cs, rtl *bool
}

func readBoldProperties(raw string) (boldProperties, bool) {
	var p boldProperties
	d := xml.NewDecoder(strings.NewReader(`<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + raw + `</root>`))
	var stack []string
	for {
		token, err := d.Token()
		if err == io.EOF {
			return p, true
		}
		if err != nil {
			return p, false
		}
		switch e := token.(type) {
		case xml.StartElement:
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			inParagraphProperties := false
			for _, name := range stack {
				if name == "pPr" || name == "rPrChange" {
					inParagraphProperties = true
				}
			}
			if parent == "rPr" && !inParagraphProperties && (e.Name.Space == "w" || e.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main") {
				var target **bool
				switch e.Name.Local {
				case "b":
					target = &p.b
				case "bCs":
					target = &p.csBold
				case "i":
					target = &p.i
				case "iCs":
					target = &p.csItalic
				case "cs":
					target = &p.cs
				case "rtl":
					target = &p.rtl
				}
				if target != nil {
					value := true
					for _, a := range e.Attr {
						if a.Name.Local == "val" {
							switch a.Value {
							case "0", "false", "off":
								value = false
							case "1", "true", "on":
							default:
								return p, false
							}
						}
					}
					*target = &value
				}
			}
			stack = append(stack, e.Name.Local)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
}

type effectiveBold struct{ b, csBold, i, csItalic, cs, rtl bool }

func (b *effectiveBold) apply(p boldProperties, style bool) {
	for _, pair := range []struct {
		dst    *bool
		src    *bool
		toggle bool
	}{
		{&b.b, p.b, style}, {&b.csBold, p.csBold, style}, {&b.i, p.i, style}, {&b.csItalic, p.csItalic, style}, {&b.cs, p.cs, false}, {&b.rtl, p.rtl, false},
	} {
		if pair.src == nil {
			continue
		}
		if pair.toggle {
			if *pair.src {
				*pair.dst = !*pair.dst
			}
		} else {
			*pair.dst = *pair.src
		}
	}
}

func applyBoldStyle(b *effectiveBold, id string, defs styleDefinitionSet, seen map[string]bool) bool {
	if id == "" {
		return true
	}
	raw, ok := defs.Raw[id]
	if !ok || seen[id] || len(seen) >= 64 {
		return false
	}
	seen[id] = true
	if !applyBoldStyle(b, defs.BasedOn[id], defs, seen) {
		return false
	}
	p, ok := readBoldProperties(raw)
	if ok {
		b.apply(p, true)
	}
	return ok
}

// resolveParagraphBold examines all visible runs, so splitting an identical
// paragraph into more runs cannot change its result. Mixed emphasis is not a
// uniform paragraph rule. Unknown style references are never silently false.
func resolveParagraphBold(raw string, defs styleDefinitionSet) (bool, bool, string) {
	return resolveParagraphEmphasis(raw, defs, false)
}

func resolveParagraphEmphasis(raw string, defs styleDefinitionSet, italic bool) (bool, bool, string) {
	var base effectiveBold
	p, ok := readBoldProperties(defs.DocDefaultsXML)
	if !ok {
		return false, false, "invalid_document_defaults"
	}
	base.apply(p, false)
	id := defs.DefaultParagraphStyle
	if match := paragraphStyleIDPattern.FindStringSubmatch(raw); len(match) == 2 {
		id = match[1]
	}
	if !applyBoldStyle(&base, id, defs, map[string]bool{}) {
		return false, false, "unresolved_paragraph_style:" + id
	}
	count, first := 0, false
	for _, run := range runElementPattern.FindAllString(raw, -1) {
		text := strings.TrimSpace(extractText(run))
		if text == "" {
			continue
		}
		b := base
		if match := runStyleIDPattern.FindStringSubmatch(run); len(match) == 2 {
			if !applyBoldStyle(&b, match[1], defs, map[string]bool{}) {
				return false, false, "unresolved_character_style:" + match[1]
			}
		}
		p, ok := readBoldProperties(run)
		if !ok {
			return false, false, "invalid_run_properties"
		}
		b.apply(p, false)
		for _, ch := range text {
			value := b.b
			if italic {
				value = b.i
			}
			// Explicit complex-script formatting applies even to Latin/CJK text.
			// For naturally complex scripts, defer until language shaping is
			// resolved rather than guessing from bCs.
			if b.cs || b.rtl {
				value = b.csBold
				if italic {
					value = b.csItalic
				}
			} else if (ch >= 0x0590 && ch <= 0x109f) || (ch >= 0x1780 && ch <= 0x17ff) {
				return false, false, "unresolved_complex_script"
			}
			if count > 0 && first != value {
				return false, false, "mixed_run_emphasis"
			}
			first, count = value, count+1
		}
	}
	if count == 0 {
		return false, false, "no_visible_text"
	}
	return first, true, "resolved_run_styles"
}

// The writer gives inline abstract and keyword labels their own styles. The
// document-level style used by validation describes the content after that
// label, not the independently formatted label. Do not discard emphasis in
// ordinary body paragraphs.
func inlineLabelContent(raw string) string {
	for _, run := range runElementPattern.FindAllString(raw, -1) {
		text := strings.TrimSpace(extractText(run))
		if text == "" {
			continue
		}
		if (text == "Abstract:" || text == "关键词：" || text == "关键词:" || text == "Keywords:" || text == "Key words:") && strings.TrimSpace(extractText(raw)) != text {
			return strings.Replace(raw, run, "", 1)
		}
		break
	}
	return raw
}
