package templateapply

import (
	"reflect"
	"strconv"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type figureLayoutStyles struct {
	images          map[string]templateprofile.StyleRule
	paragraphs      map[string]templateprofile.StyleRule
	reservationSafe map[string]bool
}

func figureEffectiveImageStyles(path, raw string) figureLayoutStyles {
	result := figureLayoutStyles{images: map[string]templateprofile.StyleRule{}, paragraphs: map[string]templateprofile.StyleRule{}, reservationSafe: map[string]bool{}}
	styles, err := templateprofile.ResolveDocumentEffectiveStyles(path)
	if err != nil {
		// Unresolved target styles leave floating figures unchanged for review.
		return result
	}
	_, nodes, err := readSplitMathElements(raw)
	if err != nil {
		return result
	}
	boundaries, err := captionBodyElements(raw)
	if err != nil {
		return result
	}
	byStart := map[int]int{}
	for _, boundary := range boundaries {
		byStart[boundary.start] = boundary.index
	}
	ids := map[string]int{}
	for _, node := range nodes {
		if node.is(splitMathWordNS, "p") {
			ids[node.attr(splitMathIDNS, "paraId")]++
		}
	}
	styleSafe := figureReservationStyleSafety(path)
	for _, node := range nodes {
		if node.is(splitMathWordNS, "p") && node.parent != nil && node.parent.is(splitMathWordNS, "body") {
			id := node.attr(splitMathIDNS, "paraId")
			if id == "" || ids[id] == 1 {
				if index, ok := byStart[node.start]; ok && index >= 0 {
					if style, ok := styles[index]; ok {
						key := figureParagraphStyleKey(raw, node)
						previous, exists := result.reservationSafe[key]
						result.paragraphs[key] = style
						result.reservationSafe[key] = styleSafe(node) && (!exists || previous)
					}
				}
			}
		}
	}
	for _, node := range nodes {
		if !node.is(figureANS, "blip") {
			continue
		}
		for p := node.parent; p != nil; p = p.parent {
			if p.is(splitMathWordNS, "p") && p.parent != nil && p.parent.is(splitMathWordNS, "body") {
				if index, ok := byStart[p.start]; ok && index >= 0 {
					if style, ok := styles[index]; ok {
						result.images[node.attr(figureRelNS, "embed")] = style
					}
				}
				break
			}
		}
	}
	return result
}

func figureParagraphStyleKey(raw string, p *splitMathElement) string {
	if id := p.attr(splitMathIDNS, "paraId"); id != "" {
		return "id:" + id
	}
	if text := figureCaptionKey(p); text != "" {
		return "text:" + text
	}
	// Identical ID-less empty paragraphs have identical inherited/direct styles.
	return "xml:" + raw[p.start:p.end]
}

// figureFlowGeometry uses the actual governing section and resolved target
// paragraph. It never shrinks a picture or changes left/right paragraph indents.
func figureFlowGeometry(body *splitMathElement, index int, extentEMU int64, style templateprofile.StyleRule) (ooxmlpatch.ParagraphPropertiesSpec, bool) {
	spec := ooxmlpatch.ParagraphPropertiesSpec{LineTwips: 240, LineRule: "auto", KeepNext: true, KeepNextSet: true}
	section := figureGoverningSection(body, index)
	if section == nil || figureChild(section, splitMathWordNS, "bidi") != nil {
		return spec, false
	}
	if direction := figureChild(section, splitMathWordNS, "textDirection"); direction != nil && direction.attr(splitMathWordNS, "val") != "lrTb" {
		return spec, false
	}
	if columns := figureChild(section, splitMathWordNS, "cols"); columns != nil && (len(columns.children) != 0 || columns.attr(splitMathWordNS, "num") != "" && columns.attr(splitMathWordNS, "num") != "1") {
		return spec, false
	}
	size, margins := figureChild(section, splitMathWordNS, "pgSz"), figureChild(section, splitMathWordNS, "pgMar")
	if size == nil || margins == nil {
		return spec, false
	}
	width, err := strconv.ParseInt(size.attr(splitMathWordNS, "w"), 10, 32)
	if err != nil || width <= 0 {
		return spec, false
	}
	for _, name := range []string{"left", "right", "gutter"} {
		value := margins.attr(splitMathWordNS, name)
		if name == "gutter" && value == "" {
			continue
		}
		margin, err := strconv.ParseInt(value, 10, 32)
		if err != nil || margin < 0 {
			return spec, false
		}
		width -= margin
	}
	values := map[string]int64{}
	fields := reflect.ValueOf(style)
	for _, name := range []string{"LeftTwips", "RightTwips", "FirstLineTwips", "HangingTwips", "LeftChars", "RightChars", "FirstLineChars", "HangingChars"} {
		evidence, value := style.PropertyEvidence[name], fields.FieldByName(name).String()
		if evidence.State == "unspecified" && evidence.Source == "no_declaration" && value == "" {
			continue
		}
		if evidence.State != "resolved" || evidence.Value != value || value == "" {
			return spec, false
		}
		number, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return spec, false
		}
		values[name] = number
	}
	// Character-unit offsets need font metrics; zero is the only metric-free case.
	if values["LeftChars"] != 0 || values["RightChars"] != 0 || values["FirstLineChars"] != 0 || values["HangingChars"] != 0 || values["LeftTwips"] < 0 || values["RightTwips"] < 0 || values["HangingTwips"] < 0 {
		return spec, false
	}
	available := width - values["LeftTwips"] - values["RightTwips"]
	if available <= 0 || extentEMU > available*635 || values["FirstLineTwips"] != 0 && values["HangingTwips"] != 0 {
		return spec, false
	}
	if values["LeftTwips"]+values["FirstLineTwips"] < 0 || extentEMU+values["FirstLineTwips"]*635 > available*635 {
		spec.FirstLineTwipsSet, spec.FirstLineCharsSet = true, true
	}
	if values["LeftTwips"]-values["HangingTwips"] < 0 {
		spec.HangingTwipsSet, spec.HangingCharsSet = true, true
	}
	return spec, true
}

func figureGoverningSection(body *splitMathElement, index int) *splitMathElement {
	for _, child := range body.children[index:] {
		if child.is(splitMathWordNS, "sectPr") {
			return child
		}
		if child.is(splitMathWordNS, "p") {
			if properties := figureChild(child, splitMathWordNS, "pPr"); properties != nil {
				if section := figureChild(properties, splitMathWordNS, "sectPr"); section != nil {
					return section
				}
			}
		} else if !child.is(splitMathWordNS, "tbl") {
			// An unsupported body container may contain a section boundary.
			return nil
		}
	}
	return nil
}
