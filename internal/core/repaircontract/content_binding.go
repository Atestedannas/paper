package repaircontract

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func bindingWord(name xml.Name) bool {
	return name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" || name.Space == "http://purl.oclc.org/ooxml/wordprocessingml/main"
}

type contentBinding struct {
	depth   int
	kind    string
	text    strings.Builder
	events  strings.Builder
	hasNote bool
}

// captureContentBindings keeps content attached to its cell, revision or note
// marker. Run formatting and run splitting are deliberately absent. Field
// caches are excluded because pagination may refresh them; field instructions
// are retained. IDs are conservative identities, so renumbering requires review.
func captureContentBindings(pkg *ooxmlpkg.DocxPackage, part string, body []byte, relationships map[string]packageRelationship, snapshot *StructureSnapshot) error {
	decoder := xml.NewDecoder(strings.NewReader(string(body)))
	var active []*contentBinding
	depth, textDepth, simpleFieldDepth := 0, 0, 0
	var fieldResults []bool
	emit := func(event string) {
		for _, b := range active {
			if b.text.Len() > 0 {
				fmt.Fprintf(&b.events, "text=%q;", b.text.String())
				b.text.Reset()
			}
			b.events.WriteString(event)
		}
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("parse content bindings %s: %w", part, err)
		}
		switch v := token.(type) {
		case xml.StartElement:
			if v.Name.Local == "oMath" && mathNamespace(v.Name.Space) && len(active) > 0 {
				body, err := bindingSubtree(decoder, v)
				if err != nil {
					return fmt.Errorf("read bound formula in %s: %w", part, err)
				}
				formula := newStructureSnapshot()
				if err := captureFormulaContent(part, body, &formula); err != nil {
					return err
				}
				for key := range formula.FormulaContent {
					emit(fmt.Sprintf("formula=%q;", key))
				}
				continue
			}
			depth++
			if len(active) > 0 && bindingImage(v.Name) {
				id := firstAttr(v.Attr, "embed", "link", "id")
				image := newStructureSnapshot()
				captureImageRelationship(pkg, part, id, relationships, &image)
				for key := range image.ReferencedImageHashes {
					if key == "unresolved" {
						key += ":" + id
					}
					emit(fmt.Sprintf("image=%q;", key))
				}
			}
			if !bindingWord(v.Name) {
				continue
			}
			name := v.Name.Local
			switch name {
			case "p", "tbl", "ins", "del", "moveFrom", "moveTo":
				if name != "tbl" || !hasBindingKind(active, "tbl") {
					b := &contentBinding{depth: depth, kind: name}
					if name != "p" && name != "tbl" {
						fmt.Fprintf(&b.events, "%s:id=%q;author=%q;date=%q;", name, attrValue(v.Attr, "id"), attrValue(v.Attr, "author"), attrValue(v.Attr, "date"))
					}
					active = append(active, b)
				}
			}
			switch name {
			case "tbl", "tr", "tc":
				emit("<" + name + ">")
			case "footnoteReference", "endnoteReference":
				emit(fmt.Sprintf("%s=%q;", name, attrValue(v.Attr, "id")))
				for _, b := range active {
					if b.kind == "p" {
						b.hasNote = true
					}
				}
			case "fldSimple":
				simpleFieldDepth++
				emit(fmt.Sprintf("field=%q;", strings.Join(strings.Fields(attrValue(v.Attr, "instr")), " ")))
			case "fldChar":
				switch attrValue(v.Attr, "fldCharType") {
				case "begin":
					fieldResults = append(fieldResults, false)
				case "separate":
					if len(fieldResults) > 0 {
						fieldResults[len(fieldResults)-1] = true
					}
				case "end":
					if len(fieldResults) > 0 {
						fieldResults = fieldResults[:len(fieldResults)-1]
					}
				}
			case "t", "delText", "instrText", "delInstrText":
				textDepth = depth
			}
		case xml.CharData:
			cached := simpleFieldDepth > 0
			for _, result := range fieldResults {
				cached = cached || result
			}
			if textDepth > 0 && !cached {
				for _, b := range active {
					b.text.Write(v)
				}
			}
		case xml.EndElement:
			if bindingWord(v.Name) {
				switch v.Name.Local {
				case "tbl", "tr", "tc":
					emit("</" + v.Name.Local + ">")
				case "fldSimple":
					simpleFieldDepth--
				}
			}
			if textDepth == depth {
				textDepth = 0
			}
			if len(active) > 0 && active[len(active)-1].depth == depth {
				b := active[len(active)-1]
				if b.text.Len() > 0 {
					fmt.Fprintf(&b.events, "text=%q;", b.text.String())
				}
				key := part + ":" + contentHash([]byte(b.events.String()))
				switch b.kind {
				case "p":
					if b.hasNote {
						snapshot.NoteBindings[key]++
					}
				case "tbl":
					snapshot.TableContent[key]++
				default:
					snapshot.RevisionContent[key]++
				}
				active = active[:len(active)-1]
			}
			depth--
		}
	}
}

func bindingImage(name xml.Name) bool {
	return name.Local == "blip" && (name.Space == "http://schemas.openxmlformats.org/drawingml/2006/main" || name.Space == "http://purl.oclc.org/ooxml/drawingml/main") ||
		name.Local == "imagedata" && name.Space == "urn:schemas-microsoft-com:vml"
}

// bindingSubtree re-encodes expanded names, preserving inherited namespaces for
// the existing formula canonicalizer without introducing a second definition.
func bindingSubtree(decoder *xml.Decoder, start xml.StartElement) ([]byte, error) {
	var body bytes.Buffer
	encoder := xml.NewEncoder(&body)
	if err := encoder.EncodeToken(start); err != nil {
		return nil, err
	}
	for depth := 1; depth > 0; {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		switch token.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
		if err := encoder.EncodeToken(token); err != nil {
			return nil, err
		}
	}
	if err := encoder.Flush(); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

func hasBindingKind(bindings []*contentBinding, kind string) bool {
	for _, b := range bindings {
		if b.kind == kind {
			return true
		}
	}
	return false
}
