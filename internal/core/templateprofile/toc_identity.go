package templateprofile

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"maps"
	"sort"
	"strings"
)

// templateTOCFieldParagraphs identifies cached TOC results through their field
// boundaries, independently of style names, heading text or bookmark names.
func templateTOCFieldParagraphs(paras []paragraph) map[int]string {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	type field struct {
		instruction string
		result      bool
		simple      bool
		invalid     string
		paragraphs  map[int]bool
	}
	var stack []*field
	result, outside := map[int]string{}, map[int]bool{}
	isTOC := func(f *field) bool {
		words := strings.Fields(f.instruction)
		return len(words) > 0 && strings.EqualFold(words[0], "TOC")
	}
	finish := func(f *field, reason string) {
		if !isTOC(f) {
			return
		}
		if f.invalid != "" {
			reason = f.invalid
		}
		for index := range f.paragraphs {
			if !strings.HasPrefix(result[index], "conflict:") {
				result[index] = reason
			}
		}
	}
	wordAttr := func(element xml.StartElement, name string) string {
		for _, attr := range element.Attr {
			if attr.Name.Space == wordNS && attr.Name.Local == name {
				return attr.Value
			}
		}
		return ""
	}
	for index, para := range paras {
		decoder := xml.NewDecoder(strings.NewReader(`<root xmlns:w="` + wordNS + `">` + para.XML + `</root>`))
		inText, inInstruction, textboxDepth := false, false, 0
		for {
			token, err := decoder.Token()
			if err != nil {
				if err != io.EOF {
					for _, f := range stack {
						if isTOC(f) {
							f.invalid = "conflict:invalid_toc_field_xml"
							f.paragraphs[index] = true
						}
					}
				}
				break
			}
			switch value := token.(type) {
			case xml.StartElement:
				if value.Name.Space != wordNS {
					continue
				}
				if value.Name.Local == "txbxContent" {
					textboxDepth++
				}
				if textboxDepth > 0 {
					continue
				}
				switch value.Name.Local {
				case "t":
					inText = true
				case "instrText":
					inInstruction = true
				case "fldSimple":
					stack = append(stack, &field{instruction: wordAttr(value, "instr"), result: true, simple: true, paragraphs: map[int]bool{}})
				case "fldChar":
					switch wordAttr(value, "fldCharType") {
					case "begin":
						stack = append(stack, &field{paragraphs: map[int]bool{}})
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
			case xml.EndElement:
				if value.Name.Space != wordNS {
					continue
				}
				if value.Name.Local == "txbxContent" {
					textboxDepth--
				}
				if textboxDepth > 0 {
					continue
				}
				switch value.Name.Local {
				case "t":
					inText = false
				case "instrText":
					inInstruction = false
				case "fldSimple":
					for len(stack) > 0 {
						f := stack[len(stack)-1]
						stack = stack[:len(stack)-1]
						if f.simple {
							finish(f, "ooxml:toc_field_result")
							break
						}
						finish(f, "conflict:unclosed_toc_field")
					}
				}
			case xml.CharData:
				if textboxDepth > 0 {
					continue
				}
				if inInstruction && len(stack) > 0 && !stack[len(stack)-1].result {
					stack[len(stack)-1].instruction += string(value)
				}
				if !inText || strings.TrimSpace(string(value)) == "" {
					continue
				}
				inside := false
				for _, f := range stack {
					if isTOC(f) {
						inside, f.paragraphs[index] = true, true
						if !f.result {
							f.invalid = "conflict:toc_field_without_separator"
						}
					}
				}
				if !inside {
					outside[index] = true
				}
			}
		}
	}
	for _, f := range stack {
		finish(f, "conflict:unclosed_toc_field")
	}
	for index, reason := range result {
		if outside[index] {
			if strings.HasPrefix(reason, "conflict:") {
				result[index] += "|conflict:mixed_toc_field_paragraph"
			} else {
				result[index] = "conflict:mixed_toc_field_paragraph"
			}
		}
	}
	return result
}

// templateRuleGuidanceParagraphs keeps source slots stable while preventing
// cached TOC text from entering any prose, placeholder or requirements compiler.
// Mixed and malformed fields are withheld as well; original samples stay intact.
func templateRuleGuidanceParagraphs(paras []paragraph) []paragraph {
	guidance := append([]paragraph(nil), paras...)
	for index := range templateTOCFieldParagraphs(paras) {
		guidance[index] = paragraph{InTable: paras[index].InTable}
	}
	return guidance
}

// TOCStyleLevel accepts only a complete built-in TOC level name.
func TOCStyleLevel(name string) int {
	name = strings.ToLower(strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.TrimSpace(name)))
	for _, prefix := range []string{"目录", "目錄"} {
		if strings.HasPrefix(name, prefix) {
			name = "toc" + strings.TrimPrefix(name, prefix)
			break
		}
	}
	if len(name) == 4 && name[:3] == "toc" && name[3] >= '1' && name[3] <= '9' {
		return int(name[3] - '0')
	}
	return 0
}

// TOCStyleLevels resolves paragraph style identities from the current package.
// Negative levels mean conflicting declarations or broken inheritance.
func TOCStyleLevels(stylesXML string) map[string]int {
	direct, parents := map[string]int{}, map[string]string{}
	for _, raw := range styleElementPattern.FindAllString(stylesXML, -1) {
		idMatch := styleIDPattern.FindStringSubmatch(raw)
		typeMatch := styleTypePattern.FindStringSubmatch(raw)
		if len(idMatch) != 2 || len(typeMatch) != 2 {
			continue
		}
		id := idMatch[1]
		if typeMatch[1] != "paragraph" {
			direct[id] = -1
			continue
		}
		level := TOCStyleLevel(id)
		if name := styleNamePattern.FindStringSubmatch(raw); len(name) == 2 {
			named := TOCStyleLevel(name[1])
			if named > 0 {
				if level > 0 && level != named {
					level = -1
				} else {
					level = named
				}
			}
		}
		if _, duplicate := direct[id]; duplicate {
			level = -1
		}
		direct[id] = level
		if parent := basedOnPattern.FindStringSubmatch(raw); len(parent) == 2 {
			parents[id] = parent[1]
		}
	}
	resolved := map[string]int{}
	var resolve func(string, map[string]bool) int
	resolve = func(id string, visiting map[string]bool) int {
		if level, ok := resolved[id]; ok {
			return level
		}
		if visiting[id] || len(visiting) > 64 {
			return -1
		}
		level, exists := direct[id]
		if !exists {
			return -1
		}
		if level != 0 {
			resolved[id] = level
			return level
		}
		visiting[id] = true
		if parent := parents[id]; parent != "" {
			level = resolve(parent, visiting)
		}
		delete(visiting, id)
		resolved[id] = level
		return level
	}
	for id := range direct {
		resolve(id, map[string]bool{})
	}
	return resolved
}

// applyDeclaredTOCStyles fills only missing same-level rules from the current
// package's named paragraph styles; it never extrapolates another TOC level.
func applyDeclaredTOCStyles(profile *Profile, stylesXML string, definitions styleDefinitionSet) {
	levels := TOCStyleLevels(stylesXML)
	ids := make([]string, 0, len(levels))
	for id := range levels {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	byKey := map[string][]StyleRule{}
	invalid := map[string]bool{}
	for _, id := range ids {
		level := levels[id]
		if level <= 0 {
			if level < 0 {
				candidates := []int{TOCStyleLevel(id)}
				if name := styleNamePattern.FindStringSubmatch(definitions.Raw[id]); len(name) == 2 {
					candidates = append(candidates, TOCStyleLevel(name[1]))
				}
				for _, candidate := range candidates {
					if candidate == 1 {
						invalid["toc_entry"] = true
					} else if candidate > 1 {
						invalid[fmt.Sprintf("toc_entry_%d", candidate)] = true
					}
				}
			}
			continue
		}
		key := "toc_entry"
		if level > 1 {
			key = fmt.Sprintf("toc_entry_%d", level)
		}
		if _, exists := profile.Styles[key]; exists {
			continue
		}
		local, valid := declaredFormatting(definitions.Raw[id], "style:"+id)
		if !valid {
			invalid[key] = true
			continue
		}
		if len(local.PropertyEvidence) == 0 {
			continue
		}
		base, valid := declaredFormatting(definitions.DocDefaultsXML, "document_defaults")
		if !valid {
			invalid[key] = true
			continue
		}
		rule, valid := resolveFormattingStyle(base, id, definitions, map[string]bool{})
		if !valid {
			invalid[key] = true
			continue
		}
		raw := `<w:p><w:pPr><w:pStyle w:val="` + html.EscapeString(id) + `"/></w:pPr><w:r><w:t>目录 Entry</w:t></w:r></w:p>`
		rule.Label = key
		rule.Bold, rule.BoldSet, rule.BoldEvidence = resolveParagraphBold(raw, definitions)
		rule.Italic, rule.ItalicSet, rule.ItalicEvidence = resolveParagraphEmphasis(raw, definitions, true)
		for parent := id; parent != ""; parent = definitions.BasedOn[parent] {
			rule.InheritanceChain = append(rule.InheritanceChain, parent)
		}
		rule.Sources = []StyleSource{{Part: "word/styles.xml", ParagraphStyleID: id,
			Text: "declared TOC level " + fmt.Sprint(level), PropertyEvidence: maps.Clone(rule.PropertyEvidence),
			InheritanceChain: append([]string(nil), rule.InheritanceChain...)}}
		byKey[key] = append(byKey[key], rule)
	}
	for key, rules := range byKey {
		if invalid[key] {
			continue
		}
		rule := aggregateStyleRules(key, rules)
		rule.SampleCount = 0
		rule.SelectionEvidence = "current_template_same_level_toc_style"
		profile.Styles[key] = rule
	}
}
