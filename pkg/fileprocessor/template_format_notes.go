package fileprocessor

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const copiedNoteWordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const copiedNoteVMLNamespace = "urn:schemas-microsoft-com:vml"
const copiedNoteOfficeNamespace = "urn:schemas-microsoft-com:office:office"

var copiedNoteFontSize = regexp.MustCompile(`^(?:Times New Roman|仿宋|楷体|黑体|宋体)\s*(?:小[四五45]号?|[五5]号)$`)

// stripCopiedHeaderFooterFormatNotes removes only independent font/size callouts
// while copying reference parts. Student parts never pass through this function.
func stripCopiedHeaderFooterFormatNotes(part string, content []byte) ([]byte, error) {
	if !strings.HasSuffix(part, ".xml") || !strings.HasPrefix(part, "word/header") && !strings.HasPrefix(part, "word/footer") {
		return content, nil
	}
	type callout struct {
		start, end, depth, paragraphs, textboxes, contents int
		id, spid, shapeType                                string
		text                                               strings.Builder
		safe                                               bool
	}
	var stack []xml.Name
	var active *callout
	var candidates []*callout
	calloutTypes := map[string]bool{}
	decoder := xml.NewDecoder(strings.NewReader(string(content)))
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse copied format notes in %s: %w", part, err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			if len(stack) == 0 && (token.Name.Space != copiedNoteWordNamespace || token.Name.Local != "hdr" && token.Name.Local != "ftr") {
				return content, nil
			}
			if token.Name == (xml.Name{Space: copiedNoteVMLNamespace, Local: "shapetype"}) {
				var id, kind string
				for _, attr := range token.Attr {
					if attr.Name == (xml.Name{Local: "id"}) {
						id = attr.Value
					}
					if attr.Name == (xml.Name{Space: copiedNoteOfficeNamespace, Local: "spt"}) {
						kind = attr.Value
					}
				}
				if id != "" && (kind == "62" || kind == "63") {
					calloutTypes["#"+id] = true
				}
			}
			if active == nil && copiedNoteShapeContainer(stack) && token.Name == (xml.Name{Space: copiedNoteVMLNamespace, Local: "shape"}) {
				active = &callout{start: offset, depth: len(stack) + 1, safe: true}
				for _, attr := range token.Attr {
					switch attr.Name {
					case xml.Name{Local: "id"}:
						active.id = attr.Value
					case xml.Name{Local: "type"}:
						active.shapeType = attr.Value
					case xml.Name{Space: copiedNoteOfficeNamespace, Local: "spid"}:
						active.spid = attr.Value
					case xml.Name{Local: "style"}, xml.Name{Local: "adj"}, xml.Name{Local: "strokecolor"}, xml.Name{Local: "strokeweight"}, xml.Name{Local: "fillcolor"}, xml.Name{Local: "filled"}, xml.Name{Local: "stroked"}, xml.Name{Space: copiedNoteOfficeNamespace, Local: "gfxdata"}:
					default:
						active.safe = false
					}
				}
			} else if active != nil {
				switch token.Name {
				case xml.Name{Space: copiedNoteVMLNamespace, Local: "textbox"}:
					active.textboxes++
				case xml.Name{Space: copiedNoteWordNamespace, Local: "txbxContent"}:
					active.contents++
				case xml.Name{Space: copiedNoteWordNamespace, Local: "p"}:
					active.paragraphs++
				case xml.Name{Space: copiedNoteWordNamespace, Local: "pPr"}, xml.Name{Space: copiedNoteWordNamespace, Local: "jc"}, xml.Name{Space: copiedNoteWordNamespace, Local: "rPr"}, xml.Name{Space: copiedNoteWordNamespace, Local: "r"}, xml.Name{Space: copiedNoteWordNamespace, Local: "rFonts"}, xml.Name{Space: copiedNoteWordNamespace, Local: "sz"}, xml.Name{Space: copiedNoteWordNamespace, Local: "szCs"}, xml.Name{Space: copiedNoteWordNamespace, Local: "t"}:
				default:
					active.safe = false
				}
				for _, attr := range token.Attr {
					if attr.Name.Space != copiedNoteWordNamespace && attr.Name.Space != "http://www.w3.org/XML/1998/namespace" {
						active.safe = false
					}
				}
			}
			stack = append(stack, token.Name)
		case xml.CharData:
			if active != nil {
				if stack[len(stack)-1] == (xml.Name{Space: copiedNoteWordNamespace, Local: "t"}) {
					active.text.Write(token)
				} else if strings.TrimSpace(string(token)) != "" {
					active.safe = false
				}
			}
		case xml.EndElement:
			if active != nil && len(stack) == active.depth {
				active.end = int(decoder.InputOffset())
				candidates = append(candidates, active)
				active = nil
			}
			stack = stack[:len(stack)-1]
		case xml.Comment, xml.ProcInst, xml.Directive:
			if active != nil {
				active.safe = false
			}
		}
	}
	raw := string(content)
	for i := len(candidates) - 1; i >= 0; i-- {
		candidate := candidates[i]
		text := strings.Join(strings.Fields(candidate.text.String()), " ")
		if !candidate.safe || candidate.paragraphs != 1 || candidate.textboxes != 1 || candidate.contents != 1 || !calloutTypes[candidate.shapeType] || !copiedNoteFontSize.MatchString(text) {
			continue
		}
		spec := instructionParagraphFormatSpec(strings.NewReplacer("小5", "小五", "小4", "小四").Replace(text))
		if spec.FontEastAsia == "" && spec.FontAscii == "" || spec.FontSizeHalfPt == 0 {
			continue
		}
		// Other objects may reference a shape ID; retaining them avoids breaking
		// connectors or legacy Office bindings outside the note itself.
		if candidate.id == "" || strings.Count(string(content), candidate.id) != 1 || candidate.spid != "" && strings.Count(string(content), candidate.spid) != 1 {
			continue
		}
		raw = raw[:candidate.start] + raw[candidate.end:]
	}
	return []byte(raw), nil
}

func copiedNoteShapeContainer(stack []xml.Name) bool {
	if len(stack) != 4 && (len(stack) != 6 || stack[1] != (xml.Name{Space: copiedNoteWordNamespace, Local: "sdt"}) || stack[2] != (xml.Name{Space: copiedNoteWordNamespace, Local: "sdtContent"})) {
		return false
	}
	for index, local := range []string{"p", "r", "pict"} {
		if stack[len(stack)-3+index] != (xml.Name{Space: copiedNoteWordNamespace, Local: local}) {
			return false
		}
	}
	return true
}
