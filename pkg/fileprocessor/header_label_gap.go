package fileprocessor

import (
	"encoding/xml"
	"io"
	"strings"
)

// normalizeHeaderLabelGap replaces one horizontal gap between two plain labels
// with one tab, even when Word split the gap across differently styled runs.
// Fields, revision ranges and multi-column headers need their own writer.
func normalizeHeaderLabelGap(raw string) (string, bool) {
	const ns = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	const prefix = `<root xmlns:w="` + ns + `">`
	if len(raw) > 1<<20 || strings.Contains(raw, "<!") {
		return raw, false
	}
	type atom struct {
		start, end, spaces int
		gap, tab           bool
	}
	var atoms []atom
	d := xml.NewDecoder(strings.NewReader(prefix + raw + `</root>`))
	var stack []string
	textStart := -1
	var text strings.Builder
	paragraphs := 0
	for count := 0; ; count++ {
		if count > 10000 {
			return raw, false
		}
		start := int(d.InputOffset()) - len(prefix)
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return raw, false
		}
		end := int(d.InputOffset()) - len(prefix)
		switch t := token.(type) {
		case xml.StartElement:
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			if len(stack) == 0 {
				if t.Name.Local != "root" {
					return raw, false
				}
			} else {
				if t.Name.Space != ns {
					return raw, false
				}
				property := false
				for _, name := range stack {
					if name == "pPr" || name == "rPr" {
						property = true
					}
				}
				if !property {
					switch {
					case parent == "root" && t.Name.Local == "p":
						paragraphs++
						if paragraphs != 1 {
							return raw, false
						}
					case parent == "p" && (t.Name.Local == "pPr" || t.Name.Local == "r"):
					case parent == "r" && t.Name.Local == "rPr":
					case parent == "r" && t.Name.Local == "t":
						textStart = start
						text.Reset()
					case parent == "r" && (t.Name.Local == "tab" || t.Name.Local == "ptab"):
						atoms = append(atoms, atom{start: start, end: end, gap: true, tab: true})
					default:
						return raw, false
					}
				} else if t.Name.Local == "t" || (t.Name.Local == "tab" && parent != "tabs") || t.Name.Local == "r" || t.Name.Local == "fldChar" {
					return raw, false
				}
			}
			stack = append(stack, t.Name.Local)
		case xml.EndElement:
			if len(stack) == 0 {
				return raw, false
			}
			if t.Name.Local == "t" && textStart >= 0 {
				value := text.String()
				if value != "" {
					atoms = append(atoms, atom{start: textStart, end: end, gap: strings.Trim(value, " ") == "", spaces: len(value)})
				}
				textStart = -1
			}
			if (t.Name.Local == "tab" || t.Name.Local == "ptab") && len(atoms) > 0 && atoms[len(atoms)-1].tab {
				atoms[len(atoms)-1].end = end
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if textStart >= 0 {
				text.Write(t)
			} else if strings.TrimSpace(string(t)) != "" {
				return raw, false
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			return raw, false
		}
	}
	first, last := -1, -1
	for i, a := range atoms {
		if !a.gap {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 || first == last {
		return raw, false
	}
	gapStart, gapEnd := -1, -1
	for i := first + 1; i < last; {
		if !atoms[i].gap {
			i++
			continue
		}
		begin, spaces, tab := i, 0, false
		for i < last && atoms[i].gap {
			spaces += atoms[i].spaces
			tab = tab || atoms[i].tab
			i++
		}
		if tab || spaces >= 4 {
			if gapStart >= 0 {
				return raw, false
			}
			gapStart, gapEnd = begin, i
		}
	}
	if gapStart < 0 {
		return raw, false
	}
	for i := gapEnd - 1; i >= gapStart; i-- {
		a := atoms[i]
		if a.start < 0 || a.end > len(raw) || a.end < a.start {
			return raw, false
		}
		replacement := ""
		if i == gapStart {
			replacement = `<w:tab/>`
		}
		raw = raw[:a.start] + replacement + raw[a.end:]
	}
	return raw, true
}
