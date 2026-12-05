package fileprocessor

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
)

var pageFrameInstruction = regexp.MustCompile(`(?s)<w:instrText\b[^>]*>(.*?)</w:instrText>`)
var pageFrameText = regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
var pageFrameNumber = regexp.MustCompile(`^[0-9IVXLCDMivxlcdm\s]*$`)
var pageFrameExtent = regexp.MustCompile(`<(?:wp:extent|a:ext)\b[^>]*>`)
var pageFrameWidth = regexp.MustCompile(`(?:^|[;"])width:([0-9.]+)pt`)
var pageFrameParagraph = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
var pageFrameCentered = regexp.MustCompile(`(?s)<wp:positionH\b[^>]*>\s*<wp:align>center</wp:align>\s*</wp:positionH>`)

// repairPageNumberFrames expands only centered frames containing a PAGE field
// and its numeric cache. Both DrawingML and its VML fallback retain the field.
// Ordinary text boxes, decorations and non-centered layouts remain untouched.
func repairPageNumberFrames(entries map[string][]byte) (bool, error) {
	changed := false
	for name, data := range entries {
		if !strings.HasPrefix(name, "word/footer") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		raw := string(data)
		decoder := xml.NewDecoder(strings.NewReader(raw))
		type frame struct {
			start, depth int
			nested       bool
		}
		var frames []frame
		type patch struct {
			start, end int
			value      string
		}
		var patches []patch
		depth := 0
		for {
			start := int(decoder.InputOffset())
			token, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return false, fmt.Errorf("parse page number frames %s: %w", name, err)
			}
			switch element := token.(type) {
			case xml.StartElement:
				depth++
				if (element.Name.Space == "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" && element.Name.Local == "anchor") || (element.Name.Space == "urn:schemas-microsoft-com:vml" && element.Name.Local == "rect") {
					if len(frames) > 0 {
						frames[len(frames)-1].nested = true
					}
					frames = append(frames, frame{start: start, depth: depth})
				}
			case xml.EndElement:
				if len(frames) > 0 && frames[len(frames)-1].depth == depth {
					f := frames[len(frames)-1]
					frames = frames[:len(frames)-1]
					end := int(decoder.InputOffset())
					if next := widenPageNumberFrame(raw[f.start:end]); !f.nested && next != raw[f.start:end] {
						patches = append(patches, patch{f.start, end, next})
					}
				}
				depth--
			}
		}
		for i := len(patches) - 1; i >= 0; i-- {
			p := patches[i]
			raw = raw[:p.start] + p.value + raw[p.end:]
		}
		if raw != string(data) {
			entries[name] = []byte(raw)
			changed = true
		}
	}
	return changed, nil
}

func widenPageNumberFrame(frame string) string {
	fields := pageFrameInstruction.FindAllStringSubmatch(frame, -1)
	if len(fields) != 1 || strings.TrimSpace(fields[0][1]) != "PAGE" {
		return frame
	}
	texts := pageFrameText.FindAllStringSubmatch(frame, -1)
	if len(texts) == 0 {
		return frame
	}
	for _, text := range texts {
		if !pageFrameNumber.MatchString(text[1]) {
			return frame
		}
	}
	// A one-inch centered frame leaves room for changing Arabic/Roman labels.
	// No document font, numbering format, field cache or vertical offset changes.
	const widthEMU = 914400
	center := func(frame string) string {
		return pageFrameParagraph.ReplaceAllStringFunc(frame, func(p string) string {
			next, _ := ooxmlpatch.ApplyParagraphProperties(p, ooxmlpatch.ParagraphPropertiesSpec{
				Alignment: "center", FirstLineCharsSet: true, FirstLineTwipsSet: true,
				LeftCharsSet: true, LeftTwipsSet: true, RightCharsSet: true, RightTwipsSet: true,
				HangingCharsSet: true, HangingTwipsSet: true,
			})
			return next
		})
	}
	if strings.HasPrefix(frame, "<wp:anchor") && pageFrameCentered.MatchString(frame) {
		return center(pageFrameExtent.ReplaceAllStringFunc(frame, func(tag string) string {
			value, err := strconv.Atoi(strictXMLAttributeValue(tag, "cx"))
			if err != nil || value >= widthEMU {
				return tag
			}
			return replaceStrictXMLAttribute(tag, "cx", strconv.Itoa(widthEMU))
		}))
	}
	if strings.HasPrefix(frame, "<v:rect") && strings.Contains(frame, "mso-position-horizontal:center") {
		return center(pageFrameWidth.ReplaceAllStringFunc(frame, func(tag string) string {
			m := pageFrameWidth.FindStringSubmatch(tag)
			value, err := strconv.ParseFloat(m[1], 64)
			if err != nil || value >= 72 {
				return tag
			}
			return strings.Replace(tag, m[1]+"pt", "72pt", 1)
		}))
	}
	return frame
}
