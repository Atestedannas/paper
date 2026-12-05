package templateprofile

import (
	"encoding/xml"
	"html"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

type PropertyEvidence struct {
	Value  string `json:"value,omitempty"`
	State  string `json:"state"`
	Source string `json:"source"`
}

type ResolvedRun struct {
	Text      string    `json:"text"`
	Style     StyleRule `json:"style"`
	FontScope string    `json:"font_scope,omitempty"`
}

// Preserve native OOXML units (half-points, twips, hundredths of a character,
// and 240ths of a line). No character-to-point conversion is guessed here.
var resolvedTextFields = []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS", "FontHint", "FontSizeHalfPt", "ComplexSizeHalfPt", "FontASCIITheme", "FontHAnsiTheme", "FontEastAsiaTheme", "FontCSTheme"}
var resolvedParagraphFields = []string{"Alignment", "Line", "LineRule", "BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines", "FirstLineChars", "FirstLineTwips", "LeftTwips", "RightTwips", "LeftChars", "RightChars", "HangingTwips", "HangingChars", "OutlineLevel"}
var resolvedPaginationFields = []string{"KeepNext", "KeepLines", "WidowControl"}

// FontSlotApplies reports visible script evidence for the supported font slot.
// It shares the resolver's scope; it is not a complete Word shaping engine.
func FontSlotApplies(name, text string) bool { return fontSlotApplies(name, text) }

func fontSlotApplies(name, text string) bool {
	slot := strings.TrimSuffix(name, "Theme")
	if slot != "FontASCII" && slot != "FontHAnsi" && slot != "FontEastAsia" {
		return true
	}
	for _, ch := range text {
		if unicode.IsSpace(ch) || unicode.IsControl(ch) {
			continue
		}
		selected, known := fontRuneSlot(ch, "", false)
		if selected == slot || !known {
			// Callers without a run's hint/language cannot prove absence.
			return true
		}
	}
	return false
}

func formattingInputForRole(role, raw string) string {
	if role == "toc_title" {
		text := extractText(raw)
		label := templateHeadingText(text)
		if (label == "目录" || label == "目次") && strings.ContainsAny(text, "（(") {
			remaining := len([]rune(label))
			result := runElementPattern.ReplaceAllStringFunc(raw, func(run string) string {
				if remaining == 0 {
					return ""
				}
				content := []rune(normalizeLabel(extractText(run)))
				if len(content) == 0 {
					return ""
				}
				if len(content) > remaining {
					content = content[:remaining]
				}
				remaining -= len(content)
				first := true
				return textPattern.ReplaceAllStringFunc(run, func(string) string {
					if !first {
						return ""
					}
					first = false
					return "<w:t>" + html.EscapeString(string(content)) + "</w:t>"
				})
			})
			if remaining == 0 {
				return result
			}
		}
	}
	switch role {
	case "abstract_cn", "abstract_en", "keywords_cn", "keywords_en":
		for _, run := range runElementPattern.FindAllString(raw, -1) {
			if strings.TrimSpace(extractText(run)) != "" {
				return runElementPattern.ReplaceAllStringFunc(raw, func(candidate string) string {
					if candidate == run {
						return candidate
					}
					return ""
				})
			}
		}
	}
	return raw
}

// Read only the direct children of the requested property container. In
// particular pPr/rPr formats the paragraph mark, and rPrChange is history.
func formattingProperties(raw, container string) (string, bool) {
	d := xml.NewDecoder(strings.NewReader(`<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + raw + `</root>`))
	var stack []string
	var out strings.Builder
	out.WriteString("<w:" + container + ">")
	for {
		t, err := d.Token()
		if err == io.EOF {
			out.WriteString("</w:" + container + ">")
			return out.String(), true
		}
		if err != nil {
			return "", false
		}
		switch e := t.(type) {
		case xml.StartElement:
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			excluded := false
			for _, name := range stack {
				if name == "rPrChange" || name == "pPrChange" || container == "rPr" && name == "pPr" {
					excluded = true
				}
			}
			if parent == container && !excluded && (e.Name.Space == "w" || e.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main") {
				// All properties consumed here are leaf elements. Nested properties
				// (numbering, borders, tabs) keep their existing dedicated parsers.
				switch e.Name.Local {
				case "rFonts", "sz", "szCs", "jc", "spacing", "ind", "outlineLvl", "keepNext", "keepLines", "widowControl":
					out.WriteString("<w:" + e.Name.Local)
					for _, a := range e.Attr {
						if a.Name.Space == "w" || a.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" {
							out.WriteString(` w:` + a.Name.Local + `="` + html.EscapeString(a.Value) + `"`)
						}
					}
					out.WriteString("/>")
				}
			}
			stack = append(stack, e.Name.Local)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
}

func declaredFormatting(raw, source string) (StyleRule, bool) {
	r, rok := formattingProperties(raw, "rPr")
	p, pok := formattingProperties(raw, "pPr")
	s := extractStyle("", r+p)
	// szCs is a separate script-specific size, not a fallback for sz.
	if !strings.Contains(r, "<w:sz ") {
		s.FontSizeHalfPt = ""
	}
	// Equivalent integer spellings must not become competing template rules.
	// Keep native units; in particular, do not equate characters with twips.
	fields := reflect.ValueOf(&s).Elem()
	for _, name := range []string{"FontSizeHalfPt", "ComplexSizeHalfPt", "Line", "BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines", "FirstLineChars", "FirstLineTwips", "LeftTwips", "RightTwips", "LeftChars", "RightChars", "HangingTwips", "HangingChars", "OutlineLevel"} {
		field := fields.FieldByName(name)
		if value, err := strconv.ParseInt(field.String(), 10, 64); err == nil {
			field.SetString(strconv.FormatInt(value, 10))
		}
	}
	s.PropertyEvidence = map[string]PropertyEvidence{}
	v := reflect.ValueOf(s)
	for _, name := range append(append([]string{}, resolvedTextFields...), resolvedParagraphFields...) {
		if v.FieldByName(name).String() != "" {
			s.PropertyEvidence[name] = PropertyEvidence{State: "resolved", Source: source, Value: v.FieldByName(name).String()}
		}
	}
	// Theme materialization leaves the reference and clears the same-element
	// concrete name when the current document cannot resolve it. That name is
	// overridden by the theme in Word; neither value is an executable rule.
	for _, pair := range [][2]string{{"FontASCII", "FontASCIITheme"}, {"FontHAnsi", "FontHAnsiTheme"}, {"FontEastAsia", "FontEastAsiaTheme"}, {"FontCS", "FontCSTheme"}} {
		if v.FieldByName(pair[0]).String() == "" && v.FieldByName(pair[1]).String() != "" {
			for _, name := range pair {
				s.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Source: "unresolved_font_theme", Value: v.FieldByName(name).String()}
			}
		}
	}
	for _, name := range []string{"LeftTwips", "RightTwips", "LeftChars", "RightChars", "HangingTwips", "HangingChars"} {
		value := fields.FieldByName(name).String()
		if value == "" {
			continue
		}
		number, err := strconv.ParseInt(value, 10, 32)
		if err != nil || (strings.HasPrefix(name, "Hanging") && number < 0) {
			fields.FieldByName(name).SetString("")
			s.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Source: "invalid_indent_value"}
		}
	}
	// Only normalized current pPr declarations count. Invalid values are
	// property-level failures, not an instruction to turn pagination on.
	for i, element := range []string{keepNextPattern.FindString(p), keepLinesPattern.FindString(p), widowControlPattern.FindString(p)} {
		if element == "" {
			continue
		}
		name := resolvedPaginationFields[i]
		value, declared := attrs(element)["w:val"]
		e := PropertyEvidence{State: "resolved", Source: source}
		on := !declared
		if declared {
			switch value {
			case "1", "true", "on":
				on = true
			case "0", "false", "off":
			default:
				e = PropertyEvidence{State: "unresolved", Source: "invalid_boolean_value"}
			}
		}
		fields := reflect.ValueOf(&s).Elem()
		fields.FieldByName(name).SetBool(on)
		fields.FieldByName(name + "Set").SetBool(e.State == "resolved")
		if e.State == "resolved" {
			e.Value = strconv.FormatBool(on)
		}
		s.PropertyEvidence[name] = e
	}
	return s, rok && pok
}

func mergeFormatting(base, direct StyleRule) StyleRule {
	result := mergeExtractedStyle(base, direct, "")
	result.PropertyEvidence = map[string]PropertyEvidence{}
	for k, v := range base.PropertyEvidence {
		result.PropertyEvidence[k] = v
	}
	for k, v := range direct.PropertyEvidence {
		result.PropertyEvidence[k] = v
	}
	// A concrete font displaces the inherited theme in the same slot. Keep
	// evidence in sync with mergeFontSlot instead of reviewing a stale theme.
	dv := reflect.ValueOf(direct)
	for _, pair := range [][2]string{{"FontASCII", "FontASCIITheme"}, {"FontHAnsi", "FontHAnsiTheme"}, {"FontEastAsia", "FontEastAsiaTheme"}, {"FontCS", "FontCSTheme"}} {
		if dv.FieldByName(pair[0]).String() != "" && dv.FieldByName(pair[1]).String() == "" {
			result.PropertyEvidence[pair[1]] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
		}
	}
	return result
}

func resolveFormattingStyle(base StyleRule, id string, defs styleDefinitionSet, seen map[string]bool) (StyleRule, bool) {
	if id == "" {
		return base, true
	}
	raw, ok := defs.Raw[id]
	if !ok || seen[id] || len(seen) >= 64 {
		return base, false
	}
	seen[id] = true
	base, ok = resolveFormattingStyle(base, defs.BasedOn[id], defs, seen)
	if !ok {
		return base, false
	}
	s, ok := declaredFormatting(raw, "style:"+id)
	return mergeFormatting(base, s), ok
}

// resolveEffectiveFormatting is used for both template sampling and student
// observations. Individual run evidence is retained; a mixed property never
// silently becomes the value on the longest run.
func resolveEffectiveFormatting(style StyleRule, raw string, defs styleDefinitionSet, numbering *NumberingProfile) StyleRule {
	base, ok := declaredFormatting(defs.DocDefaultsXML, "document_defaults")
	id := defs.DefaultParagraphStyle
	if m := paragraphStyleIDPattern.FindStringSubmatch(raw); len(m) == 2 {
		id = m[1]
	}
	base, inherited := resolveFormattingStyle(base, id, defs, map[string]bool{})
	ok = ok && inherited
	// Numbering level paragraph properties affect the paragraph; its rPr
	// describes the number glyph, not the following text.
	ref := mergeNumberingReference(defs.effectiveNumberingReference(id), extractNumberingReference(raw))
	if level, found := numbering.effectiveLevel(ref, id); found {
		v := reflect.ValueOf(&base).Elem()
		n := reflect.ValueOf(level.Style)
		for _, name := range resolvedParagraphFields {
			if v.FieldByName(name).String() == "" && n.FieldByName(name).String() != "" {
				v.FieldByName(name).SetString(n.FieldByName(name).String())
				base.PropertyEvidence[name] = PropertyEvidence{State: "resolved", Source: "numbering_level"}
			}
		}
	}
	p, paragraphValid := formattingProperties(raw, "pPr")
	direct, valid := declaredFormatting(p, "direct_paragraph")
	base = mergeFormatting(base, direct)
	ok = ok && valid && paragraphValid
	style.PropertyEvidence = map[string]PropertyEvidence{}
	style.RunStyles = nil
	for _, run := range runElementPattern.FindAllString(raw, -1) {
		text := strings.TrimSpace(extractText(run))
		if text == "" {
			continue
		}
		rs := base
		known := ok
		if m := runStyleIDPattern.FindStringSubmatch(run); len(m) == 2 {
			var resolved bool
			rs, resolved = resolveFormattingStyle(rs, m[1], defs, map[string]bool{})
			known = known && resolved
		}
		d, valid := declaredFormatting(run, "direct_run")
		rs = mergeFormatting(rs, d)
		runScope := `<w:p><w:pPr><w:pStyle w:val="` + html.EscapeString(id) + `"/></w:pPr>` + run + `</w:p>`
		rs.Bold, rs.BoldSet, rs.BoldEvidence = resolveParagraphBold(runScope, defs)
		rs.Italic, rs.ItalicSet, rs.ItalicEvidence = resolveParagraphEmphasis(runScope, defs, true)
		if !known || !valid {
			v := reflect.ValueOf(&rs).Elem()
			for _, name := range resolvedTextFields {
				// A direct declaration resolves this property even if an inherited
				// style is missing. Other inherited properties remain unknown.
				if valid && d.PropertyEvidence[name].State == "resolved" {
					continue
				}
				v.FieldByName(name).SetString("")
				rs.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Source: "invalid_or_missing_style"}
			}
		}
		style.RunStyles = append(style.RunStyles, ResolvedRun{Text: text, Style: rs, FontScope: runFontScope(runScope, defs)})
	}
	v := reflect.ValueOf(&style).Elem()
	bv := reflect.ValueOf(base)
	for _, name := range resolvedParagraphFields {
		v.FieldByName(name).SetString("")
		// A valid direct declaration remains known even when the inherited
		// style cannot be resolved, just as for direct run properties above.
		if ok || valid && paragraphValid && direct.PropertyEvidence[name].State == "resolved" {
			v.FieldByName(name).SetString(bv.FieldByName(name).String())
			style.PropertyEvidence[name] = base.PropertyEvidence[name]
			if bv.FieldByName(name).String() == "" {
				style.PropertyEvidence[name] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			}
		} else {
			style.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Source: "invalid_or_missing_style"}
		}
	}
	for _, name := range resolvedPaginationFields {
		v.FieldByName(name).SetBool(false)
		v.FieldByName(name + "Set").SetBool(false)
		e := base.PropertyEvidence[name]
		if !ok && !(valid && paragraphValid && direct.PropertyEvidence[name].State == "resolved") {
			e = PropertyEvidence{State: "unresolved", Source: "invalid_or_missing_style"}
		} else if e.State == "resolved" {
			v.FieldByName(name).SetBool(bv.FieldByName(name).Bool())
			v.FieldByName(name + "Set").SetBool(true)
		} else if e.State == "" {
			e = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
		}
		style.PropertyEvidence[name] = e
	}
	for _, name := range resolvedTextFields {
		value := ""
		state := "resolved"
		source := ""
		set := false
		applicable := false
		for _, run := range style.RunStyles {
			if applies, certain := fontSlotObservation(name, run); applies && certain {
				applicable = true
				break
			}
		}
		for _, run := range style.RunStyles {
			if applies, certain := fontSlotObservation(name, run); applicable && certain && !applies {
				continue
			}
			next := reflect.ValueOf(run.Style).FieldByName(name).String()
			evidence := run.Style.PropertyEvidence[name]
			if next == "" || evidence.State == "unresolved" {
				state = "unresolved"
			}
			if set && value != next {
				state = "mixed"
			}
			value = next
			set = true
			if source != "unresolved_font_theme" {
				source = evidence.Source
			}
		}
		v.FieldByName(name).SetString("")
		if set && state == "resolved" {
			v.FieldByName(name).SetString(value)
		}
		if !set {
			state = "unresolved"
		}
		if name == "FontHint" && state == "mixed" {
			// Hints select ambiguous glyph slots per run; differing hints do not
			// establish a contradictory paragraph-wide formatting requirement.
			state, source = "observed", "per_run_render_hint"
		}
		style.PropertyEvidence[name] = PropertyEvidence{Value: v.FieldByName(name).String(), State: state, Source: source}
	}
	return style
}
