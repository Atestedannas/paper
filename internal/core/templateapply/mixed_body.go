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
	return name == "_GoBack" || strings.HasPrefix(name, "_Hlk") || strings.HasPrefix(name, "OLE_LINK")
}

func xmlAttrValue(attrs []xml.Attr, local string) string {
	for _, attr := range attrs {
		if attr.Name.Local == local && (attr.Name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main" || attr.Name.Space == "w" || attr.Name.Space == "") {
			return attr.Value
		}
	}
	return ""
}

// 仅靠零星模板采样不足以授权混排段落改写；只要当前模板/用户审订提供了权威规则，
// 或者在纯局部强调混排（mixed_body_emphasis_preserve_original）场景下拥有高一致性模板采样（SampleCount>=3 且 resolved），
// 即可在保留局部加粗/斜体/颜色/上下标/脚注引用/行内公式等 run 级语义的前提下统一段属性与基础字体字号。
func mixedBodyEligible(profile *templateprofile.Profile, assignment roleclassify.Assignment) bool {
	if profile == nil || !mixedBodySupportedRole(assignment.Role) || !mixedBodyEligibleReason(assignment.ReviewReason) {
		return false
	}
	rule, found := RoleStyleRequirementForAssignment(profile, assignment)
	if !found {
		return false
	}
	allowSampled := assignment.ReviewReason == "mixed_body_emphasis_preserve_original" && rule.SampleCount >= 3
	allowPureExemplarFormatting := assignment.ReviewReason == "mixed_body_formatting_preserve_original" && rule.SampleCount >= 3 && !hasExplicitOrReviewedProperty(rule)
	for name, evidence := range rule.PropertyEvidence {
		switch name {
		case "FontASCII", "FontHAnsi", "FontEastAsia", "FontSizeHalfPt", "Alignment", "Line", "FirstLineChars", "FirstLineTwips":
			if templateprofile.IsAuthoritativeRequirement(evidence) ||
				(allowSampled && isHighConsensusSampledProperty(evidence)) ||
				(allowPureExemplarFormatting && isPureExemplarSampledProperty(evidence)) {
				return true
			}
		}
	}
	return false
}

func hasExplicitOrReviewedProperty(rule templateprofile.StyleRule) bool {
	for _, evidence := range rule.PropertyEvidence {
		if evidence.State != "resolved" {
			continue
		}
		if strings.HasPrefix(evidence.Source, "explicit_requirement:") ||
			strings.HasPrefix(evidence.Source, "callout_requirement:") ||
			strings.HasPrefix(evidence.Source, "user_reviewed_requirement:") {
			return true
		}
	}
	return false
}

func isPureExemplarSampledProperty(evidence templateprofile.PropertyEvidence) bool {
	return isHighConsensusSampledProperty(evidence) && evidence.Source != "document_defaults"
}

func isHighConsensusSampledProperty(evidence templateprofile.PropertyEvidence) bool {
	if evidence.State != "resolved" {
		return false
	}
	src := strings.TrimSpace(evidence.Source)
	if src == "" || strings.HasPrefix(src, "mixed_body_requires_explicit_requirement:") || strings.HasPrefix(src, "superseded_by_") {
		return false
	}
	return true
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
	return mixedBodyRuleForReason(rule, "")
}

func mixedBodyRuleForReason(rule templateprofile.StyleRule, reviewReason string) templateprofile.StyleRule {
	allowSampled := reviewReason == "mixed_body_emphasis_preserve_original" && rule.SampleCount >= 3
	allowPureExemplarFormatting := reviewReason == "mixed_body_formatting_preserve_original" && rule.SampleCount >= 3 && !hasExplicitOrReviewedProperty(rule)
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
	isAllowed := func(name string) bool {
		if mixedBodyPropertyExplicit(rule, name) {
			return true
		}
		if allowSampled && isHighConsensusSampledProperty(rule.PropertyEvidence[name]) {
			return true
		}
		return allowPureExemplarFormatting && isPureExemplarSampledProperty(rule.PropertyEvidence[name])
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
		if present && !isAllowed(name) {
			block(name)
		}
	}
	// A line value without an authorized mode may reinterpret the student's
	// existing spacing, even when the omitted mode has no sampled value.
	if (rule.Line != "" || rule.LineRule != "") && (rule.Line == "" || rule.LineRule == "" || !isAllowed("Line") || !isAllowed("LineRule")) {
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

var mixedBodyOMathPattern = regexp.MustCompile(`(?s)<m:oMath\b[^>]*>.*?</m:oMath>|<m:oMath\b[^>]*/>`)

func extractOMathSignature(raw string) string {
	return strings.Join(mixedBodyOMathPattern.FindAllString(raw, -1), "|")
}

func isMixedBodySpecialRun(run string) bool {
	return strings.Contains(run, "<w:footnoteReference") ||
		strings.Contains(run, "<w:endnoteReference") ||
		strings.Contains(run, "<w:fldChar") ||
		strings.Contains(run, "<w:instrText") ||
		strings.Contains(run, "<m:oMath")
}

func isSafeInlineRefFieldInstr(instr string) bool {
	fields := strings.Fields(instr)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToUpper(fields[0]) {
	case "REF", "NOTEREF", "PAGEREF":
		return true
	default:
		return false
	}
}

// A direct section property is retained as an opaque formatting boundary;
// its original bytes must survive every repair of the surrounding prose.
func mixedBodySection(raw string) (string, bool) {
	const prefix = `<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">`
	input := prefix + raw + `</root>`
	decoder := xml.NewDecoder(strings.NewReader(input))
	stack := []string{}
	benignBookmarkIDs := map[string]bool{}
	sectionStart, sectionEnd, paragraphs := -1, -1, 0
	inMathDepth := 0
	fieldState := 0 // 0=outside, 1=seen begin (reading instrText), 2=seen separate (reading display result)
	var fieldInstr strings.Builder
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			if len(stack) != 0 || paragraphs != 1 || inMathDepth != 0 || fieldState != 0 || len(benignBookmarkIDs) != 0 || sectionStart >= 0 && sectionEnd < 0 {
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
			if inMathDepth > 0 {
				inMathDepth++
				stack = append(stack, name)
				continue
			}
			if len(stack) > 0 {
				isMathNS := token.Name.Space == "http://schemas.openxmlformats.org/officeDocument/2006/math" || token.Name.Space == "m"
				parent := stack[len(stack)-1]
				if isMathNS && name == "oMath" && parent == "p" {
					inMathDepth = 1
					stack = append(stack, name)
					continue
				}
				isW14NS := token.Name.Space == "http://schemas.microsoft.com/office/word/2010/wordml" || token.Name.Space == "w14"
				if isW14NS && ((parent == "rPr" && (name == "ligatures" || name == "numForm" || name == "numSpacing" || name == "stylisticSets" || name == "cntxtAlts")) ||
					(parent == "stylisticSets" && name == "styleSet")) {
					stack = append(stack, name)
					continue
				}
				if token.Name.Space != "http://schemas.openxmlformats.org/wordprocessingml/2006/main" && token.Name.Space != "w" {
					return "", false
				}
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
						delete(benignBookmarkIDs, id)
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
					case "rPr", "t", "tab", "br", "cr", "noBreakHyphen", "softHyphen", "lastRenderedPageBreak", "footnoteReference", "endnoteReference":
					case "fldChar":
						fldType := xmlAttrValue(token.Attr, "fldCharType")
						switch fldType {
						case "begin":
							if fieldState != 0 {
								return "", false
							}
							fieldState = 1
							fieldInstr.Reset()
						case "separate":
							if fieldState != 1 || !isSafeInlineRefFieldInstr(fieldInstr.String()) {
								return "", false
							}
							fieldState = 2
						case "end":
							if fieldState != 2 {
								return "", false
							}
							fieldState = 0
						default:
							return "", false
						}
					case "instrText":
						if fieldState != 1 {
							return "", false
						}
					default:
						return "", false
					}
				case "tab", "br", "cr", "noBreakHyphen", "softHyphen", "footnoteReference", "endnoteReference", "fldChar":
					return "", false
				case "instrText":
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
			if inMathDepth > 0 {
				inMathDepth--
			}
			if token.Name.Local == "sectPr" && len(stack) == 4 {
				sectionEnd = int(decoder.InputOffset())
			}
			stack = stack[:len(stack)-1]
		case xml.Comment, xml.Directive, xml.ProcInst:
			return "", false
		case xml.CharData:
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				if parent == "instrText" && fieldState == 1 {
					fieldInstr.Write(token)
				}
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
	omathBefore := extractOMathSignature(raw)
	before := runPattern.FindAllString(raw, -1)
	style.complexFont, style.complexSize, style.fontHint = "", "", ""
	next := applyParagraphProperties(raw, style)
	next = runPattern.ReplaceAllStringFunc(next, func(run string) string {
		if isMixedBodySpecialRun(run) {
			return run
		}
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
	if !safe || sectionBefore != sectionAfter || markersBefore != extractBenignMarkersSignature(next) || omathBefore != extractOMathSignature(next) {
		return raw
	}
	if len(before) != len(after) {
		return raw
	}
	for i := range before {
		if isMixedBodySpecialRun(before[i]) {
			if before[i] != after[i] {
				return raw
			}
			continue
		}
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
	decoder := xml.NewDecoder(strings.NewReader(`<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">` + run + `</root>`))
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
