package templateapply

import (
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
)

// figureEmptyParagraph also catches unsafe empty-looking fields and page breaks:
// an unproven reservation must never fall back to adding inline picture height.
func figureEmptyParagraph(p *splitMathElement) bool {
	return p.is(splitMathWordNS, "p") && figureCaptionKey(p) == "" && !figureContainsDrawing(p)
}

// figureProtectRangeScopes extends the shared parser's field/bookmark scope
// protection locally to the other Word ranges; it changes no package content.
func figureProtectRangeScopes(nodes []*splitMathElement) {
	active := map[string]bool{}
	malformed := false
	for _, node := range nodes {
		if node.is(splitMathWordNS, "p") && len(active) > 0 {
			node.externallyScoped = true
		}
		if node.Name.Space != splitMathWordNS {
			continue
		}
		start, end := false, false
		switch node.Name.Local {
		case "commentRangeStart", "permStart", "moveFromRangeStart", "moveToRangeStart", "customXmlInsRangeStart", "customXmlDelRangeStart", "customXmlMoveFromRangeStart", "customXmlMoveToRangeStart":
			start = true
		case "commentRangeEnd", "permEnd", "moveFromRangeEnd", "moveToRangeEnd", "customXmlInsRangeEnd", "customXmlDelRangeEnd", "customXmlMoveFromRangeEnd", "customXmlMoveToRangeEnd":
			end = true
		}
		if !start && !end {
			continue
		}
		id := node.attr(splitMathWordNS, "id")
		key := strings.TrimSuffix(strings.TrimSuffix(node.Name.Local, "Start"), "End") + ":" + id
		if id == "" || start && active[key] || end && !active[key] {
			malformed = true
		}
		if start {
			active[key] = true
		} else {
			delete(active, key)
		}
	}
	if malformed || len(active) > 0 {
		for _, node := range nodes {
			if node.is(splitMathWordNS, "p") {
				node.externallyScoped = true
			}
		}
	}
}

func figurePlainBlank(p *splitMathElement) bool {
	if !figureEmptyParagraph(p) || p.opaque || p.externallyScoped || strings.TrimSpace(p.text) != "" {
		return false
	}
	for _, child := range p.children {
		if child.is(splitMathWordNS, "pPr") && figurePlainProperties(child) {
			continue
		}
		if !child.is(splitMathWordNS, "r") || strings.TrimSpace(child.text) != "" {
			return false
		}
		for _, c := range child.children {
			if !(c.is(splitMathWordNS, "rPr") && figurePlainProperties(c)) && !(c.is(splitMathWordNS, "t") && len(c.children) == 0 && strings.TrimSpace(c.text) == "") {
				return false
			}
		}
	}
	return true
}

// figureReservationLine requires resolved exact lines with zero paragraph gaps,
// so moving the title changes neither total height nor adjacent spacing collapse.
func figureReservationLine(raw string, p *splitMathElement, styles figureLayoutStyles) (int64, bool) {
	key := figureParagraphStyleKey(raw, p)
	style, found := styles.paragraphs[key]
	if !found || !styles.reservationSafe[key] {
		return 0, false
	}
	values := map[string]string{"Line": style.Line, "LineRule": style.LineRule, "BeforeTwips": style.BeforeTwips, "AfterTwips": style.AfterTwips, "BeforeLines": style.BeforeLines, "AfterLines": style.AfterLines}
	for key, value := range values {
		e := style.PropertyEvidence[key]
		if !(e.State == "resolved" && e.Value == value) && !(e.State == "unspecified" && e.Source == "no_declaration" && value == "") {
			return 0, false
		}
	}
	if properties := figureChild(p, splitMathWordNS, "pPr"); properties != nil {
		if figureChild(properties, splitMathWordNS, "contextualSpacing") != nil {
			return 0, false
		}
		if spacing := figureChild(properties, splitMathWordNS, "spacing"); spacing != nil {
			for _, a := range spacing.Attr {
				if a.Name.Space != splitMathWordNS {
					return 0, false
				}
				key := map[string]string{"line": "Line", "lineRule": "LineRule", "before": "BeforeTwips", "after": "AfterTwips", "beforeLines": "BeforeLines", "afterLines": "AfterLines"}[a.Name.Local]
				if key == "" {
					return 0, false
				}
				values[key] = a.Value
			}
		}
	}
	if values["LineRule"] != "exact" {
		return 0, false
	}
	for _, key := range []string{"BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines"} {
		if values[key] != "" && values[key] != "0" {
			return 0, false
		}
	}
	line, err := strconv.ParseInt(values["Line"], 10, 32)
	return line, err == nil && line > 0
}

func figureReservedCaptionBelow(raw string, body *splitMathElement, captionIndex int, imageCounts, drawingIDs map[string]int, styles figureLayoutStyles) (int, string, bool) {
	caption, image := body.children[captionIndex], body.children[captionIndex+1]
	anchor := figurePictureAnchor(image)
	if anchor == nil {
		return 0, "", false
	}
	if _, ok := figureInlineDrawing(raw, anchor, imageCounts, drawingIDs); !ok {
		return 0, "", false
	}
	captionLine, ok := figureReservationLine(raw, caption, styles)
	if !ok {
		return 0, "", false
	}
	reserve, ok := figureReservationLine(raw, image, styles)
	if !ok {
		return 0, "", false
	}
	endIndex := captionIndex + 2
	for endIndex < len(body.children) && figureEmptyParagraph(body.children[endIndex]) {
		p := body.children[endIndex]
		if !figurePlainBlank(p) || strings.TrimSpace(raw[body.children[endIndex-1].end:p.start]) != "" {
			return 0, "", false
		}
		line, ok := figureReservationLine(raw, p, styles)
		if !ok {
			return 0, "", false
		}
		reserve += line
		endIndex++
	}
	if endIndex == captionIndex+2 {
		return 0, "", false
	}
	x, _ := strconv.ParseInt(anchor.children[1].children[0].text, 10, 64)
	y, _ := strconv.ParseInt(anchor.children[2].children[0].text, 10, 64)
	cx, _ := strconv.ParseInt(anchor.children[3].attr("", "cx"), 10, 64)
	cy, _ := strconv.ParseInt(anchor.children[3].attr("", "cy"), 10, 64)
	if y < 0 || cy > reserve*635 || !figureReservationFitsPage(body, captionIndex+1, x, cx, reserve+captionLine) {
		return 0, "", false
	}
	// A positive offset may exceed an otherwise sufficient reservation. Decrease
	// only that offset, by the exact integer-EMU overflow, without resizing.
	newY := y
	if newY > reserve*635-cy {
		newY = reserve*635 - cy
	}
	var replacement strings.Builder
	for i := captionIndex + 1; i < endIndex; i++ {
		p := body.children[i]
		paragraph := raw[p.start:p.end]
		if p == image && newY != y {
			offset := anchor.children[2].children[0]
			paragraph = raw[p.start:offset.openEnd] + strconv.FormatInt(newY, 10) + raw[offset.closeStart:p.end]
		}
		paragraph, _ = applyLegacyParagraphSpec(paragraph, ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
		replacement.WriteString(paragraph)
		if i+1 < endIndex {
			replacement.WriteString(raw[p.end:body.children[i+1].start])
		}
	}
	replacement.WriteString(raw[caption.end:image.start])
	title, _ := applyLegacyParagraphSpec(raw[caption.start:caption.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: false, KeepNextSet: true})
	replacement.WriteString(title)
	return body.children[endIndex-1].end, replacement.String(), true
}

func figureReservationFitsPage(body *splitMathElement, imageIndex int, xEMU, widthEMU, groupTwips int64) bool {
	section := figureGoverningSection(body, imageIndex)
	if section == nil || figureChild(section, splitMathWordNS, "bidi") != nil {
		return false
	}
	if d := figureChild(section, splitMathWordNS, "textDirection"); d != nil && d.attr(splitMathWordNS, "val") != "lrTb" {
		return false
	}
	if columns := figureChild(section, splitMathWordNS, "cols"); columns != nil && (len(columns.children) != 0 || columns.attr(splitMathWordNS, "num") != "" && columns.attr(splitMathWordNS, "num") != "1") {
		return false
	}
	size, margins := figureChild(section, splitMathWordNS, "pgSz"), figureChild(section, splitMathWordNS, "pgMar")
	if size == nil || margins == nil {
		return false
	}
	values := map[string]int64{}
	for _, name := range []string{"w", "h", "left", "right", "top", "bottom", "gutter"} {
		node := margins
		if name == "w" || name == "h" {
			node = size
		}
		value := node.attr(splitMathWordNS, name)
		if name == "gutter" && value == "" {
			continue
		}
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || n < 0 {
			return false
		}
		values[name] = n
	}
	// The floating horizontal offset is unchanged, including any existing margin
	// overhang. Prove physical-page containment without imposing a new column fit.
	leftEMU := values["left"]*635 + xEMU
	pageWidthEMU := values["w"] * 635
	return leftEMU >= 0 && leftEMU <= pageWidthEMU && widthEMU <= pageWidthEMU-leftEMU && groupTwips <= values["h"]-values["top"]-values["bottom"]
}

// figureObserveReservation observes direct XML evidence only. Effective inherited
// spacing and native rendered placement are deliberately not claimed here.
func figureObserveReservation(raw string, body *splitMathElement, nodes []*splitMathElement, captionIndex int) (int, int, int64, int64, bool) {
	if !figurePlainCaption(body.children[captionIndex]) {
		return 0, 0, 0, 0, false
	}
	imageIndex := captionIndex - 1
	for imageIndex >= 0 && figurePlainBlank(body.children[imageIndex]) {
		if strings.TrimSpace(raw[body.children[imageIndex].end:body.children[imageIndex+1].start]) != "" {
			return 0, 0, 0, 0, false
		}
		imageIndex--
	}
	blanks := captionIndex - imageIndex - 1
	if imageIndex < 0 || blanks == 0 || strings.TrimSpace(raw[body.children[imageIndex].end:body.children[imageIndex+1].start]) != "" {
		return 0, 0, 0, 0, false
	}
	anchor := figurePictureAnchor(body.children[imageIndex])
	if anchor == nil {
		return 0, 0, 0, 0, false
	}
	imageCounts, drawingIDs := map[string]int{}, map[string]int{}
	for _, node := range nodes {
		if node.is(figureANS, "blip") {
			imageCounts[node.attr(figureRelNS, "embed")]++
		}
		if node.is(figureWPNS, "docPr") {
			drawingIDs[node.attr("", "id")]++
		}
	}
	if _, ok := figureInlineDrawing(raw, anchor, imageCounts, drawingIDs); !ok {
		return 0, 0, 0, 0, false
	}
	var reserve int64
	for _, p := range body.children[imageIndex:captionIndex] {
		properties := figureChild(p, splitMathWordNS, "pPr")
		if properties == nil {
			return 0, 0, 0, 0, false
		}
		keep := figureChild(properties, splitMathWordNS, "keepNext")
		if keep == nil || keep.attr(splitMathWordNS, "val") != "" && !figureReservationOn(keep.attr(splitMathWordNS, "val")) {
			return 0, 0, 0, 0, false
		}
		spacing := figureChild(properties, splitMathWordNS, "spacing")
		if spacing == nil || spacing.attr(splitMathWordNS, "lineRule") != "exact" {
			return 0, 0, 0, 0, false
		}
		line, err := strconv.ParseInt(spacing.attr(splitMathWordNS, "line"), 10, 32)
		if err != nil || line <= 0 {
			return 0, 0, 0, 0, false
		}
		reserve += line
	}
	y, _ := strconv.ParseInt(anchor.children[2].children[0].text, 10, 64)
	cy, _ := strconv.ParseInt(anchor.children[3].attr("", "cy"), 10, 64)
	return imageIndex, blanks, reserve, y + cy, true
}

func figureObjectVerticalGeometry(p *splitMathElement) (int64, int64, bool) {
	anchor := figurePictureAnchor(p)
	if anchor == nil {
		return 0, 0, false
	}
	position, extent := figureChild(anchor, figureWPNS, "positionV"), figureChild(anchor, figureWPNS, "extent")
	if position == nil || extent == nil || position.attr("", "relativeFrom") != "paragraph" || len(position.children) != 1 || !position.children[0].is(figureWPNS, "posOffset") {
		return 0, 0, false
	}
	y, err := strconv.ParseInt(position.children[0].text, 10, 32)
	if err != nil {
		return 0, 0, false
	}
	height, err := strconv.ParseInt(extent.attr("", "cy"), 10, 32)
	return y, height, err == nil && height > 0
}
