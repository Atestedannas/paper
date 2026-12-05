package templateapply

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
)

const splitMathWordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const splitMathNS = "http://schemas.openxmlformats.org/officeDocument/2006/math"
const splitMathIDNS = "http://schemas.microsoft.com/office/word/2010/wordml"

// NumberedMathSplit records a format-only host split. Every original run, math
// object and paragraph identity is retained; FormulaNodeID is newly allocated.
type NumberedMathSplit struct {
	BodyNodeID    string `json:"body_node_id"`
	FormulaNodeID string `json:"formula_node_id"`
	MathSHA256    string `json:"omath_sha256"`
	FormulaText   string `json:"formula_text"`
	start, end    int
	replacement   string
}

type splitMathElement struct {
	xml.StartElement
	start, openEnd, closeStart, end int
	children                        []*splitMathElement
	parent                          *splitMathElement
	text                            string
	opaque, externallyScoped        bool
}

func (e *splitMathElement) is(namespace, local string) bool {
	return e.Name.Space == namespace && e.Name.Local == local
}

func (e *splitMathElement) attr(namespace, local string) string {
	for _, a := range e.Attr {
		if a.Name.Space == namespace && a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// PlanNumberedMathSplits handles only a terminal, single-row equation array with
// an explicit # plus chapter number. Ordinary inline variables are never moved.
func PlanNumberedMathSplits(documentXML string, assignments []roleclassify.Assignment) ([]NumberedMathSplit, error) {
	root, elements, err := readSplitMathElements(documentXML)
	if err != nil {
		return nil, err
	}
	if root == nil || !root.is(splitMathWordNS, "document") {
		return nil, fmt.Errorf("numbered-math split requires a Word document")
	}
	eligible := map[string]bool{}
	for _, assignment := range assignments {
		if assignment.Role == "body" && assignment.Trusted && assignment.ReviewReason == "" && slices.Contains(assignment.Evidence, "ooxml:inline_math_body_prose") {
			eligible[assignment.NodeID] = true
		}
	}
	ids := map[string]int{}
	for _, e := range elements {
		if e.is(splitMathWordNS, "p") {
			for _, attr := range e.Attr {
				if attr.Name.Local == "paraId" && (attr.Name.Space == splitMathIDNS || attr.Name.Space == splitMathWordNS) && attr.Value != "" {
					ids[strings.ToUpper(attr.Value)]++
				}
			}
		}
	}
	var plan []NumberedMathSplit
	for _, p := range elements {
		id := p.attr(splitMathIDNS, "paraId")
		if !p.is(splitMathWordNS, "p") || p.parent == nil || !p.parent.is(splitMathWordNS, "body") || p.parent.parent != root || p.externallyScoped || !eligible["p:"+id] || ids[strings.ToUpper(id)] != 1 || !validSplitMathID(id) || len(p.children) < 2 {
			continue
		}
		math := p.children[len(p.children)-1]
		formulaText, ok := numberedMathTail(math)
		if !ok || strings.TrimSpace(documentXML[math.end:p.closeStart]) != "" || !safeSplitMathHost(p, documentXML) {
			continue
		}
		rawMath := documentXML[math.start:math.end]
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(rawMath)))
		newID := ""
		for attempt := 0; ; attempt++ {
			seed := id + ":" + digest + ":" + strconv.Itoa(attempt)
			hash := sha256.Sum256([]byte(seed))
			candidate := fmt.Sprintf("%08X", (uint32(hash[0])<<24|uint32(hash[1])<<16|uint32(hash[2])<<8|uint32(hash[3]))&0x7fffffff)
			if candidate != "00000000" && ids[candidate] == 0 {
				newID = candidate
				ids[candidate] = 1
				break
			}
		}
		// The new formula must not inherit the body's two-character first line.
		// Retain line spacing, but do not copy body alignment, pagination or fonts.
		spacing := ""
		for _, child := range p.children {
			if child.is(splitMathWordNS, "pPr") {
				for _, property := range child.children {
					if property.is(splitMathWordNS, "spacing") {
						spacing = documentXML[property.start:property.end]
					}
				}
			}
		}
		formula := `<w:p xmlns:w="` + splitMathWordNS + `" xmlns:m="` + splitMathNS + `" xmlns:w14="` + splitMathIDNS + `" w14:paraId="` + newID + `"><w:pPr>` + spacing + `<w:ind w:firstLine="0" w:firstLineChars="0"/></w:pPr><m:oMathPara>` + rawMath + `</m:oMathPara></w:p>`
		replacement := documentXML[p.start:math.start] + documentXML[math.end:p.end] + formula
		plan = append(plan, NumberedMathSplit{BodyNodeID: "p:" + id, FormulaNodeID: "p:" + newID, MathSHA256: digest, FormulaText: formulaText, start: p.start, end: p.end, replacement: replacement})
	}
	return plan, nil
}

// SplitTrailingNumberedMath repairs only candidates freshly planned from this
// file. A second call has no terminal mixed paragraph and leaves the ZIP intact.
func SplitTrailingNumberedMath(ctx context.Context, path string, assignments []roleclassify.Assignment) ([]NumberedMathSplit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open numbered-math split document: %w", err)
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("numbered-math split document has no main part")
	}
	plan, err := PlanNumberedMathSplits(string(document), assignments)
	if err != nil || len(plan) == 0 {
		return plan, err
	}
	updated := string(document)
	for i := len(plan) - 1; i >= 0; i-- {
		item := plan[i]
		updated = updated[:item.start] + item.replacement + updated[item.end:]
	}
	if _, _, err := readSplitMathElements(updated); err != nil {
		return nil, fmt.Errorf("validate numbered-math split output: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := pkg.Set("word/document.xml", []byte(updated)); err != nil {
		return nil, fmt.Errorf("stage numbered-math split: %w", err)
	}
	if err := pkg.Write(path); err != nil {
		return nil, fmt.Errorf("write numbered-math split: %w", err)
	}
	return plan, nil
}

// ValidateNumberedMathSplits rebinds the saved prose/formula identities and the
// exact original OMML bytes. This verifies structure, not rendered layout.
func ValidateNumberedMathSplits(path string, plan []NumberedMathSplit) error {
	if len(plan) == 0 {
		return nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return fmt.Errorf("open saved numbered-math split: %w", err)
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		return fmt.Errorf("saved numbered-math split has no main part")
	}
	_, elements, err := readSplitMathElements(string(document))
	if err != nil {
		return err
	}
	byID := map[string][]*splitMathElement{}
	for _, element := range elements {
		if element.is(splitMathWordNS, "p") {
			id := element.attr(splitMathIDNS, "paraId")
			key := strings.ToUpper("p:" + id)
			byID[key] = append(byID[key], element)
		}
	}
	for _, split := range plan {
		body, formula := byID[strings.ToUpper(split.BodyNodeID)], byID[strings.ToUpper(split.FormulaNodeID)]
		if len(body) != 1 || len(formula) != 1 || formula[0].parent != body[0].parent || body[0].parent == nil || !body[0].parent.is(splitMathWordNS, "body") {
			return fmt.Errorf("saved numbered-math split %s has ambiguous paragraph identities", split.BodyNodeID)
		}
		if formula[0].start < body[0].end || strings.TrimSpace(string(document[body[0].end:formula[0].start])) != "" {
			return fmt.Errorf("saved numbered-math split %s no longer follows its prose", split.FormulaNodeID)
		}
		paragraph := formula[0]
		if len(paragraph.children) != 2 || !paragraph.children[0].is(splitMathWordNS, "pPr") || !paragraph.children[1].is(splitMathNS, "oMathPara") || len(paragraph.children[1].children) != 1 {
			return fmt.Errorf("saved numbered-math split %s lost its display container", split.FormulaNodeID)
		}
		math := paragraph.children[1].children[0]
		if !math.is(splitMathNS, "oMath") || fmt.Sprintf("%x", sha256.Sum256(document[math.start:math.end])) != split.MathSHA256 || splitMathText(math) != split.FormulaText {
			return fmt.Errorf("saved numbered-math split %s changed original OMML", split.FormulaNodeID)
		}
	}
	return nil
}

var splitMathIDPattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}$`)
var splitMathNumberPattern = regexp.MustCompile(`^[1-9][0-9]*[-.][1-9][0-9]*$`)

func validSplitMathID(id string) bool { return splitMathIDPattern.MatchString(id) }

func numberedMathTail(math *splitMathElement) (string, bool) {
	if !math.is(splitMathNS, "oMath") || len(math.children) != 1 || !math.children[0].is(splitMathNS, "eqArr") {
		return "", false
	}
	array := math.children[0]
	var row *splitMathElement
	for index, child := range array.children {
		if child.is(splitMathNS, "e") && row == nil {
			row = child
		} else if !child.is(splitMathNS, "eqArrPr") || index != 0 {
			return "", false
		}
	}
	if row == nil || len(row.children) < 3 {
		return "", false
	}
	marker, number := row.children[len(row.children)-2], row.children[len(row.children)-1]
	if !marker.is(splitMathNS, "r") || strings.TrimSpace(splitMathText(marker)) != "#" || !number.is(splitMathNS, "d") || !splitMathNumberPattern.MatchString(splitMathText(number)) || strings.Count(splitMathText(math), "#") != 1 {
		return "", false
	}
	return splitMathText(math), true
}

func splitMathText(e *splitMathElement) string {
	if e.is(splitMathNS, "t") || e.is(splitMathWordNS, "t") {
		return e.text
	}
	var text strings.Builder
	for _, child := range e.children {
		text.WriteString(splitMathText(child))
	}
	return text.String()
}

func safeSplitMathHost(p *splitMathElement, raw string) bool {
	ordinary := ""
	properties := 0
	for _, attr := range p.Attr {
		if attr.Name.Local == "paraId" && attr.Name.Space != splitMathIDNS {
			return false
		}
	}
	var safe func(*splitMathElement) bool
	safe = func(e *splitMathElement) bool {
		if e.opaque || e.externallyScoped || e.Name.Space != splitMathWordNS && e.Name.Space != splitMathNS {
			return false
		}
		if e.Name.Local != "t" && strings.TrimSpace(e.text) != "" {
			return false
		}
		prefix := "<w:"
		if e.Name.Space == splitMathNS {
			prefix = "<m:"
		}
		if !strings.HasPrefix(raw[e.start:e.openEnd], prefix+e.Name.Local) {
			return false
		}
		for _, attr := range e.Attr {
			if attr.Name.Space == "xmlns" && !(attr.Name.Local == "w" && attr.Value == splitMathWordNS || attr.Name.Local == "m" && attr.Value == splitMathNS || attr.Name.Local == "w14" && attr.Value == splitMathIDNS) {
				return false
			}
		}
		if e.Name.Space == splitMathWordNS {
			switch e.Name.Local {
			case "p", "pPr", "r", "rPr", "t", "spacing", "ind", "jc", "widowControl", "keepNext", "keepLines", "pageBreakBefore", "rFonts", "b", "bCs", "i", "iCs", "caps", "smallCaps", "strike", "dstrike", "outline", "shadow", "emboss", "imprint", "noProof", "snapToGrid", "vanish", "webHidden", "color", "w", "kern", "position", "sz", "szCs", "highlight", "u", "effect", "bdr", "shd", "fitText", "vertAlign", "rtl", "cs", "em", "lang", "eastAsianLayout", "specVanish", "rStyle":
			default:
				return false
			}
			if e.Name.Local == "keepNext" || e.Name.Local == "keepLines" || e.Name.Local == "pageBreakBefore" {
				value := e.attr(splitMathWordNS, "val")
				if value != "0" && value != "false" && value != "off" {
					return false
				}
			}
		}
		if e.is(splitMathWordNS, "pPr") {
			spacingCount := 0
			for _, child := range e.children {
				if child.is(splitMathWordNS, "rPr") || child.is(splitMathWordNS, "p") {
					return false
				}
				if child.is(splitMathWordNS, "spacing") {
					spacingCount++
					for _, attr := range child.Attr {
						if attr.Name.Space != splitMathWordNS || attr.Name.Local != "line" && attr.Name.Local != "lineRule" {
							return false
						}
					}
				}
			}
			if spacingCount > 1 {
				return false
			}
		}
		for _, child := range e.children {
			if !safe(child) {
				return false
			}
		}
		return true
	}
	if !safe(p) {
		return false
	}
	for i, child := range p.children[:len(p.children)-1] {
		switch {
		case child.is(splitMathWordNS, "pPr"):
			properties++
			if i != 0 || properties != 1 {
				return false
			}
		case child.is(splitMathWordNS, "r"):
			ordinary += splitMathText(child)
		case child.is(splitMathNS, "oMath"):
			if strings.Contains(splitMathText(child), "#") {
				return false
			}
		default:
			return false
		}
	}
	return len([]rune(strings.TrimSpace(ordinary))) >= 12 && strings.ContainsAny(ordinary, "。！？；;，,：:")
}

func readSplitMathElements(raw string) (*splitMathElement, []*splitMathElement, error) {
	decoder := xml.NewDecoder(strings.NewReader(raw))
	var root, current *splitMathElement
	var elements []*splitMathElement
	fieldDepth, bookmarkDepth := 0, 0
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			if current != nil {
				return nil, nil, fmt.Errorf("numbered-math XML has an unclosed element")
			}
			return root, elements, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("parse numbered-math split XML: %w", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			attrs := map[xml.Name]bool{}
			for _, attr := range value.Attr {
				if attrs[attr.Name] {
					return nil, nil, fmt.Errorf("numbered-math XML has duplicate expanded attributes")
				}
				attrs[attr.Name] = true
			}
			e := &splitMathElement{StartElement: value, start: offset, openEnd: int(decoder.InputOffset()), parent: current}
			if e.is(splitMathWordNS, "p") {
				e.externallyScoped = fieldDepth != 0 || bookmarkDepth != 0
			}
			if current == nil {
				if root != nil {
					return nil, nil, fmt.Errorf("numbered-math XML has multiple roots")
				}
				root = e
			} else {
				current.children = append(current.children, e)
			}
			current = e
			elements = append(elements, e)
			if e.is(splitMathWordNS, "fldChar") {
				switch e.attr(splitMathWordNS, "fldCharType") {
				case "begin":
					fieldDepth++
				case "end":
					fieldDepth--
				}
			}
			if e.is(splitMathWordNS, "bookmarkStart") {
				bookmarkDepth++
			} else if e.is(splitMathWordNS, "bookmarkEnd") {
				bookmarkDepth--
			}
		case xml.EndElement:
			current.closeStart, current.end = offset, int(decoder.InputOffset())
			current = current.parent
		case xml.CharData:
			if current != nil {
				current.text += string(value)
			} else if strings.TrimSpace(string(value)) != "" {
				return nil, nil, fmt.Errorf("numbered-math XML has text outside its root")
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			for e := current; e != nil; e = e.parent {
				e.opaque = true
			}
		}
	}
}
