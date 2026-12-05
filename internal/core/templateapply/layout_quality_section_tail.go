package templateapply

import (
	"fmt"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// LayoutQualitySectionBlankTail selects existing empty paragraphs before a next-page section boundary.
type LayoutQualitySectionBlankTail struct {
	AfterTableCaption   string `json:"after_table_caption"`
	TableTextSHA256     string `json:"table_text_sha256"`
	NextHeading         string `json:"next_heading"`
	EmptyParagraphCount int    `json:"empty_paragraph_count"`
}

func layoutQualitySectionTailEdits(filename, raw string, body *splitMathElement, targets []LayoutQualitySectionBlankTail, seen map[*splitMathElement]bool) ([]layoutQualityEdit, []LayoutQualityChange, error) {
	if len(targets) == 0 {
		return nil, nil, nil
	}
	if len(targets) > 16 {
		return nil, nil, fmt.Errorf("layout quality section blank tails exceed sixteen targets")
	}
	scoped := layoutQualityFlowScopes(body)
	styleSafe := layoutQualitySectionTailStyleSafety(filename)
	var edits []layoutQualityEdit
	var changes []LayoutQualityChange
	for _, target := range targets {
		index, caption, err := layoutQualityCaption(body, target.AfterTableCaption)
		if err != nil || scoped[caption] || target.EmptyParagraphCount < 1 || target.EmptyParagraphCount > 8 || !layoutQualityHash(target.TableTextSHA256) || index+target.EmptyParagraphCount+2 >= len(body.children) {
			return nil, nil, fmt.Errorf("layout quality section blank tail has an invalid caption, hash or paragraph count")
		}
		table := body.children[index+1]
		if !table.is(splitMathWordNS, "tbl") || !layoutQualitySafe(table) || layoutQualitySHA([]byte(splitMathText(table))) != target.TableTextSHA256 {
			return nil, nil, fmt.Errorf("layout quality section blank tail table content changed or is unsafe")
		}
		tail := body.children[index+2 : index+2+target.EmptyParagraphCount]
		for i, paragraph := range tail {
			section := layoutQualityChild(layoutQualityChild(paragraph, splitMathWordNS, "pPr"), splitMathWordNS, "sectPr")
			if seen[paragraph] || scoped[paragraph] || !layoutQualitySectionTailBlank(paragraph) || !styleSafe(paragraph) || (i == len(tail)-1) != (section != nil) {
				return nil, nil, fmt.Errorf("layout quality section blank tail paragraph %d is not an exact safe empty range (blank=%t, style=%t, scoped=%t)", i+1, layoutQualitySectionTailBlank(paragraph), styleSafe(paragraph), scoped[paragraph])
			}
			if section != nil {
				kind := layoutQualityChild(section, splitMathWordNS, "type")
				if len(layoutQualityChildren(section, "type")) > 1 || kind != nil && kind.attr(splitMathWordNS, "val") != "nextPage" {
					return nil, nil, fmt.Errorf("layout quality section blank tail requires a default or next-page section")
				}
			}
		}
		headingIndex, heading, err := layoutQualityCaption(body, target.NextHeading)
		if err != nil || scoped[heading] || !layoutQualityFlowSafe(heading, scoped) {
			return nil, nil, fmt.Errorf("layout quality section blank tail next heading is missing, ambiguous or unsafe")
		}
		next := index + 2 + target.EmptyParagraphCount
		for next < headingIndex && next < index+2+target.EmptyParagraphCount+8 && layoutQualitySectionTailBlank(body.children[next]) && !scoped[body.children[next]] && styleSafe(body.children[next]) && layoutQualityChild(layoutQualityChild(body.children[next], splitMathWordNS, "pPr"), splitMathWordNS, "sectPr") == nil {
			next++
		}
		if next != headingIndex {
			return nil, nil, fmt.Errorf("layout quality section blank tail is not followed by the exact next heading")
		}
		changed := 0
		for _, paragraph := range tail {
			paragraphEdits, err := layoutQualitySectionTailSpacing(raw, paragraph)
			if err != nil {
				return nil, nil, err
			}
			if len(paragraphEdits) != 0 {
				changed++
				edits = append(edits, paragraphEdits...)
			}
			seen[paragraph] = true
		}
		if changed != 0 {
			changes = append(changes, LayoutQualityChange{Role: "section_blank_tail", Selector: target.AfterTableCaption, Property: "line_20_exact", Count: changed})
		}
	}
	return edits, changes, nil
}

func layoutQualitySectionTailBlank(paragraph *splitMathElement) bool {
	if paragraph == nil || !paragraph.is(splitMathWordNS, "p") || paragraph.opaque || paragraph.externallyScoped || paragraph.parent == nil || !paragraph.parent.is(splitMathWordNS, "body") || splitMathText(paragraph) != "" || strings.TrimSpace(paragraph.text) != "" {
		return false
	}
	if len(layoutQualityChildren(paragraph, "pPr")) > 1 {
		return false
	}
	for _, child := range paragraph.children {
		if child.is(splitMathWordNS, "pPr") {
			continue
		}
		if !child.is(splitMathWordNS, "r") || strings.TrimSpace(child.text) != "" {
			return false
		}
		for _, value := range child.children {
			if !value.is(splitMathWordNS, "rPr") && !(value.is(splitMathWordNS, "t") && len(value.children) == 0 && value.text == "") {
				return false
			}
		}
	}
	return true
}

func layoutQualitySectionTailStyleSafety(filename string) func(*splitMathElement) bool {
	unsafe := func(*splitMathElement) bool { return false }
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		return unsafe
	}
	data, _ := pkg.Get("word/styles.xml")
	root, _, err := readSplitMathElements(string(data))
	if err != nil || root == nil || !root.is(splitMathWordNS, "styles") {
		return unsafe
	}
	numbering := layoutQualityFlowNumberingSafety(pkg)
	var safe func(*splitMathElement) bool
	safe = func(node *splitMathElement) bool {
		if node == nil {
			return true
		}
		if node.Name.Space != splitMathWordNS || node.opaque || strings.TrimSpace(node.text) != "" {
			return false
		}
		if node.is(splitMathWordNS, "numPr") {
			id, level := layoutQualityChild(node, splitMathWordNS, "numId"), "0"
			if value := layoutQualityChild(node, splitMathWordNS, "ilvl"); value != nil {
				level = value.attr(splitMathWordNS, "val")
			}
			return id != nil && (id.attr(splitMathWordNS, "val") == "0" || numbering[id.attr(splitMathWordNS, "val")+":"+level])
		}
		if node.is(splitMathWordNS, "adjustRightInd") || node.is(splitMathWordNS, "bidi") || node.is(splitMathWordNS, "pageBreakBefore") {
			return len(node.children) == 0 && figureReservationOff(node.attr(splitMathWordNS, "val"))
		}
		if node.is(splitMathWordNS, "tabs") {
			for _, tab := range node.children {
				if !tab.is(splitMathWordNS, "tab") || len(tab.children) != 0 || strings.TrimSpace(tab.text) != "" {
					return false
				}
			}
			return true // Unused tab stops render no content in an otherwise empty paragraph.
		}
		if node.is(splitMathWordNS, "sectPr") {
			return layoutQualitySafe(node)
		}
		if node.Name.Local != "pPr" && node.Name.Local != "rPr" {
			return figurePlainProperties(node) || node.is(splitMathWordNS, "kern") && len(node.children) == 0
		}
		seen := map[string]bool{}
		for _, child := range node.children {
			if seen[child.Name.Local] || !safe(child) {
				return false
			}
			seen[child.Name.Local] = true
		}
		return true
	}
	defaults := layoutQualityChild(root, splitMathWordNS, "docDefaults")
	if !safe(layoutQualityChild(layoutQualityChild(defaults, splitMathWordNS, "pPrDefault"), splitMathWordNS, "pPr")) || !safe(layoutQualityChild(layoutQualityChild(defaults, splitMathWordNS, "rPrDefault"), splitMathWordNS, "rPr")) {
		return unsafe
	}
	styles := map[string]*splitMathElement{}
	defaultIDs := []string{}
	for _, style := range layoutQualityChildren(root, "style") {
		id := style.attr(splitMathWordNS, "styleId")
		if id == "" || styles[id] != nil {
			return unsafe
		}
		styles[id] = style
		if style.attr(splitMathWordNS, "type") == "paragraph" && figureReservationOn(style.attr(splitMathWordNS, "default")) {
			defaultIDs = append(defaultIDs, id)
		}
	}
	return func(paragraph *splitMathElement) bool {
		properties := layoutQualityChild(paragraph, splitMathWordNS, "pPr")
		if !safe(properties) {
			return false
		}
		for _, run := range layoutQualityChildren(paragraph, "r") {
			if !safe(layoutQualityChild(run, splitMathWordNS, "rPr")) {
				return false
			}
		}
		ids := defaultIDs
		if reference := layoutQualityChild(properties, splitMathWordNS, "pStyle"); reference != nil {
			ids = []string{reference.attr(splitMathWordNS, "val")}
		}
		for _, id := range ids {
			seen := map[string]bool{}
			for id != "" {
				style := styles[id]
				if style == nil || seen[id] || style.attr(splitMathWordNS, "type") != "paragraph" || !safe(layoutQualityChild(style, splitMathWordNS, "pPr")) || !safe(layoutQualityChild(style, splitMathWordNS, "rPr")) {
					return false
				}
				seen[id] = true
				id = ""
				if base := layoutQualityChild(style, splitMathWordNS, "basedOn"); base != nil {
					id = base.attr(splitMathWordNS, "val")
				}
			}
		}
		return true
	}
}

func layoutQualitySectionTailSpacing(raw string, paragraph *splitMathElement) ([]layoutQualityEdit, error) {
	const spacingXML = `<w:spacing w:line="20" w:lineRule="exact"/>`
	properties := layoutQualityChild(paragraph, splitMathWordNS, "pPr")
	if properties == nil {
		opening := raw[paragraph.start:paragraph.openEnd]
		if strings.HasSuffix(opening, "/>") {
			return []layoutQualityEdit{{paragraph.start, paragraph.end, strings.TrimSuffix(opening, "/>") + `><w:pPr>` + spacingXML + `</w:pPr></w:p>`}}, nil
		}
		return []layoutQualityEdit{{paragraph.openEnd, paragraph.openEnd, `<w:pPr>` + spacingXML + `</w:pPr>`}}, nil
	}
	spacing := layoutQualityChild(properties, splitMathWordNS, "spacing")
	if spacing == nil {
		opening := raw[properties.start:properties.openEnd]
		if strings.HasSuffix(opening, "/>") {
			return []layoutQualityEdit{{properties.start, properties.end, strings.TrimSuffix(opening, "/>") + `>` + spacingXML + `</w:pPr>`}}, nil
		}
		position := properties.closeStart
		for _, child := range properties.children {
			if child.is(splitMathWordNS, "ind") || child.is(splitMathWordNS, "jc") || child.is(splitMathWordNS, "rPr") || child.is(splitMathWordNS, "sectPr") || child.is(splitMathWordNS, "textAlignment") || child.is(splitMathWordNS, "contextualSpacing") {
				position = child.start
				break
			}
		}
		return []layoutQualityEdit{{position, position, spacingXML}}, nil
	}
	var edits []layoutQualityEdit
	missing := ""
	for _, attribute := range []struct{ name, value string }{{"line", "20"}, {"lineRule", "exact"}} {
		value := spacing.attr(splitMathWordNS, attribute.name)
		if value == attribute.value {
			continue
		}
		if value == "" {
			missing += ` w:` + attribute.name + `="` + attribute.value + `"`
			continue
		}
		edit, err := layoutQualityAttribute(raw, spacing, "w:"+attribute.name, attribute.value)
		if err != nil {
			return nil, err
		}
		edits = append(edits, edit)
	}
	if missing != "" {
		position := spacing.openEnd - 1
		if raw[position-1:position] == "/" {
			position--
		}
		edits = append(edits, layoutQualityEdit{position, position, missing})
	}
	return edits, nil
}
