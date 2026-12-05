package templateapply

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// LayoutQualityPlan is an optional, source-bound user supplement, not a school rule.
// The service validates SourceSHA256 before rebinding DocumentSHA256 after formatting.
type LayoutQualityPlan struct {
	Authority           string                          `json:"authority"`
	SourceSHA256        string                          `json:"source_sha256"`
	DocumentSHA256      string                          `json:"document_sha256"`
	MaxGroupHeightTwips int                             `json:"max_group_height_twips"`
	Tables              []LayoutQualityTable            `json:"tables,omitempty"`
	Paragraphs          []LayoutQualityParagraph        `json:"paragraphs,omitempty"`
	FlowParagraphs      []LayoutQualityFlowParagraph    `json:"flow_paragraphs,omitempty"`
	Figures             []LayoutQualityFigure           `json:"figures,omitempty"`
	SectionBlankTails   []LayoutQualitySectionBlankTail `json:"section_blank_tails,omitempty"`
}

// LayoutQualityTable selects unchanged cell topology beside a unique caption.
// LayoutSHA256 excludes absolute widths because role formatting may fit a table.
type LayoutQualityTable struct {
	Caption         string `json:"caption"`
	TextSHA256      string `json:"text_sha256"`
	LayoutSHA256    string `json:"layout_sha256"`
	RepeatHeader    bool   `json:"repeat_header,omitempty"`
	KeepTailRows    int    `json:"keep_tail_rows,omitempty"`
	KeepMergedLabel string `json:"keep_merged_label,omitempty"`
}

// LayoutQualityParagraph selects a final short paragraph in the conclusion.
type LayoutQualityParagraph struct {
	Role         string `json:"role"`
	Heading      string `json:"heading"`
	TextSHA256   string `json:"text_sha256"`
	WidowControl bool   `json:"widow_control"`
}

// LayoutQualityFigure changes presentation only; embedded media is never rewritten.
type LayoutQualityFigure struct {
	Caption             string `json:"caption"`
	MediaSHA256         string `json:"media_sha256"`
	ClearBottomCrop     bool   `json:"clear_bottom_crop,omitempty"`
	RestoreSourceAspect bool   `json:"restore_source_aspect,omitempty"`
	KeepWithCaption     bool   `json:"keep_with_caption,omitempty"`
}

// LayoutQualityChange records the number of changed properties, not a visual pass.
type LayoutQualityChange struct {
	Role     string `json:"role"`
	Selector string `json:"selector"`
	Property string `json:"property"`
	Count    int    `json:"count"`
}

type layoutQualityEdit struct {
	start, end int
	text       string
}

// ApplyLayoutQualityPlan validates the entire supplement before one atomic write.
// A successful edit still needs native pagination and independent visual review.
func ApplyLayoutQualityPlan(filename string, plan LayoutQualityPlan) ([]LayoutQualityChange, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read layout quality input: %w", err)
	}
	if plan.Authority != "user_requested_layout_quality" || !layoutQualityHash(plan.SourceSHA256) || !strings.EqualFold(plan.DocumentSHA256, layoutQualitySHA(data)) || plan.MaxGroupHeightTwips <= 0 {
		return nil, fmt.Errorf("layout quality plan lacks user authority or exact document binding")
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		return nil, fmt.Errorf("open layout quality input: %w", err)
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("layout quality input lacks word/document.xml")
	}
	raw := string(document)
	root, nodes, err := readSplitMathElements(raw)
	if err != nil {
		return nil, err
	}
	body := layoutQualityChild(root, splitMathWordNS, "body")
	if body == nil {
		return nil, fmt.Errorf("layout quality input lacks one Word body")
	}
	var edits []layoutQualityEdit
	var changes []LayoutQualityChange
	addChange := func(role, selector, property string, count int) {
		if count > 0 {
			for i := range changes {
				if changes[i].Role == role && changes[i].Selector == selector && changes[i].Property == property {
					changes[i].Count += count
					return
				}
			}
			changes = append(changes, LayoutQualityChange{Role: role, Selector: selector, Property: property, Count: count})
		}
	}
	seen := map[*splitMathElement]bool{}
	for _, target := range plan.Tables {
		index, caption, err := layoutQualityCaption(body, target.Caption)
		if err != nil || index+1 >= len(body.children) {
			return nil, fmt.Errorf("layout quality table caption %q is missing or ambiguous", target.Caption)
		}
		table := body.children[index+1]
		if !table.is(splitMathWordNS, "tbl") || seen[table] || !layoutQualitySafe(table) {
			return nil, fmt.Errorf("layout quality table %q has an unsafe or duplicate scope", target.Caption)
		}
		if !layoutQualityHash(target.TextSHA256) || layoutQualitySHA([]byte(splitMathText(table))) != target.TextSHA256 {
			return nil, fmt.Errorf("layout quality table %q content changed", target.Caption)
		}
		if layoutQualityTableSHA(table) != target.LayoutSHA256 {
			return nil, fmt.Errorf("layout quality table %q topology changed: got %s", target.Caption, layoutQualityTableSHA(table))
		}
		seen[table] = true
		rows := layoutQualityChildren(table, "tr")
		if len(rows) < 2 || target.KeepTailRows < 0 || target.KeepTailRows > len(rows) {
			return nil, fmt.Errorf("layout quality table %q has invalid row scope", target.Caption)
		}
		pageWidth, pageHeight, err := layoutQualityPageBounds(body, index+1)
		gridWidth := 0
		for _, column := range layoutQualityChildren(layoutQualityChild(table, splitMathWordNS, "tblGrid"), "gridCol") {
			width := layoutQualityInt(column, splitMathWordNS, "w")
			if width <= 0 {
				return nil, fmt.Errorf("layout quality table %q has an invalid grid", target.Caption)
			}
			gridWidth += width
		}
		if err != nil || plan.MaxGroupHeightTwips > pageHeight || gridWidth <= 0 || gridWidth > pageWidth {
			return nil, fmt.Errorf("layout quality table %q lacks explicit page-fit geometry", target.Caption)
		}
		if target.RepeatHeader {
			for _, cell := range layoutQualityChildren(rows[0], "tc") {
				if layoutQualityChild(layoutQualityChild(cell, splitMathWordNS, "tcPr"), splitMathWordNS, "vMerge") != nil {
					return nil, fmt.Errorf("layout quality table %q header is vertically merged", target.Caption)
				}
			}
			edit, changed := layoutQualityRowFlag(raw, rows[0], "tblHeader")
			if changed {
				edits = append(edits, edit)
				addChange("table", target.Caption, "repeat_header", 1)
			}
		}
		groups := [][2]int{}
		if target.KeepTailRows > 0 {
			groups = append(groups, [2]int{len(rows) - target.KeepTailRows, len(rows)})
		}
		if target.KeepMergedLabel != "" {
			start, end, err := layoutQualityMergedGroup(rows, target.KeepMergedLabel)
			if err != nil {
				return nil, err
			}
			// The full-width title row belongs to the first merged group.
			if start == 1 && len(layoutQualityChildren(rows[0], "tc")) == 1 {
				start = 0
			}
			groups = append(groups, [2]int{start, end})
		}
		protected := map[int]bool{}
		for _, group := range groups {
			if group[1]-group[0] > 12 || !layoutQualityGroupFits(rows[group[0]:group[1]], pageWidth, plan.MaxGroupHeightTwips) {
				return nil, fmt.Errorf("layout quality table %q group lacks a conservative page fit", target.Caption)
			}
			if group[0] == 0 {
				updated, changed := applyLegacyParagraphSpec(raw[caption.start:caption.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
				if changed {
					edits = append(edits, layoutQualityEdit{caption.start, caption.end, updated})
					addChange("table", target.Caption, "caption_keep_next", 1)
				}
			}
			for rowIndex := group[0]; rowIndex < group[1]; rowIndex++ {
				if protected[rowIndex] {
					return nil, fmt.Errorf("layout quality table %q has overlapping groups", target.Caption)
				}
				protected[rowIndex] = true
				edit, changed := layoutQualityRowFlag(raw, rows[rowIndex], "cantSplit")
				if changed {
					edits = append(edits, edit)
					addChange("table", target.Caption, "cant_split", 1)
				}
				for _, cell := range layoutQualityChildren(rows[rowIndex], "tc") {
					for _, paragraph := range layoutQualityChildren(cell, "p") {
						keep := rowIndex < group[1]-1
						updated, changed := applyLegacyParagraphSpec(raw[paragraph.start:paragraph.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: keep, KeepNextSet: true})
						if changed {
							edits = append(edits, layoutQualityEdit{paragraph.start, paragraph.end, updated})
							property := "keep_next"
							if !keep {
								property = "group_end_keep_next_false"
							}
							addChange("table", target.Caption, property, 1)
						}
					}
				}
			}
		}
	}
	tailEdits, tailChanges, err := layoutQualitySectionTailEdits(filename, raw, body, plan.SectionBlankTails, seen)
	if err != nil {
		return nil, err
	}
	edits = append(edits, tailEdits...)
	for _, change := range tailChanges {
		addChange(change.Role, change.Selector, change.Property, change.Count)
	}
	flowEdits, flowChanges, err := layoutQualityFlowEdits(filename, raw, body, plan.FlowParagraphs, plan.MaxGroupHeightTwips, seen)
	if err != nil {
		return nil, err
	}
	edits = append(edits, flowEdits...)
	for _, change := range flowChanges {
		addChange(change.Role, change.Selector, change.Property, change.Count)
	}
	for _, target := range plan.Paragraphs {
		index, _, err := layoutQualityCaption(body, target.Heading)
		if err != nil || target.Role != "conclusion_tail" || !target.WidowControl || !layoutQualityHash(target.TextSHA256) || !strings.Contains(strings.Join(strings.Fields(target.Heading), ""), "结论") {
			return nil, fmt.Errorf("layout quality conclusion role or heading is unsupported")
		}
		var matched, last *splitMathElement
		for _, node := range body.children[index+1:] {
			if node.is(splitMathWordNS, "p") && strings.TrimSpace(splitMathText(node)) != "" {
				last = node
			}
			if node.is(splitMathWordNS, "p") && layoutQualitySHA([]byte(splitMathText(node))) == target.TextSHA256 {
				if matched != nil {
					return nil, fmt.Errorf("layout quality conclusion target is ambiguous")
				}
				matched = node
			}
			if node.is(splitMathWordNS, "sectPr") || layoutQualityChild(layoutQualityChild(node, splitMathWordNS, "pPr"), splitMathWordNS, "sectPr") != nil {
				break
			}
		}
		if matched == nil || matched != last || seen[matched] || !layoutQualitySafe(matched) || utf8.RuneCountInString(splitMathText(matched)) > 500 {
			return nil, fmt.Errorf("layout quality conclusion target changed or is not short prose")
		}
		seen[matched] = true
		updated, changed := applyLegacyParagraphSpec(raw[matched.start:matched.end], ooxmlpatch.ParagraphPropertiesSpec{WidowControl: true, WidowControlSet: true})
		if changed {
			edits = append(edits, layoutQualityEdit{matched.start, matched.end, updated})
			addChange(target.Role, target.TextSHA256, "widow_control", 1)
		}
	}
	for _, target := range plan.Figures {
		figureEdits, err := layoutQualityFigureEdits(filename, raw, body, nodes, pkg, target, plan.MaxGroupHeightTwips)
		if err != nil {
			return nil, fmt.Errorf("layout quality figure %q: %w", target.Caption, err)
		}
		edits = append(edits, figureEdits...)
		property := "presentation_attributes"
		if target.KeepWithCaption {
			property = "keep_with_caption"
		}
		addChange("figure", target.Caption, property, len(figureEdits))
	}
	if len(edits) == 0 {
		return nil, nil
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	updated := raw
	previousStart := len(raw) + 1
	for _, edit := range edits {
		if edit.end > previousStart || edit.start == previousStart {
			return nil, fmt.Errorf("layout quality targets overlap")
		}
		updated = updated[:edit.start] + edit.text + updated[edit.end:]
		previousStart = edit.start
	}
	// Check figure chains again after all planned paragraph pagination is present.
	updatedRoot, updatedNodes, err := readSplitMathElements(updated)
	if err != nil {
		return nil, err
	}
	updatedBody := layoutQualityChild(updatedRoot, splitMathWordNS, "body")
	for _, target := range plan.Figures {
		if target.KeepWithCaption {
			remaining, err := layoutQualityFigureEdits(filename, updated, updatedBody, updatedNodes, pkg, target, plan.MaxGroupHeightTwips)
			if err != nil {
				return nil, fmt.Errorf("layout quality figure %q combined candidate: %w", target.Caption, err)
			}
			if len(remaining) != 0 {
				return nil, fmt.Errorf("layout quality figure pagination was not fully applied")
			}
		}
	}
	if err := pkg.Set("word/document.xml", []byte(updated)); err != nil {
		return nil, err
	}
	if err := layoutQualityCheckCurrentSHA(filename, plan.DocumentSHA256); err != nil {
		return nil, err
	}
	if err := pkg.Write(filename); err != nil {
		return nil, fmt.Errorf("write layout quality supplement: %w", err)
	}
	return changes, nil
}

func layoutQualitySHA(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func layoutQualityCheckCurrentSHA(filename, expected string) error {
	current, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("recheck layout quality input: %w", err)
	}
	if !strings.EqualFold(layoutQualitySHA(current), expected) {
		return fmt.Errorf("layout quality input changed before write")
	}
	return nil
}

func layoutQualityHash(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func layoutQualityChildren(parent *splitMathElement, local string) []*splitMathElement {
	var found []*splitMathElement
	if parent != nil {
		for _, child := range parent.children {
			if child.is(splitMathWordNS, local) {
				found = append(found, child)
			}
		}
	}
	return found
}

func layoutQualityChild(parent *splitMathElement, namespace, local string) *splitMathElement {
	if parent == nil {
		return nil
	}
	return figureChild(parent, namespace, local)
}

func layoutQualityCaption(body *splitMathElement, text string) (int, *splitMathElement, error) {
	index := -1
	for i, child := range body.children {
		if child.is(splitMathWordNS, "p") && splitMathText(child) == text {
			if index >= 0 || text == "" || !layoutQualitySafe(child) {
				return 0, nil, fmt.Errorf("layout quality caption is ambiguous or unsafe")
			}
			index = i
		}
	}
	if index < 0 {
		return 0, nil, fmt.Errorf("layout quality caption is absent")
	}
	return index, body.children[index], nil
}

func layoutQualitySafe(node *splitMathElement) bool {
	if node == nil || node.opaque || node.Name.Space != splitMathWordNS {
		return false
	}
	if node.Name.Space == splitMathWordNS {
		switch node.Name.Local {
		case "ins", "del", "moveFrom", "moveTo", "sdt", "txbxContent", "fldChar", "instrText", "fldSimple", "altChunk", "br", "cr", "drawing", "object", "pPrChange", "rPrChange", "tblPrChange", "trPrChange", "tcPrChange", "sectPrChange":
			return false
		case "p":
			if node.parent == nil || !node.parent.is(splitMathWordNS, "body") && !node.parent.is(splitMathWordNS, "tc") {
				return false
			}
		case "tab":
			if node.parent == nil || !node.parent.is(splitMathWordNS, "tabs") {
				return false
			}
		}
	}
	seen := map[string]bool{}
	for _, child := range node.children {
		if child.Name.Space == splitMathWordNS {
			switch child.Name.Local {
			case "pPr", "rPr", "trPr", "tcPr", "tblPr", "tblGrid", "pgSz", "pgMar", "sectPr", "tcW", "gridSpan", "vMerge", "trHeight":
				if seen[child.Name.Local] {
					return false
				}
				seen[child.Name.Local] = true
			}
		}
		if child.is(splitMathWordNS, "tbl") || !layoutQualitySafe(child) {
			return false
		}
	}
	return true
}

func layoutQualityTableSHA(table *splitMathElement) string {
	var fields []string
	values := func(tag string, node *splitMathElement, names ...string) {
		fields = append(fields, tag)
		for _, name := range names {
			value := ""
			if node != nil {
				value = node.attr(splitMathWordNS, name)
			}
			fields = append(fields, value)
		}
	}
	for range layoutQualityChildren(layoutQualityChild(table, splitMathWordNS, "tblGrid"), "gridCol") {
		values("col", nil)
	}
	for _, row := range layoutQualityChildren(table, "tr") {
		values("row", layoutQualityChild(layoutQualityChild(row, splitMathWordNS, "trPr"), splitMathWordNS, "trHeight"), "val", "hRule")
		for _, cell := range layoutQualityChildren(row, "tc") {
			pr := layoutQualityChild(cell, splitMathWordNS, "tcPr")
			values("cell", layoutQualityChild(pr, splitMathWordNS, "tcW"), "type")
			values("span", layoutQualityChild(pr, splitMathWordNS, "gridSpan"), "val")
			merge := layoutQualityChild(pr, splitMathWordNS, "vMerge")
			value := "absent"
			if merge != nil {
				value = merge.attr(splitMathWordNS, "val")
				if value == "" {
					value = "continue"
				}
			}
			fields = append(fields, "merge", value, "text", splitMathText(cell))
		}
	}
	return layoutQualitySHA([]byte(strings.Join(fields, "\x00")))
}

func layoutQualityRowFlag(raw string, row *splitMathElement, flag string) (layoutQualityEdit, bool) {
	pr := layoutQualityChild(row, splitMathWordNS, "trPr")
	if pr == nil {
		position := row.openEnd
		if exception := layoutQualityChild(row, splitMathWordNS, "tblPrEx"); exception != nil {
			position = exception.end
		}
		return layoutQualityEdit{position, position, "<w:trPr><w:" + flag + "/></w:trPr>"}, true
	}
	if opening := raw[pr.start:pr.openEnd]; strings.HasSuffix(opening, "/>") {
		return layoutQualityEdit{pr.start, pr.end, strings.TrimSuffix(opening, "/>") + "><w:" + flag + "/></w:trPr>"}, true
	}
	property := layoutQualityChild(pr, splitMathWordNS, flag)
	if property != nil {
		if value := property.attr(splitMathWordNS, "val"); value == "" || value == "1" || value == "true" || value == "on" {
			return layoutQualityEdit{}, false
		}
		return layoutQualityEdit{property.start, property.end, "<w:" + flag + "/>"}, true
	}
	position := pr.closeStart
	if flag == "cantSplit" {
		for _, child := range pr.children {
			if child.is(splitMathWordNS, "trHeight") || child.is(splitMathWordNS, "tblHeader") {
				position = child.start
				break
			}
		}
	}
	return layoutQualityEdit{position, position, "<w:" + flag + "/>"}, true
}

func layoutQualityMergedGroup(rows []*splitMathElement, label string) (int, int, error) {
	start, column := -1, -1
	for ri, row := range rows {
		for ci, cell := range layoutQualityChildren(row, "tc") {
			merge := layoutQualityChild(layoutQualityChild(cell, splitMathWordNS, "tcPr"), splitMathWordNS, "vMerge")
			if splitMathText(cell) == label && merge != nil && merge.attr(splitMathWordNS, "val") == "restart" {
				if start >= 0 {
					return 0, 0, fmt.Errorf("layout quality merged label is ambiguous")
				}
				start, column = ri, ci
			}
		}
	}
	if start < 0 {
		return 0, 0, fmt.Errorf("layout quality merged label is missing")
	}
	end := start + 1
	for end < len(rows) {
		cells := layoutQualityChildren(rows[end], "tc")
		if column >= len(cells) {
			break
		}
		merge := layoutQualityChild(layoutQualityChild(cells[column], splitMathWordNS, "tcPr"), splitMathWordNS, "vMerge")
		if merge == nil || merge.attr(splitMathWordNS, "val") == "restart" {
			break
		}
		if value := merge.attr(splitMathWordNS, "val"); value != "" && value != "continue" {
			return 0, 0, fmt.Errorf("layout quality merged label has an invalid continuation")
		}
		end++
	}
	if end == start+1 {
		return 0, 0, fmt.Errorf("layout quality merged label does not span rows")
	}
	return start, end, nil
}

func layoutQualityInt(node *splitMathElement, namespace, name string) int {
	if node == nil {
		return 0
	}
	value, _ := strconv.Atoi(node.attr(namespace, name))
	return value
}

func layoutQualityPageBounds(body *splitMathElement, index int) (int, int, error) {
	for _, block := range body.children[index:] {
		section := block
		if !section.is(splitMathWordNS, "sectPr") {
			section = layoutQualityChild(layoutQualityChild(block, splitMathWordNS, "pPr"), splitMathWordNS, "sectPr")
		}
		if section == nil {
			continue
		}
		size, margin := layoutQualityChild(section, splitMathWordNS, "pgSz"), layoutQualityChild(section, splitMathWordNS, "pgMar")
		width := layoutQualityInt(size, splitMathWordNS, "w") - layoutQualityInt(margin, splitMathWordNS, "left") - layoutQualityInt(margin, splitMathWordNS, "right")
		height := layoutQualityInt(size, splitMathWordNS, "h") - layoutQualityInt(margin, splitMathWordNS, "top") - layoutQualityInt(margin, splitMathWordNS, "bottom")
		if size == nil || margin == nil || width <= 0 || height <= 0 {
			break
		}
		return width, height, nil
	}
	return 0, 0, fmt.Errorf("layout quality target lacks explicit positive section geometry")
}

func layoutQualityGroupFits(rows []*splitMathElement, pageWidth, maxHeight int) bool {
	height := 400 // Caption/title safety reserve.
	for _, row := range rows {
		rowHeight := layoutQualityInt(layoutQualityChild(layoutQualityChild(row, splitMathWordNS, "trPr"), splitMathWordNS, "trHeight"), splitMathWordNS, "val")
		rowWidth := 0
		for _, cell := range layoutQualityChildren(row, "tc") {
			widthNode := layoutQualityChild(layoutQualityChild(cell, splitMathWordNS, "tcPr"), splitMathWordNS, "tcW")
			width := layoutQualityInt(widthNode, splitMathWordNS, "w")
			if widthNode == nil || widthNode.attr(splitMathWordNS, "type") != "dxa" || width <= 240 {
				return false
			}
			rowWidth += width
			cellHeight := 240
			for _, p := range layoutQualityChildren(cell, "p") {
				spacing := layoutQualityChild(layoutQualityChild(p, splitMathWordNS, "pPr"), splitMathWordNS, "spacing")
				line := max(600, layoutQualityInt(spacing, splitMathWordNS, "line"))
				// Full-width12pt glyphs and generous padding intentionally overestimate.
				lines := max(1, (utf8.RuneCountInString(splitMathText(p))*240+width-241)/(width-240))
				cellHeight += lines*line + layoutQualityInt(spacing, splitMathWordNS, "before") + layoutQualityInt(spacing, splitMathWordNS, "after")
			}
			rowHeight = max(rowHeight, cellHeight)
		}
		if rowWidth <= 0 || rowWidth > pageWidth {
			return false
		}
		height += rowHeight
		if height > maxHeight {
			return false
		}
	}
	return true
}

func layoutQualityFigureEdits(filename, raw string, body *splitMathElement, nodes []*splitMathElement, pkg *ooxmlpkg.DocxPackage, target LayoutQualityFigure, maxHeight int) ([]layoutQualityEdit, error) {
	if target.KeepWithCaption && (target.ClearBottomCrop || target.RestoreSourceAspect) {
		return nil, fmt.Errorf("layout quality figure pagination cannot mix with presentation edits")
	}
	index, caption, err := layoutQualityCaption(body, target.Caption)
	if err != nil || index == 0 || !layoutQualityHash(target.MediaSHA256) {
		return nil, fmt.Errorf("layout quality figure caption is missing or ambiguous")
	}
	picture := body.children[index-1]
	if !picture.is(splitMathWordNS, "p") {
		return nil, fmt.Errorf("layout quality figure lacks an adjacent picture paragraph")
	}
	var blip, crop, extent, transform *splitMathElement
	for _, node := range nodes {
		if node.start < picture.start || node.end > picture.end {
			continue
		}
		if node.opaque || node.is(splitMathWordNS, "ins") || node.is(splitMathWordNS, "del") || node.is(figureANS, "hlinkClick") {
			return nil, fmt.Errorf("layout quality figure has unsupported scopes")
		}
		switch {
		case node.is(figureANS, "blip"):
			if blip != nil || node.attr(figureRelNS, "link") != "" {
				return nil, fmt.Errorf("layout quality figure image is ambiguous")
			}
			blip = node
		case node.is(figureANS, "srcRect"):
			if crop != nil {
				return nil, fmt.Errorf("layout quality figure crop is ambiguous")
			}
			crop = node
		case node.is(figureWPNS, "extent"):
			if extent != nil {
				return nil, fmt.Errorf("layout quality figure extent is ambiguous")
			}
			extent = node
		case node.is(figureANS, "ext") && node.parent.is(figureANS, "xfrm"):
			if transform != nil {
				return nil, fmt.Errorf("layout quality figure transform is ambiguous")
			}
			transform = node
		}
	}
	if blip == nil || extent == nil || transform == nil {
		return nil, fmt.Errorf("layout quality figure lacks one complete raster drawing")
	}
	rels, ok := pkg.Get("word/_rels/document.xml.rels")
	if !ok {
		return nil, fmt.Errorf("layout quality figure relationships are missing")
	}
	var relationships struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(rels, &relationships); err != nil {
		return nil, fmt.Errorf("parse layout quality image relationships: %w", err)
	}
	member := ""
	for _, relation := range relationships.Items {
		if relation.ID == blip.attr(figureRelNS, "embed") {
			if member != "" || relation.Mode != "" || strings.Contains(relation.Target, "\\") {
				return nil, fmt.Errorf("layout quality figure relationship is unsafe")
			}
			member = path.Clean(path.Join("word", relation.Target))
		}
	}
	media, ok := pkg.Get(member)
	if !ok || !strings.HasPrefix(member, "word/media/") || layoutQualitySHA(media) != target.MediaSHA256 {
		return nil, fmt.Errorf("layout quality figure media binding changed")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(media))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return nil, fmt.Errorf("layout quality figure is not a supported raster")
	}
	if target.KeepWithCaption {
		return layoutQualityInlineCaptionEdits(filename, raw, body, picture, caption, extent, index, maxHeight)
	}
	var edits []layoutQualityEdit
	if target.ClearBottomCrop && crop != nil {
		bottom := layoutQualityInt(crop, "", "b")
		if bottom < 0 || bottom >= 100000 {
			return nil, fmt.Errorf("layout quality figure bottom crop is unsupported")
		}
		if bottom > 0 {
			edit, err := layoutQualityAttribute(raw, crop, "b", "0")
			if err != nil {
				return nil, err
			}
			edits = append(edits, edit)
		}
	}
	if target.RestoreSourceAspect {
		width := layoutQualityInt(extent, "", "cx")
		pageWidth, pageHeight, err := layoutQualityPageBounds(body, index-1)
		height := int((int64(width)*int64(config.Height) + int64(config.Width)/2) / int64(config.Width))
		if err != nil || width <= 0 || width > pageWidth*635 || height <= 0 || height > min(maxHeight, pageHeight)*635 || layoutQualityInt(transform, "", "cx") != width {
			return nil, fmt.Errorf("layout quality figure aspect lacks a page fit")
		}
		for _, node := range []*splitMathElement{extent, transform} {
			if layoutQualityInt(node, "", "cy") != height {
				edit, err := layoutQualityAttribute(raw, node, "cy", strconv.Itoa(height))
				if err != nil {
					return nil, err
				}
				edits = append(edits, edit)
			}
		}
	}
	return edits, nil
}

func layoutQualityInlineCaptionEdits(filename, raw string, body, picture, caption, extent *splitMathElement, index, maxHeight int) ([]layoutQualityEdit, error) {
	scoped := layoutQualityFlowScopes(body)
	if scoped[picture] || picture.externallyScoped || !figurePlainCaption(caption) || !layoutQualityFlowSafe(caption, scoped) {
		return nil, fmt.Errorf("layout quality figure pair has protected or unsupported paragraphs")
	}
	var drawing *splitMathElement
	for _, child := range picture.children {
		if child.is(splitMathWordNS, "pPr") && figurePlainProperties(child) {
			continue
		}
		if !child.is(splitMathWordNS, "r") || child.opaque || strings.TrimSpace(child.text) != "" {
			return nil, fmt.Errorf("layout quality figure picture paragraph is not plain")
		}
		for _, runChild := range child.children {
			if runChild.is(splitMathWordNS, "rPr") && figurePlainProperties(runChild) {
				continue
			}
			if runChild.is(splitMathWordNS, "lastRenderedPageBreak") && len(runChild.children) == 0 && strings.TrimSpace(runChild.text) == "" {
				continue
			}
			if !runChild.is(splitMathWordNS, "drawing") || drawing != nil {
				return nil, fmt.Errorf("layout quality figure picture paragraph is ambiguous")
			}
			drawing = runChild
		}
	}
	if drawing == nil || len(drawing.children) != 1 || !drawing.children[0].is(figureWPNS, "inline") {
		return nil, fmt.Errorf("layout quality figure requires one inline drawing")
	}
	styles, err := layoutQualityFlowStyles(filename, raw)
	if err != nil {
		return nil, err
	}
	geometrySafe := layoutQualityFlowGeometrySafety(filename)
	width, pageHeight, err := layoutQualityPageBounds(body, index-1)
	imageStyle, imageFound := styles[picture.start]
	captionStyle, captionFound := styles[caption.start]
	imageWidth, imageHeight := layoutQualityInt(extent, "", "cx"), layoutQualityInt(extent, "", "cy")
	horizontalSpec, horizontalFit := figureFlowGeometry(body, index-1, int64(imageWidth), imageStyle)
	captionHeight, captionFit := layoutQualityFlowParagraphHeight(caption, captionStyle, width)
	if err != nil || !imageFound || !captionFound || !geometrySafe(picture) || !geometrySafe(caption) || !horizontalFit || horizontalSpec.FirstLineTwipsSet || horizontalSpec.HangingTwipsSet || !captionFit || imageWidth <= 0 || imageHeight <= 0 || imageHeight > min(maxHeight, pageHeight)*635 {
		return nil, fmt.Errorf("layout quality figure pair lacks resolved page-fit geometry")
	}
	// Include image paragraph gaps and a full extra line above the caption estimate.
	values := map[string]int{}
	fields := reflect.ValueOf(imageStyle)
	for _, name := range []string{"Line", "BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines"} {
		value, evidence := fields.FieldByName(name).String(), imageStyle.PropertyEvidence[name]
		if value == "" && evidence.State == "unspecified" {
			continue
		}
		number, err := strconv.Atoi(value)
		if err != nil || number < 0 || number > 100000 || evidence.State != "resolved" || evidence.Value != value {
			return nil, fmt.Errorf("layout quality figure image spacing is unresolved")
		}
		values[name] = number
	}
	line := max(600, (imageHeight+634)/635)
	switch imageStyle.LineRule {
	case "exact", "atLeast":
		line = max(line, values["Line"])
	case "auto", "":
		line = max(line, (values["Line"]*line+239)/240)
	default:
		return nil, fmt.Errorf("layout quality figure image line rule is unsupported")
	}
	height := line + captionHeight + 600 + max(values["BeforeTwips"], (values["BeforeLines"]*line+99)/100) + max(values["AfterTwips"], (values["AfterLines"]*line+99)/100)
	// Existing incoming keep chains must also be finite, plain, and page-bounded.
	for previous := index - 2; previous >= 0; previous-- {
		node := body.children[previous]
		if node.is(splitMathWordNS, "bookmarkStart") || node.is(splitMathWordNS, "bookmarkEnd") {
			continue
		}
		if !node.is(splitMathWordNS, "p") {
			if node.is(splitMathWordNS, "tbl") {
				break
			}
			return nil, fmt.Errorf("layout quality figure incoming scope is unsupported")
		}
		style, found := styles[node.start]
		if !found || style.PropertyEvidence["KeepNext"].State == "unresolved" {
			return nil, fmt.Errorf("layout quality figure incoming pagination is unresolved")
		}
		keep := style.KeepNext
		if direct := layoutQualityChild(layoutQualityChild(node, splitMathWordNS, "pPr"), splitMathWordNS, "keepNext"); direct != nil {
			keep = direct.attr(splitMathWordNS, "val") == "" || figureReservationOn(direct.attr(splitMathWordNS, "val"))
		}
		if !keep {
			break
		}
		paragraphHeight, fits := layoutQualityFlowParagraphHeight(node, style, width)
		if index-previous > 12 || !fits || !layoutQualityFlowSafe(node, scoped) || !geometrySafe(node) {
			return nil, fmt.Errorf("layout quality figure incoming keep chain is unsupported")
		}
		height += paragraphHeight
	}
	if height > min(maxHeight, pageHeight) || !figureReservationFitsPage(body, index-1, 0, int64(imageWidth), int64(height)) {
		return nil, fmt.Errorf("layout quality figure pair lacks a conservative page fit")
	}
	var edits []layoutQualityEdit
	for _, paragraph := range []*splitMathElement{picture, caption} {
		updated, changed := applyLegacyParagraphSpec(raw[paragraph.start:paragraph.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: paragraph == picture, KeepNextSet: true})
		if changed {
			edits = append(edits, layoutQualityEdit{paragraph.start, paragraph.end, updated})
		}
	}
	return edits, nil
}

func layoutQualityAttribute(raw string, node *splitMathElement, name, value string) (layoutQualityEdit, error) {
	opening := raw[node.start:node.openEnd]
	for _, match := range figureOpeningAttribute.FindAllStringSubmatchIndex(opening, -1) {
		if opening[match[2]:match[3]] == name {
			return layoutQualityEdit{node.start + match[4] + 1, node.start + match[5] - 1, value}, nil
		}
	}
	return layoutQualityEdit{}, fmt.Errorf("layout quality drawing lacks %s", name)
}
