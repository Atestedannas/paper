package templateapply

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// LayoutQualityFlowParagraph selects one unchanged paragraph in a trusted heading context.
// The service validates the source semantic role before rebinding the candidate hash.
type LayoutQualityFlowParagraph struct {
	Role             string `json:"role"`
	ContextHeading   string `json:"context_heading"`
	TextSHA256       string `json:"text_sha256"` // SHA-256 of frozen AST visible text, with edge whitespace trimmed.
	KeepNext         bool   `json:"keep_next,omitempty"`
	KeepLines        bool   `json:"keep_lines,omitempty"`
	PreventWordSplit bool   `json:"prevent_word_split,omitempty"`
}

func layoutQualityFlowEdits(filename, raw string, body *splitMathElement, targets []LayoutQualityFlowParagraph, maxHeight int, seen map[*splitMathElement]bool) ([]layoutQualityEdit, []LayoutQualityChange, error) {
	if len(targets) == 0 {
		return nil, nil, nil
	}
	if len(targets) > 128 {
		return nil, nil, fmt.Errorf("layout quality flow has too many targets")
	}
	var edits []layoutQualityEdit
	var changes []LayoutQualityChange
	selected := map[*splitMathElement]bool{}
	selectors := map[*splitMathElement]LayoutQualityFlowParagraph{}
	scoped := layoutQualityFlowScopes(body)
	styles, err := layoutQualityFlowStyles(filename, raw)
	if err != nil {
		return nil, nil, err
	}
	outline := func(node *splitMathElement) int {
		if level := layoutQualityFlowOutline(node); level >= 0 {
			return level
		}
		style := styles[node.start]
		level, err := strconv.Atoi(style.OutlineLevel)
		if err == nil && style.PropertyEvidence["OutlineLevel"].State == "resolved" && level >= 0 && level <= 8 {
			return level
		}
		return -1
	}
	for _, target := range targets {
		if target.Role != "body_heading" && target.Role != "body_label" && target.Role != "references_entry" || !layoutQualityHash(target.TextSHA256) || !target.KeepNext && !target.KeepLines && !target.PreventWordSplit {
			return nil, nil, fmt.Errorf("layout quality flow role, hash or properties are unsupported")
		}
		if target.PreventWordSplit && target.Role != "references_entry" {
			return nil, nil, fmt.Errorf("layout quality flow word splitting requires a references entry")
		}
		index, context := -1, (*splitMathElement)(nil)
		for i, node := range body.children {
			if node.is(splitMathWordNS, "p") && strings.TrimSpace(splitMathText(node)) == strings.TrimSpace(target.ContextHeading) {
				if context != nil {
					return nil, nil, fmt.Errorf("layout quality flow context %q is ambiguous", target.ContextHeading)
				}
				index, context = i, node
			}
		}
		if strings.TrimSpace(target.ContextHeading) == "" || !layoutQualityFlowSafe(context, scoped) {
			return nil, nil, fmt.Errorf("layout quality flow context %q is missing, ambiguous or unsafe", target.ContextHeading)
		}
		end := len(body.children)
		level := outline(context)
		for i := index + 1; i < len(body.children); i++ {
			node := body.children[i]
			if node.is(splitMathWordNS, "sectPr") {
				end = i
				break
			}
			if nextLevel := outline(node); level >= 0 && nextLevel >= 0 && nextLevel <= level {
				end = i
				break
			}
			if layoutQualityChild(layoutQualityChild(node, splitMathWordNS, "pPr"), splitMathWordNS, "sectPr") != nil {
				end = i + 1
				break
			}
		}
		var matched *splitMathElement
		for _, node := range body.children[index:end] {
			// Frozen source roles use the AST's edge-trimmed text; the XML bytes remain unchanged.
			if node.is(splitMathWordNS, "p") && layoutQualitySHA([]byte(strings.TrimSpace(splitMathText(node)))) == target.TextSHA256 {
				if matched != nil {
					return nil, nil, fmt.Errorf("layout quality flow target is ambiguous in %q", target.ContextHeading)
				}
				matched = node
			}
		}
		_, duplicate := selected[matched]
		if matched == nil || seen[matched] || duplicate || !layoutQualityFlowSafe(matched, scoped) {
			return nil, nil, fmt.Errorf("layout quality flow target is changed, unsafe or duplicated in %q", target.ContextHeading)
		}
		text := splitMathText(matched)
		length := utf8.RuneCountInString(text)
		if strings.TrimSpace(text) == "" || length > 1000 || (target.KeepNext || target.KeepLines) && length > 100 {
			return nil, nil, fmt.Errorf("layout quality flow target is not short prose")
		}
		selected[matched] = target.KeepNext
		selectors[matched] = target
		fragment := raw[matched.start:matched.end]
		if _, _, valid := ooxmlpkg.LegacyParagraphTargetRange(fragment); !valid {
			return nil, nil, fmt.Errorf("layout quality flow target uses unsupported paragraph XML")
		}
		updated := fragment
		if target.PreventWordSplit {
			updated, err = layoutQualityFlowWordWrap(raw, matched)
			if err != nil {
				return nil, nil, err
			}
			if updated != fragment {
				changes = append(changes, LayoutQualityChange{Role: target.Role, Selector: target.TextSHA256, Property: "prevent_word_split", Count: 1})
			}
		}
		for _, property := range []struct {
			name    string
			enabled bool
			spec    ooxmlpatch.ParagraphPropertiesSpec
		}{
			{"keep_next", target.KeepNext, ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true}},
			{"keep_lines", target.KeepLines, ooxmlpatch.ParagraphPropertiesSpec{KeepLines: true, KeepLinesSet: true}},
		} {
			if property.enabled {
				var changed bool
				updated, changed = applyLegacyParagraphSpec(updated, property.spec)
				if changed {
					changes = append(changes, LayoutQualityChange{Role: target.Role, Selector: target.TextSHA256, Property: property.name, Count: 1})
				}
			}
		}
		if updated != fragment {
			edits = append(edits, layoutQualityEdit{matched.start, matched.end, updated})
		}
	}
	bridged := map[*splitMathElement]bool{}
	for i, node := range body.children {
		if !selected[node] {
			continue
		}
		blanks := 0
		for _, next := range body.children[i+1:] {
			if next.is(splitMathWordNS, "tbl") || figureContainsDrawing(next) || strings.TrimSpace(splitMathText(next)) != "" {
				break
			}
			blanks++
			if blanks > 3 || seen[next] || !layoutQualityFlowSafe(next, scoped) || !figurePlainBlank(next) {
				return nil, nil, fmt.Errorf("layout quality flow empty bridge after %q is unsafe or exceeds three paragraphs", splitMathText(node))
			}
			bridged[next] = true
			updated, changed := applyLegacyParagraphSpec(raw[next.start:next.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
			if changed {
				edits = append(edits, layoutQualityEdit{next.start, next.end, updated})
				target := selectors[node]
				changes = append(changes, LayoutQualityChange{Role: target.Role, Selector: target.TextSHA256, Property: "bridge_keep_next", Count: 1})
			}
		}
	}
	if err := layoutQualityFlowChainSafety(filename, body, styles, selected, bridged, scoped, maxHeight); err != nil {
		return nil, nil, err
	}
	for node := range selected {
		seen[node] = true
	}
	return edits, changes, nil
}

func layoutQualityFlowOutline(node *splitMathElement) int {
	if !node.is(splitMathWordNS, "p") {
		return -1
	}
	level := layoutQualityChild(layoutQualityChild(node, splitMathWordNS, "pPr"), splitMathWordNS, "outlineLvl")
	if level == nil {
		return -1
	}
	value, err := strconv.Atoi(level.attr(splitMathWordNS, "val"))
	if err != nil || value < 0 || value > 8 {
		return -1
	}
	return value
}

func layoutQualityFlowSafe(paragraph *splitMathElement, scoped map[*splitMathElement]bool) bool {
	if paragraph == nil || scoped[paragraph] || paragraph.parent == nil || !paragraph.parent.is(splitMathWordNS, "body") || !layoutQualitySafe(paragraph) {
		return false
	}
	properties := layoutQualityChild(paragraph, splitMathWordNS, "pPr")
	if layoutQualityChild(properties, splitMathWordNS, "sectPr") != nil {
		return false
	}
	for _, name := range []string{"keepNext", "keepLines", "wordWrap", "outlineLvl", "pStyle"} {
		if len(layoutQualityChildren(properties, name)) > 1 {
			return false
		}
	}
	for _, name := range []string{"keepNext", "keepLines", "wordWrap"} {
		property := layoutQualityChild(properties, splitMathWordNS, name)
		if property == nil {
			continue
		}
		if len(property.children) != 0 || strings.TrimSpace(property.text) != "" {
			return false
		}
		for _, attribute := range property.Attr {
			if attribute.Name.Space != splitMathWordNS || attribute.Name.Local != "val" || attribute.Value != "" && !figureReservationOn(attribute.Value) && !figureReservationOff(attribute.Value) {
				return false
			}
		}
	}
	var safe func(*splitMathElement) bool
	safe = func(node *splitMathElement) bool {
		if node.is(splitMathWordNS, "hyperlink") || node.is(splitMathWordNS, "pict") || node.is(splitMathWordNS, "commentReference") || node.Name.Local != "t" && strings.TrimSpace(node.text) != "" {
			return false
		}
		for _, child := range node.children {
			if !safe(child) {
				return false
			}
		}
		return true
	}
	return safe(paragraph)
}

// Ordinary bookmark ranges are preserved; only fields and protected/change ranges block flow edits.
func layoutQualityFlowScopes(body *splitMathElement) map[*splitMathElement]bool {
	unsafe := map[*splitMathElement]bool{}
	active := map[string]bool{}
	fields, malformed := 0, false
	var visit func(*splitMathElement, *splitMathElement)
	visit = func(node, paragraph *splitMathElement) {
		if node.is(splitMathWordNS, "p") {
			paragraph = node
			if fields != 0 || len(active) != 0 {
				unsafe[paragraph] = true
			}
		}
		if node.is(splitMathWordNS, "fldChar") {
			unsafe[paragraph] = true
			switch node.attr(splitMathWordNS, "fldCharType") {
			case "begin":
				fields++
			case "end":
				fields--
				malformed = malformed || fields < 0
			}
		}
		start, end := false, false
		if node.Name.Space == splitMathWordNS {
			switch node.Name.Local {
			case "commentRangeStart", "permStart", "moveFromRangeStart", "moveToRangeStart", "customXmlInsRangeStart", "customXmlDelRangeStart", "customXmlMoveFromRangeStart", "customXmlMoveToRangeStart":
				start = true
			case "commentRangeEnd", "permEnd", "moveFromRangeEnd", "moveToRangeEnd", "customXmlInsRangeEnd", "customXmlDelRangeEnd", "customXmlMoveFromRangeEnd", "customXmlMoveToRangeEnd":
				end = true
			}
		}
		if start || end {
			unsafe[paragraph] = true
			id := node.attr(splitMathWordNS, "id")
			key := strings.TrimSuffix(strings.TrimSuffix(node.Name.Local, "Start"), "End") + ":" + id
			malformed = malformed || id == "" || start && active[key] || end && !active[key]
			if start {
				active[key] = true
			} else {
				delete(active, key)
			}
		}
		for _, child := range node.children {
			visit(child, paragraph)
		}
	}
	visit(body, nil)
	if malformed || fields != 0 || len(active) != 0 {
		for _, node := range body.children {
			unsafe[node] = true
		}
	}
	return unsafe
}

func layoutQualityFlowStyles(filename, raw string) (map[int]templateprofile.StyleRule, error) {
	styles, err := templateprofile.ResolveDocumentEffectiveStyles(filename)
	if err != nil {
		return nil, fmt.Errorf("resolve layout quality flow inheritance: %w", err)
	}
	byStart := map[int]templateprofile.StyleRule{}
	for index, span := range templateProfileDocElementPattern.FindAllStringIndex(raw, -1) {
		start, end, valid := ooxmlpkg.LegacyParagraphTargetRange(raw[span[0]:span[1]])
		if style, found := styles[index]; valid && found && end == span[1]-span[0] {
			byStart[span[0]+start] = style
		}
	}
	return byStart, nil
}

func layoutQualityFlowChainSafety(filename string, body *splitMathElement, styles map[int]templateprofile.StyleRule, selected, bridged, scoped map[*splitMathElement]bool, maxHeight int) error {
	geometrySafe := layoutQualityFlowGeometrySafety(filename)
	count, added, start := 0, 0, 0
	impacted, unresolved := false, false
	selector := ""
	check := func(end int) error {
		if impacted && (added > 4 || unresolved || count > 12 || count > 4 && !layoutQualityFlowGroupFits(body, start, end, styles, scoped, geometrySafe, maxHeight)) {
			return fmt.Errorf("layout quality flow effective keep-next group at %q has %d nonempty paragraphs, %d new selected flags or lacks a safe height bound", selector, count, added)
		}
		return nil
	}
	for i, node := range body.children {
		if node.is(splitMathWordNS, "bookmarkStart") || node.is(splitMathWordNS, "bookmarkEnd") {
			continue // Body-level bookmark markers do not terminate a native keep-next chain.
		}
		if node.Name.Space == splitMathWordNS && (node.Name.Local == "permStart" || node.Name.Local == "permEnd" || strings.HasSuffix(node.Name.Local, "RangeStart") || strings.HasSuffix(node.Name.Local, "RangeEnd")) {
			unresolved = true // Closed protected ranges between paragraphs cannot hide an inherited chain prefix.
			continue
		}
		if node.is(splitMathWordNS, "p") {
			style, found := styles[node.start]
			keep := style.KeepNext
			unknown := !found && !figurePlainBlank(node) || style.PropertyEvidence["KeepNext"].State == "unresolved"
			if selected[node] || bridged[node] {
				if selected[node] && (!keep || unknown) {
					added++
				}
				keep, impacted, unknown = true, true, false
				if selector == "" && selected[node] {
					selector = splitMathText(node)
				}
			}
			if strings.TrimSpace(splitMathText(node)) != "" || figureContainsDrawing(node) {
				count++
			}
			unresolved = unresolved || unknown
			if keep && layoutQualityChild(layoutQualityChild(node, splitMathWordNS, "pPr"), splitMathWordNS, "sectPr") == nil {
				continue
			}
		}
		if err := check(i + 1); err != nil {
			return err
		}
		count, added, start = 0, 0, i+1
		impacted, unresolved = false, false
		selector = ""
	}
	return check(len(body.children))
}

// Larger inherited groups require a conservative bound; native pagination and visual review remain mandatory.
func layoutQualityFlowGroupFits(body *splitMathElement, start, end int, styles map[int]templateprofile.StyleRule, scoped map[*splitMathElement]bool, geometrySafe func(*splitMathElement) bool, maxHeight int) bool {
	section := figureGoverningSection(body, start)
	if section == nil {
		return false
	}
	if bidi := layoutQualityChild(section, splitMathWordNS, "bidi"); bidi != nil && !figureReservationOff(bidi.attr(splitMathWordNS, "val")) {
		return false
	}
	if direction := layoutQualityChild(section, splitMathWordNS, "textDirection"); direction != nil && direction.attr(splitMathWordNS, "val") != "lrTb" {
		return false
	}
	if columns := layoutQualityChild(section, splitMathWordNS, "cols"); columns != nil && (len(columns.children) != 0 || columns.attr(splitMathWordNS, "num") != "" && columns.attr(splitMathWordNS, "num") != "1") {
		return false
	}
	width, pageHeight, err := layoutQualityPageBounds(body, start)
	if err != nil {
		return false
	}
	for _, name := range []string{"left", "right", "top", "bottom", "gutter"} {
		value := layoutQualityChild(section, splitMathWordNS, "pgMar").attr(splitMathWordNS, name)
		if name == "gutter" && value == "" {
			continue
		}
		margin, err := strconv.Atoi(value)
		if err != nil || margin < 0 {
			return false
		}
	}
	if grid := layoutQualityChild(section, splitMathWordNS, "docGrid"); grid != nil && grid.attr(splitMathWordNS, "type") != "default" {
		if grid.attr(splitMathWordNS, "type") != "lines" || grid.attr(splitMathWordNS, "charSpace") != "" && grid.attr(splitMathWordNS, "charSpace") != "0" {
			return false
		}
		pitch, err := strconv.Atoi(grid.attr(splitMathWordNS, "linePitch"))
		if err != nil || pitch <= 0 || pitch > 600 {
			return false
		}
	}
	width -= layoutQualityInt(layoutQualityChild(section, splitMathWordNS, "pgMar"), splitMathWordNS, "gutter")
	height := 400
	for _, node := range body.children[start:end] {
		style, found := styles[node.start]
		if !found || !layoutQualityFlowSafe(node, scoped) || !geometrySafe(node) {
			return false
		}
		paragraphHeight, ok := layoutQualityFlowParagraphHeight(node, style, width)
		if !ok {
			return false
		}
		height += paragraphHeight
		if height > min(maxHeight, pageHeight) {
			return false
		}
	}
	return true
}

func layoutQualityFlowParagraphHeight(node *splitMathElement, style templateprofile.StyleRule, pageWidth int) (int, bool) {
	font := 0
	for _, run := range style.RunStyles {
		size, err := strconv.Atoi(run.Style.FontSizeHalfPt)
		if err != nil || size <= 0 || size > 72 || run.FontScope != "" || run.Style.PropertyEvidence["FontSizeHalfPt"].State != "resolved" {
			return 0, false
		}
		for _, name := range []string{"FontASCII", "FontHAnsi", "FontEastAsia"} {
			if templateprofile.FontSlotApplies(name, run.Text) && run.Style.PropertyEvidence[name].State != "resolved" {
				return 0, false
			}
		}
		font = max(font, size*10)
	}
	if font == 0 {
		return 0, false
	}
	values := map[string]int{}
	fields := reflect.ValueOf(style)
	for _, name := range []string{"Line", "BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines", "LeftTwips", "RightTwips", "FirstLineTwips", "HangingTwips", "LeftChars", "RightChars", "FirstLineChars", "HangingChars"} {
		value, evidence := fields.FieldByName(name).String(), style.PropertyEvidence[name]
		if value == "" && evidence.State == "unspecified" {
			continue
		}
		number, err := strconv.Atoi(value)
		if err != nil || number < 0 || number > 100000 || evidence.State != "resolved" || evidence.Value != value && evidence.Source != "numbering_level" {
			return 0, false
		}
		values[name] = number
	}
	line := max(600, (font*3+1)/2)
	if style.LineRule != "" && values["Line"] == 0 {
		return 0, false
	}
	switch style.LineRule {
	case "exact", "atLeast":
		line = max(line, values["Line"])
	case "auto", "":
		line = max(line, (values["Line"]*line+239)/240)
	default:
		return 0, false
	}
	if evidence := style.PropertyEvidence["LineRule"]; evidence.State != "resolved" && evidence.State != "unspecified" {
		return 0, false
	}
	width := pageWidth - 240
	for _, name := range []string{"Left", "Right", "FirstLine", "Hanging"} {
		width -= max(values[name+"Twips"], (values[name+"Chars"]*font+99)/100)
	}
	if width < max(1440, font*4) {
		return 0, false
	}
	text := splitMathText(node)
	lines := max(1, (utf8.RuneCountInString(text)*max(240, font)+width-1)/width)
	if len(strings.Fields(text)) > 1 {
		lines *= 2 // Word wrapping can leave unused space at a line end.
	}
	before := max(values["BeforeTwips"], (values["BeforeLines"]*line+99)/100)
	after := max(values["AfterTwips"], (values["AfterLines"]*line+99)/100)
	return lines*line + before + after, true
}

// Check only the selected style ancestry, including properties outside the effective resolver's geometry fields.
func layoutQualityFlowGeometrySafety(filename string) func(*splitMathElement) bool {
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
	styles, defaultID, defaults := map[string]*splitMathElement{}, "", 0
	numberingSafe := layoutQualityFlowNumberingSafety(pkg)
	for _, style := range layoutQualityChildren(root, "style") {
		id := style.attr(splitMathWordNS, "styleId")
		if id == "" || styles[id] != nil {
			return unsafe
		}
		styles[id] = style
		if style.attr(splitMathWordNS, "type") == "paragraph" && figureReservationOn(style.attr(splitMathWordNS, "default")) {
			defaults++
			defaultID = id
		}
	}
	var safe func(*splitMathElement) bool
	safe = func(node *splitMathElement) bool {
		if node == nil {
			return true
		}
		if node.Name.Space == splitMathWordNS {
			switch node.Name.Local {
			case "framePr", "textDirection", "mirrorIndents", "adjustRightInd", "fitText", "w", "position", "vertAlign", "tabs", "rStyle", "footnoteReference", "endnoteReference", "ptab", "sym":
				return false
			case "bidi", "pageBreakBefore":
				return figureReservationOff(node.attr(splitMathWordNS, "val"))
			case "numPr":
				id := layoutQualityChild(node, splitMathWordNS, "numId")
				level := "0"
				if value := layoutQualityChild(node, splitMathWordNS, "ilvl"); value != nil {
					level = value.attr(splitMathWordNS, "val")
				}
				return id != nil && (id.attr(splitMathWordNS, "val") == "0" || numberingSafe[id.attr(splitMathWordNS, "val")+":"+level])
			case "spacing":
				if node.parent != nil && node.parent.is(splitMathWordNS, "rPr") {
					return false
				}
				if value := node.attr(splitMathWordNS, "line"); value != "" {
					line, err := strconv.Atoi(value)
					mode := node.attr(splitMathWordNS, "lineRule")
					if err != nil || line <= 0 || (mode == "auto" || mode == "") && (line < 60 || line > 1200) {
						return false
					}
				}
				for _, name := range []string{"beforeAutospacing", "afterAutospacing"} {
					if value := node.attr(splitMathWordNS, name); value != "" && !figureReservationOff(value) {
						return false
					}
				}
			}
		}
		for _, child := range node.children {
			if !safe(child) {
				return false
			}
		}
		return true
	}
	if !safe(layoutQualityChild(root, splitMathWordNS, "docDefaults")) {
		return unsafe
	}
	return func(paragraph *splitMathElement) bool {
		if !safe(paragraph) {
			return false
		}
		id := defaultID
		if reference := layoutQualityChild(layoutQualityChild(paragraph, splitMathWordNS, "pPr"), splitMathWordNS, "pStyle"); reference != nil {
			id = reference.attr(splitMathWordNS, "val")
		} else if defaults > 1 {
			return false
		}
		seen := map[string]bool{}
		for id != "" {
			style := styles[id]
			if style == nil || seen[id] || !safe(layoutQualityChild(style, splitMathWordNS, "pPr")) || !safe(layoutQualityChild(style, splitMathWordNS, "rPr")) {
				return false
			}
			seen[id] = true
			id = ""
			if base := layoutQualityChild(style, splitMathWordNS, "basedOn"); base != nil {
				id = base.attr(splitMathWordNS, "val")
			}
		}
		return true
	}
}

// A non-rendering numbering definition may supply only zero offsets; visible list labels remain outside plain-prose estimates.
func layoutQualityFlowNumberingSafety(pkg *ooxmlpkg.DocxPackage) map[string]bool {
	result := map[string]bool{}
	data, found := pkg.Get("word/numbering.xml")
	if !found {
		return result
	}
	root, _, err := readSplitMathElements(string(data))
	if err != nil || root == nil || !root.is(splitMathWordNS, "numbering") {
		return result
	}
	levels := map[string]bool{}
	abstracts := map[string]bool{}
	validID := func(value string, minimum, maximum int) bool {
		number, err := strconv.Atoi(value)
		return err == nil && number >= minimum && number <= maximum && strconv.Itoa(number) == value
	}
	for _, abstract := range layoutQualityChildren(root, "abstractNum") {
		id := abstract.attr(splitMathWordNS, "abstractNumId")
		if !validID(id, 0, 2147483647) || abstracts[id] || len(layoutQualityChildren(abstract, "numStyleLink")) != 0 || len(layoutQualityChildren(abstract, "styleLink")) != 0 {
			return result
		}
		abstracts[id] = true
		for _, level := range layoutQualityChildren(abstract, "lvl") {
			if !validID(level.attr(splitMathWordNS, "ilvl"), 0, 8) {
				return result
			}
			format, text, suffix := layoutQualityChild(level, splitMathWordNS, "numFmt"), layoutQualityChild(level, splitMathWordNS, "lvlText"), layoutQualityChild(level, splitMathWordNS, "suff")
			safe := format != nil && format.attr(splitMathWordNS, "val") == "none" && text != nil && text.attr(splitMathWordNS, "val") == "" && suffix != nil && suffix.attr(splitMathWordNS, "val") == "nothing"
			for _, name := range []string{"numFmt", "lvlText", "suff", "pPr"} {
				safe = safe && len(layoutQualityChildren(level, name)) <= 1
			}
			if properties := layoutQualityChild(level, splitMathWordNS, "pPr"); properties != nil {
				for _, property := range properties.children {
					safe = safe && property.Name.Space == splitMathWordNS && !property.opaque && strings.TrimSpace(property.text) == ""
					switch property.Name.Local {
					case "ind":
						for _, attribute := range property.Attr {
							safe = safe && attribute.Name.Space == splitMathWordNS && attribute.Value == "0"
						}
					case "tabs":
						for _, tab := range property.children {
							safe = safe && tab.is(splitMathWordNS, "tab") && tab.attr(splitMathWordNS, "val") == "num" && tab.attr(splitMathWordNS, "pos") == "0"
						}
					default:
						safe = false
					}
				}
			}
			key := abstract.attr(splitMathWordNS, "abstractNumId") + ":" + level.attr(splitMathWordNS, "ilvl")
			if _, duplicate := levels[key]; duplicate {
				return result
			}
			levels[key] = safe
		}
	}
	seen := map[string]bool{}
	for _, number := range layoutQualityChildren(root, "num") {
		id := number.attr(splitMathWordNS, "numId")
		if !validID(id, 1, 2147483647) || seen[id] {
			return map[string]bool{}
		}
		seen[id] = true
		if len(number.children) != 1 || !number.children[0].is(splitMathWordNS, "abstractNumId") {
			continue
		}
		if !abstracts[number.children[0].attr(splitMathWordNS, "val")] {
			return map[string]bool{}
		}
		for level := 0; level < 9; level++ {
			key := strconv.Itoa(level)
			result[id+":"+key] = levels[number.children[0].attr(splitMathWordNS, "val")+":"+key]
		}
	}
	return result
}

func layoutQualityFlowWordWrap(raw string, paragraph *splitMathElement) (string, error) {
	const flag = `<w:wordWrap w:val="1"/>`
	properties := layoutQualityChild(paragraph, splitMathWordNS, "pPr")
	if properties == nil {
		return raw[paragraph.start:paragraph.openEnd] + `<w:pPr>` + flag + `</w:pPr>` + raw[paragraph.openEnd:paragraph.end], nil
	}
	if !strings.HasPrefix(raw[properties.start:properties.openEnd], "<w:pPr") {
		return "", fmt.Errorf("layout quality flow uses unsupported property XML")
	}
	var updated string
	if wrap := layoutQualityChild(properties, splitMathWordNS, "wordWrap"); wrap != nil {
		updated = raw[properties.start:wrap.start] + flag + raw[wrap.end:properties.end]
	} else if opening := raw[properties.start:properties.openEnd]; strings.HasSuffix(opening, "/>") {
		updated = strings.TrimSuffix(opening, "/>") + `>` + flag + `</w:pPr>`
	} else {
		updated = raw[properties.start:properties.closeStart] + flag + raw[properties.closeStart:properties.end]
	}
	ordered, _, err := ooxmlpkg.RepairPropertyBlock([]byte(updated), "pPr")
	if err != nil {
		return "", fmt.Errorf("order layout quality word-wrap property: %w", err)
	}
	// OOXML's off example allows character splitting; native probes confirm on prevents it.
	return raw[paragraph.start:properties.start] + string(ordered) + raw[properties.end:paragraph.end], nil
}
