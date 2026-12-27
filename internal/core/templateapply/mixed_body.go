package templateapply

import (
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var benignMarkerPattern = regexp.MustCompile(`<w:(?:bookmarkStart|bookmarkEnd|lastRenderedPageBreak)\b[^>]*/>|<w:(?:bookmarkStart|bookmarkEnd|lastRenderedPageBreak)\b[^>]*></w:(?:bookmarkStart|bookmarkEnd|lastRenderedPageBreak)>`)

func extractBenignMarkersSignature(raw string) string {
	return strings.Join(benignMarkerPattern.FindAllString(raw, -1), "|")
}

func isBenignTempBookmarkName(name string) bool {
	return name == "_GoBack" || strings.HasPrefix(name, "_Hlk")
}

func xmlAttrValue(attrs []xml.Attr, local string) string {
	for _, attr := range attrs {
		if attr.Name.Local == local && (attr.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" || attr.Name.Space == "w" || attr.Name.Space == "") {
			return attr.Value
		}
	}
	return ""
}

// 仅靠模板采样不足以授权混排段落改写；但只要当前模板或用户审订提供了权威规则，
// 即可在保留局部加粗/斜体/颜色/上下标等 run 级语义的前提下统一段属性与基础字体字号。
func mixedBodyEligible(profile *templateprofile.Profile, assignment roleclassify.Assignment) bool {
	if profile == nil || !mixedBodySupportedRole(assignment.Role) || !mixedBodyEligibleReason(assignment.ReviewReason) {
		return false
	}
	rule, found := RoleStyleRequirementForAssignment(profile, assignment)
	if !found {
		return false
	}
	for name, evidence := range rule.PropertyEvidence {
		switch name {
		case "FontASCII", "FontHAnsi", "FontEastAsia", "FontSizeHalfPt", "Alignment", "Line", "FirstLineChars", "FirstLineTwips":
			if templateprofile.IsAuthoritativeRequirement(evidence) {
				return true
			}
		}
	}
	return false
}

func mixedBodySupportedRole(role string) bool {
	switch role {
	case "body", "body_list", "abstract_body", "abstract_en_body", "references", "acknowledgements", "appendix":
		return true
	default:
		return false
	}
}

func mixedBodyEligibleReason(reason string) bool {
	switch reason {
	case "mixed_body_emphasis_preserve_original",
		"mixed_body_formatting_preserve_original",
		"unresolved_body_style_preserve_original":
		return true
	default:
		return false
	}
}

func mixedBodyRule(rule templateprofile.StyleRule) templateprofile.StyleRule {
	rule.PropertyEvidence = maps.Clone(rule.PropertyEvidence)
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = make(map[string]templateprofile.PropertyEvidence)
	}
	for _, name := range []string{"Bold", "Italic", "FontHint", "FontCS", "FontCSTheme", "ComplexSizeHalfPt"} {
		delete(rule.PropertyEvidence, name)
	}
	rule.Bold, rule.BoldSet, rule.Italic, rule.ItalicSet = false, false, false, false
	rule.BoldEvidence, rule.ItalicEvidence, rule.FontHint = "", "", ""
	rule.FontCS, rule.FontCSTheme, rule.ComplexSizeHalfPt = "", "", ""
	block := func(name string) {
		evidence := rule.PropertyEvidence[name]
		evidence.State = "unresolved"
		const reason = "mixed_body_requires_explicit_requirement:"
		if !strings.HasPrefix(evidence.Source, reason) {
			evidence.Source = reason + evidence.Source
		}
		rule.PropertyEvidence[name] = evidence
	}
	// An instruction for Chinese text or line spacing does not authorize
	// changing unrelated local fonts, indentation or paragraph geometry.
	value := reflect.ValueOf(&rule).Elem()
	for _, name := range []string{
		"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS", "FontASCIITheme", "FontHAnsiTheme", "FontEastAsiaTheme", "FontCSTheme",
		"FontSizeHalfPt", "ComplexSizeHalfPt", "Alignment", "Line", "LineRule", "BeforeTwips", "AfterTwips", "BeforeLines", "AfterLines",
		"FirstLineChars", "FirstLineTwips", "LeftChars", "LeftTwips", "RightChars", "RightTwips", "HangingChars", "HangingTwips",
		"KeepNext", "KeepLines", "WidowControl", "OutlineLevel",
	} {
		if strings.HasPrefix(rule.PropertyEvidence[name].Source, "superseded_by_") {
			field := value.FieldByName(name)
			if field.IsValid() && field.CanSet() {
				field.SetZero()
			}
			continue
		}
		present := !value.FieldByName(name).IsZero()
		if set := value.FieldByName(name + "Set"); set.IsValid() && set.Bool() {
			present = true
		}
		if present && !mixedBodyPropertyExplicit(rule, name) {
			block(name)
		}
	}
	// A line value without an authorized mode may reinterpret the student's
	// existing spacing, even when the omitted mode has no sampled value.
	if (rule.Line != "" || rule.LineRule != "") && (rule.Line == "" || rule.LineRule == "" || !mixedBodyPropertyExplicit(rule, "Line") || !mixedBodyPropertyExplicit(rule, "LineRule")) {
		block("Line")
		block("LineRule")
	}
	return rule
}

func mixedBodyPropertyExplicit(rule templateprofile.StyleRule, name string) bool {
	evidence := rule.PropertyEvidence[name]
	return templateprofile.IsAuthoritativeRequirement(evidence)
}

// Only plain runs qualify. Fields, ranges, revisions and embedded objects may
// carry semantics across run boundaries and must remain under review.
func safeMixedBody(raw string) bool {
	_, safe := mixedBodySection(raw)
	return safe
}

// A direct section property is retained as an opaque formatting boundary;
// its original bytes must survive every repair of the surrounding prose.
func mixedBodySection(raw string) (string, bool) {
	const prefix = `<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`
	input := prefix + raw + `</root>`
	decoder := xml.NewDecoder(strings.NewReader(input))
	stack := []string{}
	benignBookmarkIDs := map[string]bool{}
	sectionStart, sectionEnd, paragraphs := -1, -1, 0
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			if len(stack) != 0 || paragraphs != 1 || sectionStart >= 0 && sectionEnd < 0 {
				return "", false
			}
			if sectionStart >= 0 {
				return input[sectionStart:sectionEnd], true
			}
			return "", true
		}
		if err != nil {
			return "", false
		}
		switch token := token.(type) {
		case xml.StartElement:
			name := token.Name.Local
			if len(stack) > 0 {
				if token.Name.Space != "http://schemas.openxmlformats.org/wordprocessingml/2006/main" && token.Name.Space != "w" {
					return "", false
				}
				parent := stack[len(stack)-1]
				if name == "sectPr" && (parent != "pPr" || len(stack) != 3) {
					return "", false
				}
				if sectionStart >= 0 && sectionEnd < 0 {
					switch name {
					case "headerReference", "footerReference", "type", "pgSz", "pgMar", "paperSrc", "pgBorders", "top", "left", "bottom", "right", "lnNumType", "pgNumType", "cols", "col", "formProt", "vAlign", "noEndnote", "titlePg", "textDirection", "bidi", "rtlGutter", "docGrid", "printerSettings", "footnotePr", "endnotePr", "numFmt", "numStart", "numRestart", "pos":
					default:
						return "", false
					}
					stack = append(stack, name)
					continue
				}
				switch parent {
				case "root":
					if name != "p" {
						return "", false
					}
					paragraphs++
				case "p":
					if name == "proofErr" {
						// Proofing flags carry no content or run formatting; retain them.
						kind := ""
						for _, attr := range token.Attr {
							if attr.Name.Local == "type" {
								kind = attr.Value
							}
						}
						switch kind {
						case "spellStart", "spellEnd", "gramStart", "gramEnd":
						default:
							return "", false
						}
					} else if name == "bookmarkStart" {
						id := xmlAttrValue(token.Attr, "id")
						bmName := xmlAttrValue(token.Attr, "name")
						if id == "" || !isBenignTempBookmarkName(bmName) {
							return "", false
						}
						benignBookmarkIDs[id] = true
					} else if name == "bookmarkEnd" {
						id := xmlAttrValue(token.Attr, "id")
						if id == "" || !benignBookmarkIDs[id] {
							return "", false
						}
					} else if name != "pPr" && name != "r" && name != "hyperlink" {
						return "", false
					}
				case "hyperlink":
					// 超链接内仅允许安全文本 run 与校对标记，防止跨界边界或嵌套风险。
					if name != "r" && name != "proofErr" {
						return "", false
					}
				case "proofErr", "bookmarkStart", "bookmarkEnd", "lastRenderedPageBreak":
					return "", false
				case "r":
					switch name {
					case "rPr", "t", "tab", "br", "cr", "noBreakHyphen", "softHyphen", "lastRenderedPageBreak":
					default:
						return "", false
					}
				case "tab", "br", "cr", "noBreakHyphen", "softHyphen":
					return "", false
				case "pPr", "rPr":
					if name == "sectPr" {
						if parent != "pPr" || len(stack) != 3 || sectionStart >= 0 {
							return "", false
						}
						sectionStart = offset
					} else if strings.HasSuffix(name, "Change") || name == "cs" || name == "rtl" {
						return "", false
					}
				default:
					// Property elements may contain ordinary nested property values.
					if name == "p" || name == "r" || name == "t" {
						return "", false
					}
				}
			}
			stack = append(stack, name)
		case xml.EndElement:
			if token.Name.Local == "sectPr" && len(stack) == 4 {
				sectionEnd = int(decoder.InputOffset())
			}
			stack = stack[:len(stack)-1]
		case xml.Comment, xml.Directive, xml.ProcInst:
			return "", false
		case xml.CharData:
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				if (parent == "proofErr" || parent == "bookmarkStart" || parent == "bookmarkEnd" || parent == "lastRenderedPageBreak") && strings.TrimSpace(string(token)) != "" {
					return "", false
				}
			}
		}
	}
}

// The write whitelist changes font slots and sizes, never emphasis. Compare
// every other byte in every run before accepting the candidate paragraph.
func applyMixedBodyStyle(raw string, style paragraphStyle) string {
	sectionBefore, safe := mixedBodySection(raw)
	if !safe {
		return raw
	}
	markersBefore := extractBenignMarkersSignature(raw)
	before := runPattern.FindAllString(raw, -1)
	style.complexFont, style.complexSize, style.fontHint = "", "", ""
	next := applyParagraphProperties(raw, style)
	next = runPattern.ReplaceAllStringFunc(next, func(run string) string {
		runStyle := style
		text := paragraphPlainText(run)
		if !templateprofile.FontSlotApplies("FontASCII", text) {
			runStyle.asciiFont = ""
		}
		if !templateprofile.FontSlotApplies("FontHAnsi", text) {
			runStyle.hAnsiFont = ""
		}
		if !templateprofile.FontSlotApplies("FontEastAsia", text) {
			runStyle.eastAsiaFont = ""
		}
		return applyRunProperties(run, runStyle)
	})
	after := runPattern.FindAllString(next, -1)
	sectionAfter, safe := mixedBodySection(next)
	if !safe || sectionBefore != sectionAfter || markersBefore != extractBenignMarkersSignature(next) {
		return raw
	}
	if len(before) != len(after) {
		return raw
	}
	for i := range before {
		if mixedRunProtectedXML(before[i]) != mixedRunProtectedXML(after[i]) {
			return raw
		}
	}
	return next
}

// Canonicalize property order because the OOXML patcher orders rPr children.
// Everything except the font attributes and size actually authorized for this
// repair remains in the signature, including hint and complex-script settings.
func mixedRunProtectedXML(run string) string {
	decoder := xml.NewDecoder(strings.NewReader(`<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + run + `</root>`))
	var content strings.Builder
	var properties []string
	inProperties := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "invalid:" + run
		}
		switch element := token.(type) {
		case xml.StartElement:
			if element.Name.Local == "rPr" {
				inProperties = true
				continue
			}
			if inProperties {
				attrs := []string{}
				for _, attr := range element.Attr {
					if element.Name.Local == "rFonts" {
						switch attr.Name.Local {
						case "ascii", "hAnsi", "eastAsia", "asciiTheme", "hAnsiTheme", "eastAsiaTheme":
							continue
						}
					}
					if element.Name.Local == "sz" && attr.Name.Local == "val" {
						continue
					}
					attrs = append(attrs, fmt.Sprint(attr))
				}
				if (element.Name.Local == "rFonts" || element.Name.Local == "sz") && len(attrs) == 0 {
					continue
				}
				sort.Strings(attrs)
				properties = append(properties, fmt.Sprint(element.Name, attrs))
				continue
			}
			content.WriteString(fmt.Sprint(element))
		case xml.EndElement:
			if element.Name.Local == "rPr" {
				inProperties = false
				continue
			}
			if !inProperties {
				content.WriteString(fmt.Sprint(element))
			}
		default:
			if inProperties {
				properties = append(properties, fmt.Sprint(token))
			} else {
				content.WriteString(fmt.Sprint(token))
			}
		}
	}
	sort.Strings(properties)
	return content.String() + strings.Join(properties, "|")
}
