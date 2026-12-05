package templateapply

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const (
	figureWPNS  = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	figureANS   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	figurePicNS = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	figureRelNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
)

var figureOpeningAttribute = regexp.MustCompile(`\s+([A-Za-z_][A-Za-z0-9_.:-]*)\s*=\s*("[^"]*"|'[^']*')`)

// applyFigureCaptionsBelow changes only an unscoped, unique, plain caption and
// its adjacent single wrapNone picture. Complex/alternate objects remain review.
func applyFigureCaptionsBelow(raw string, profile *templateprofile.Profile, assignments []roleclassify.Assignment, styles figureLayoutStyles) (string, int) {
	if profile == nil || profile.RulePack.FigureCaptionPosition != "below" {
		return raw, 0
	}
	root, nodes, err := readSplitMathElements(raw)
	if err != nil || root == nil || !root.is(splitMathWordNS, "document") {
		return raw, 0
	}
	figureProtectRangeScopes(nodes)
	body := figureChild(root, splitMathWordNS, "body")
	if body == nil {
		return raw, 0
	}
	boundaries, err := captionBodyElements(raw)
	if err != nil || len(boundaries) != len(body.children) {
		return raw, 0
	}
	byIndex, captionCounts, imageCounts, drawingIDs := map[int]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for i, boundary := range boundaries {
		if boundary.index >= 0 {
			byIndex[boundary.index] = i
		}
		if body.children[i].is(splitMathWordNS, "p") {
			captionCounts[figureCaptionKey(body.children[i])]++
		}
	}
	for _, node := range nodes {
		if node.is(figureANS, "blip") {
			imageCounts[node.attr(figureRelNS, "embed")]++
		}
		if node.is(figureWPNS, "docPr") {
			drawingIDs[node.attr("", "id")]++
		}
	}
	assignments = remapRoleAssignments(raw, assignments)
	assignmentCounts := map[int]int{}
	for _, assignment := range assignments {
		assignmentCounts[assignment.Index]++
	}
	trustedCaptions := map[int]bool{}
	for _, assignment := range assignments {
		if index, found := byIndex[assignment.Index]; found && assignmentCounts[assignment.Index] == 1 && assignment.Role == "figure_caption" && assignment.Trusted && assignment.ReviewReason == "" && figurePlainCaption(body.children[index]) && captionCounts[figureCaptionKey(body.children[index])] == 1 {
			trustedCaptions[index] = true
		}
	}
	// Resolve ownership in body order; an unowned preceding picture makes a
	// title ambiguous, including a sequence of existing below-picture titles.
	aboveImageOwners := map[int]bool{}
	for index, caption := range body.children {
		if !trustedCaptions[index] || index+1 >= len(body.children) {
			continue
		}
		if _, _, _, _, bound := figureObserveReservation(raw, body, nodes, index); bound {
			continue
		}
		previous := index - 1
		for previous >= 0 && figurePlainBlank(body.children[previous]) {
			previous--
		}
		if previous >= 0 && figureContainsDrawing(body.children[previous]) && (previous == index-1 || !aboveImageOwners[previous]) {
			continue
		}
		image := body.children[index+1]
		anchor := figurePictureAnchor(image)
		if anchor != nil && strings.TrimSpace(raw[caption.end:image.start]) == "" {
			if _, valid := figureInlineDrawing(raw, anchor, imageCounts, drawingIDs); valid {
				aboveImageOwners[index+1] = true
			}
		}
	}
	type edit struct {
		start, end int
		body       string
	}
	var edits []edit
	for _, assignment := range assignments {
		index, found := byIndex[assignment.Index]
		if !found || assignmentCounts[assignment.Index] != 1 || assignment.Role != "figure_caption" || !assignment.Trusted || assignment.ReviewReason != "" || index+1 >= len(body.children) {
			continue
		}
		caption, image := body.children[index], body.children[index+1]
		if !figurePlainCaption(caption) || captionCounts[figureCaptionKey(caption)] != 1 {
			continue
		}
		if _, _, _, _, bound := figureObserveReservation(raw, body, nodes, index); bound {
			// A completed reservation chain owns this title even when the next
			// figure begins immediately after it. Do not bind it a second time.
			normalized, _ := applyLegacyParagraphSpec(raw[caption.start:caption.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: false, KeepNextSet: true})
			if normalized != raw[caption.start:caption.end] {
				edits = append(edits, edit{caption.start, caption.end, normalized})
			}
			continue
		}
		if !aboveImageOwners[index+1] {
			continue
		}
		// Existing blank paragraphs can already reserve the floating picture's
		// height. Adding an inline line box on top of them duplicates that height.
		if index+2 < len(body.children) && figureEmptyParagraph(body.children[index+2]) {
			end, replacement, ok := figureReservedCaptionBelow(raw, body, index, imageCounts, drawingIDs, styles)
			if ok {
				edits = append(edits, edit{caption.start, end, replacement})
			}
			continue
		}
		converted, ok := figureInlineParagraph(raw, image, imageCounts, drawingIDs, body, index+1, styles.images)
		if !ok {
			continue
		}
		edits = append(edits, edit{caption.start, image.end, converted + raw[caption.end:image.start] + raw[caption.start:caption.end]})
	}
	// Body order is independent of assignment order; reject overlapping targets.
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	for i := range edits {
		if i > 0 && edits[i].start < edits[i-1].end {
			return raw, 0
		}
	}
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		raw = raw[:e.start] + e.body + raw[e.end:]
	}
	return raw, len(edits)
}

func figureChild(parent *splitMathElement, namespace, local string) *splitMathElement {
	var found *splitMathElement
	for _, child := range parent.children {
		if child.is(namespace, local) {
			if found != nil {
				return nil
			}
			found = child
		}
	}
	return found
}

func figureCaptionKey(node *splitMathElement) string {
	var text strings.Builder
	var visit func(*splitMathElement)
	visit = func(e *splitMathElement) {
		if e.is(splitMathWordNS, "t") {
			text.WriteString(e.text)
		}
		for _, c := range e.children {
			visit(c)
		}
	}
	visit(node)
	return strings.Join(strings.Fields(text.String()), "")
}

func figurePlainCaption(p *splitMathElement) bool {
	if !p.is(splitMathWordNS, "p") || p.opaque || p.externallyScoped || strings.TrimSpace(p.text) != "" || figureCaptionKey(p) == "" {
		return false
	}
	for _, child := range p.children {
		if child.is(splitMathWordNS, "pPr") {
			if !figurePlainProperties(child) {
				return false
			}
			continue
		}
		if !child.is(splitMathWordNS, "r") || strings.TrimSpace(child.text) != "" {
			return false
		}
		for _, runChild := range child.children {
			if !(runChild.is(splitMathWordNS, "t") && len(runChild.children) == 0) && !(runChild.is(splitMathWordNS, "rPr") && figurePlainProperties(runChild)) {
				return false
			}
		}
	}
	return true
}

func figurePlainProperties(node *splitMathElement) bool {
	if node.opaque || strings.TrimSpace(node.text) != "" || node.Name.Space != splitMathWordNS {
		return false
	}
	switch node.Name.Local {
	case "pPr", "rPr", "pStyle", "rStyle", "spacing", "ind", "jc", "widowControl", "keepNext", "keepLines", "snapToGrid", "contextualSpacing", "textAlignment", "rFonts", "sz", "szCs", "b", "bCs", "i", "iCs", "color", "lang", "noProof":
	default:
		return false
	}
	for _, child := range node.children {
		if !figurePlainProperties(child) {
			return false
		}
	}
	return true
}

func figureContainsDrawing(node *splitMathElement) bool {
	if node.is(splitMathWordNS, "drawing") || node.is(splitMathWordNS, "pict") {
		return true
	}
	for _, child := range node.children {
		if figureContainsDrawing(child) {
			return true
		}
	}
	return false
}

func figureInlineParagraph(raw string, p *splitMathElement, imageCounts, drawingIDs map[string]int, body *splitMathElement, index int, styles map[string]templateprofile.StyleRule) (string, bool) {
	anchor := figurePictureAnchor(p)
	if anchor == nil {
		return "", false
	}
	inline, ok := figureInlineDrawing(raw, anchor, imageCounts, drawingIDs)
	if !ok {
		return "", false
	}
	embed := figurePictureEmbed(anchor)
	style, ok := styles[embed]
	if !ok {
		return "", false
	}
	extent, err := strconv.ParseInt(anchor.children[3].attr("", "cx"), 10, 64)
	if err != nil {
		return "", false
	}
	spec, ok := figureFlowGeometry(body, index, extent, style)
	if !ok {
		return "", false
	}
	paragraph := raw[p.start:anchor.start] + inline + raw[anchor.end:p.end]
	// Inline pictures need an expanding line box and a binding to their title.
	paragraph, _ = applyLegacyParagraphSpec(paragraph, spec)
	return paragraph, true
}

func figurePictureAnchor(p *splitMathElement) *splitMathElement {
	if !p.is(splitMathWordNS, "p") || p.opaque || p.externallyScoped || strings.TrimSpace(p.text) != "" {
		return nil
	}
	var run *splitMathElement
	for _, child := range p.children {
		if child.is(splitMathWordNS, "pPr") && figurePlainProperties(child) {
			continue
		}
		if !child.is(splitMathWordNS, "r") || run != nil {
			return nil
		}
		run = child
	}
	if run == nil || strings.TrimSpace(run.text) != "" {
		return nil
	}
	var drawing *splitMathElement
	for _, child := range run.children {
		if child.is(splitMathWordNS, "rPr") && figurePlainProperties(child) {
			continue
		}
		if !child.is(splitMathWordNS, "drawing") || drawing != nil {
			return nil
		}
		drawing = child
	}
	if drawing == nil || strings.TrimSpace(drawing.text) != "" || len(drawing.children) != 1 || !drawing.children[0].is(figureWPNS, "anchor") {
		return nil
	}
	return drawing.children[0]
}

func figurePictureEmbed(anchor *splitMathElement) string {
	var embed string
	var findEmbed func(*splitMathElement)
	findEmbed = func(node *splitMathElement) {
		if node.is(figureANS, "blip") {
			embed = node.attr(figureRelNS, "embed")
		}
		for _, child := range node.children {
			findEmbed(child)
		}
	}
	findEmbed(anchor)
	return embed
}

func figureInlineDrawing(raw string, anchor *splitMathElement, imageCounts, drawingIDs map[string]int) (string, bool) {
	if anchor.opaque || !figureFalse(anchor.attr("", "simplePos")) || !figureFalse(anchor.attr("", "behindDoc")) || !figureFalse(anchor.attr("", "locked")) || (anchor.attr("", "layoutInCell") != "1" && anchor.attr("", "layoutInCell") != "true") {
		return "", false
	}
	children := anchor.children
	if len(children) != 9 {
		return "", false
	}
	for i, name := range []string{"simplePos", "positionH", "positionV", "extent", "effectExtent", "wrapNone", "docPr", "cNvGraphicFramePr"} {
		if !children[i].is(figureWPNS, name) {
			return "", false
		}
	}
	if children[0].attr("", "x") != "0" || children[0].attr("", "y") != "0" || children[1].attr("", "relativeFrom") != "column" || children[2].attr("", "relativeFrom") != "paragraph" || len(children[1].children) != 1 || !children[1].children[0].is(figureWPNS, "posOffset") || len(children[2].children) != 1 || !children[2].children[0].is(figureWPNS, "posOffset") || drawingIDs[children[6].attr("", "id")] != 1 {
		return "", false
	}
	for _, i := range []int{0, 3, 4, 5} {
		if len(children[i].children) != 0 || strings.TrimSpace(children[i].text) != "" {
			return "", false
		}
	}
	for _, i := range []int{1, 2} {
		offset := children[i].children[0]
		if _, err := strconv.ParseInt(offset.text, 10, 32); err != nil || len(offset.children) != 0 || strings.TrimSpace(children[i].text) != "" {
			return "", false
		}
	}
	for _, name := range []string{"cx", "cy"} {
		if n, err := strconv.ParseInt(children[3].attr("", name), 10, 64); err != nil || n <= 0 {
			return "", false
		}
	}
	for _, name := range []string{"l", "t", "r", "b"} {
		if children[4].attr("", name) != "0" {
			return "", false
		}
	}
	graphic := children[8]
	if !graphic.is(figureANS, "graphic") || len(graphic.children) != 1 || !graphic.children[0].is(figureANS, "graphicData") || graphic.children[0].attr("", "uri") != figurePicNS || len(graphic.children[0].children) != 1 || !graphic.children[0].children[0].is(figurePicNS, "pic") {
		return "", false
	}
	blips, unsafe := 0, false
	var inspect func(*splitMathElement)
	inspect = func(node *splitMathElement) {
		if node.opaque || node.Name.Space != figureANS && node.Name.Space != figurePicNS && node.Name.Space != figureWPNS || node.Name.Local == "hlinkClick" || node.Name.Local == "hlinkHover" {
			unsafe = true
		}
		if node.is(figureANS, "blip") {
			blips++
			if node.attr(figureRelNS, "embed") == "" || node.attr(figureRelNS, "link") != "" || imageCounts[node.attr(figureRelNS, "embed")] != 1 {
				unsafe = true
			}
		}
		for _, child := range node.children {
			inspect(child)
		}
	}
	for _, child := range children[6:] {
		inspect(child)
	}
	if unsafe || blips != 1 {
		return "", false
	}
	opening := raw[anchor.start:anchor.openEnd]
	attributes := figureOpeningAttribute.FindAllStringSubmatch(opening, -1)
	if !strings.HasPrefix(opening, "<wp:anchor") || len(attributes) != len(anchor.Attr) {
		return "", false
	}
	var inline strings.Builder
	inline.WriteString("<wp:inline")
	for i, attr := range anchor.Attr {
		if attr.Name.Space == "xmlns" || attr.Name.Space == "" && attr.Name.Local == "xmlns" {
			inline.WriteString(attributes[i][0])
			continue
		}
		if attr.Name.Space != "" {
			return "", false
		}
		switch attr.Name.Local {
		case "distT", "distB", "distL", "distR":
			if _, err := strconv.ParseUint(attr.Value, 10, 32); err != nil {
				return "", false
			}
			inline.WriteString(attributes[i][0])
		case "simplePos", "relativeHeight", "behindDoc", "locked", "layoutInCell", "allowOverlap":
			if attr.Name.Local == "relativeHeight" {
				if _, err := strconv.ParseUint(attr.Value, 10, 32); err != nil {
					return "", false
				}
			}
		default:
			return "", false
		}
	}
	// Microsoft CT_Inline sequence: extent, effectExtent?, docPr,
	// cNvGraphicFramePr?, graphic. Anchor positioning/wrapping is not retained.
	// https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.drawing.wordprocessing.inline
	inline.WriteString(">")
	for _, child := range []*splitMathElement{children[3], children[4], children[6], children[7], graphic} {
		inline.WriteString(raw[child.start:child.end])
	}
	inline.WriteString("</wp:inline>")
	return inline.String(), true
}

func figureFalse(value string) bool { return value == "0" || value == "false" }
