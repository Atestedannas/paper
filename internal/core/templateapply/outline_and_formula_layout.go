package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	outlineLeakLevelPattern  = regexp.MustCompile(`<w:outlineLvl\b[^>]*\bw:val="([0-8])"[^>]*/>`)
	outlineBodyLevel9Pattern = regexp.MustCompile(`<w:outlineLvl\b[^>]*\bw:val="9"[^>]*/>`)
	outlineHeadingStylePat   = regexp.MustCompile(`(?i)<w:pStyle\b[^>]*\bw:val="(?:heading\s*[1-9]|标题\s*[1-9])"[^>]*/>`)
	tallMathConstructPattern = regexp.MustCompile(`<m:(?:f|rad|nary|m|sSup|sSub|sSubSup|limLow|limUpp)(?:\s|>|/)`)
	displayFormulaNumPattern = regexp.MustCompile(`[\(（]\s*\d+(?:[-.．]\d+)?\s*[\)）]`)
	pPrTabsBlockPattern      = regexp.MustCompile(`(?s)<w:tabs\b[^>]*>.*?</w:tabs>|<w:tabs\b[^>]*/>`)
	exactLineRuleAttrPattern = regexp.MustCompile(`(\bw:lineRule=")exact(")`)
)

// desiredOutlineLevelForRole 返回标题类角色的标准 OOXML 大纲级别（0..3 对应 1..4 级标题）。
func desiredOutlineLevelForRole(role string) (int, bool) {
	switch role {
	case "heading_1", "references_title", "acknowledgements_title", "appendix_title":
		return 0, true
	case "heading_2":
		return 1, true
	case "heading_3":
		return 2, true
	case "heading_4":
		return 3, true
	default:
		return 0, false
	}
}

func isNonHeadingBodyLikeRole(role string) bool {
	switch role {
	case "body", "body_list", "abstract_body", "abstract_en_body",
		"references", "acknowledgements", "appendix",
		"figure_caption", "table_caption", "keywords_cn", "keywords_en":
		return true
	default:
		return false
	}
}

// paragraphHasHeadingOutlineLeak 检测非标题正文/题注段落是否残留了会污染 Word 自动目录的标题大纲级别。
func paragraphHasHeadingOutlineLeak(paraXML string) bool {
	if outlineBodyLevel9Pattern.MatchString(paraXML) {
		return false
	}
	return outlineLeakLevelPattern.MatchString(paraXML) || outlineHeadingStylePat.MatchString(paraXML)
}

// hasMathTypeObject 检测段落是否嵌入 MathType / Word OLE 公式对象。
func hasMathTypeObject(paraXML string) bool {
	if !strings.Contains(paraXML, "<w:object") {
		return false
	}
	lower := strings.ToLower(paraXML)
	return strings.Contains(lower, "oleobject") ||
		strings.Contains(lower, "equation.") ||
		strings.Contains(lower, "dsmt") ||
		strings.Contains(lower, "mathtype") ||
		strings.Contains(lower, "v:imagedata")
}

// hasTallMathElement 检测段落是否包含独立公式、复杂 OMML 公式结构或 MathType/OLE 公式对象。
func hasTallMathElement(paraXML string) bool {
	if strings.Contains(paraXML, "<m:oMathPara") || hasMathTypeObject(paraXML) {
		return true
	}
	return strings.Contains(paraXML, "<m:oMath") && tallMathConstructPattern.MatchString(paraXML)
}

// NormalizeDisplayFormulaTabStops 为独立编号公式段落按当前模板真实版心宽度动态注入居中与右对齐双制表位，
// 同时清除首行缩进并将残留的 exact 固定行距放宽为 atLeast 以防止公式上下被裁切。
func NormalizeDisplayFormulaTabStops(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changes := NormalizeDisplayFormulaTabStopsInDocumentXML(string(content), profile, assignments)
	if changes == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return changes, nil
}

// NormalizeDisplayFormulaTabStopsInDocumentXML 在内存 XML 上执行独立编号公式双制表位动态对齐与防裁切。
func NormalizeDisplayFormulaTabStopsInDocumentXML(
	documentXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, int) {
	if strings.TrimSpace(documentXML) == "" || (!strings.Contains(documentXML, "<m:oMath") && !strings.Contains(documentXML, "<w:object")) {
		return documentXML, 0
	}
	printableW := tablePrintableWidthTwips(templateprofile.PageSetupRule{})
	if profile != nil {
		printableW = tablePrintableWidthTwips(profile.PageSetup)
	}
	centerPos := printableW / 2
	targetTabs := fmt.Sprintf(`<w:tabs><w:tab w:val="center" w:pos="%d"/><w:tab w:val="right" w:pos="%d"/></w:tabs>`, centerPos, printableW)

	remapped := remapRoleAssignments(documentXML, assignments)
	roleByParaID := make(map[string]string, len(remapped))
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if strings.HasPrefix(strings.ToUpper(a.NodeID), "P:") {
			roleByParaID[strings.ToUpper(a.NodeID)] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	changes := 0
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") || (!strings.Contains(elem, "<m:oMath") && !hasMathTypeObject(elem)) {
			return elem
		}
		if strings.Contains(elem, "<w:tbl") || strings.Contains(elem, "<w:fldChar") || strings.Contains(elem, "<w:txbxContent") {
			return elem
		}
		role := roleByIndex[elemIdx]
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			if r, ok := roleByParaID["P:"+strings.ToUpper(id)]; ok {
				role = r
			}
		}
		if !isDisplayNumberedFormulaParagraph(elem, role) {
			return elem
		}

		next := upsertParagraphTabsXML(elem, targetTabs)
		next = clearDisplayFormulaFirstLineIndent(next)
		if hasTallMathElement(next) && strings.Contains(next, `w:lineRule="exact"`) {
			next = exactLineRuleAttrPattern.ReplaceAllString(next, `${1}atLeast${2}`)
		}
		if next != elem {
			changes++
		}
		return next
	})
	return updated, changes
}

func isDisplayNumberedFormulaParagraph(paraXML, role string) bool {
	if role == "formula" {
		return true
	}
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	if !displayFormulaNumPattern.MatchString(plain) {
		return false
	}
	if strings.Contains(paraXML, "<m:oMathPara") {
		return true
	}
	// 排除包含长中文散文的行内公式段落（兼容 OMML 与 MathType/OLE 对象）
	hanCount := 0
	for _, r := range plain {
		if r >= 0x4E00 && r <= 0x9FFF {
			hanCount++
		}
	}
	return hanCount <= 4 && len([]rune(plain)) <= 24
}

func upsertParagraphTabsXML(paraXML, targetTabs string) string {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc == nil {
		openEnd := strings.Index(paraXML, ">")
		if openEnd < 0 {
			return paraXML
		}
		return paraXML[:openEnd+1] + "<w:pPr>" + targetTabs + "</w:pPr>" + paraXML[openEnd+1:]
	}
	pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
	if strings.Contains(pPr, targetTabs) {
		return paraXML
	}
	var nextPPr string
	if pPrTabsBlockPattern.MatchString(pPr) {
		nextPPr = pPrTabsBlockPattern.ReplaceAllString(pPr, targetTabs)
	} else {
		insertAt := -1
		for _, marker := range []string{"<w:spacing", "<w:ind", "<w:jc", "</w:pPr>"} {
			if idx := strings.Index(pPr, marker); idx >= 0 && (insertAt < 0 || idx < insertAt) {
				insertAt = idx
			}
		}
		if insertAt < 0 {
			return paraXML
		}
		nextPPr = pPr[:insertAt] + targetTabs + pPr[insertAt:]
	}
	return paraXML[:pPrLoc[0]] + nextPPr + paraXML[pPrLoc[1]:]
}

func clearDisplayFormulaFirstLineIndent(paraXML string) string {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc == nil {
		return paraXML
	}
	pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
	indLoc := targetedIndTagPattern.FindStringIndex(pPr)
	if indLoc == nil {
		insertAt := strings.Index(pPr, "</w:pPr>")
		if insertAt < 0 {
			return paraXML
		}
		return paraXML[:pPrLoc[0]] + pPr[:insertAt] + `<w:ind w:firstLine="0" w:firstLineChars="0"/>` + pPr[insertAt:] + paraXML[pPrLoc[1]:]
	}
	indTag := pPr[indLoc[0]:indLoc[1]]
	if strings.Contains(indTag, `w:firstLine="0"`) && strings.Contains(indTag, `w:firstLineChars="0"`) {
		return paraXML
	}
	wantInd := `<w:ind w:firstLine="0" w:firstLineChars="0"/>`
	// 若已有 left/right 等属性则保留，仅覆写首行缩进
	if strings.Contains(indTag, "w:left=") || strings.Contains(indTag, "w:right=") || strings.Contains(indTag, "w:hanging=") {
		cleaned := regexp.MustCompile(`\s*w:firstLine(?:Chars)?="[^"]*"`).ReplaceAllString(indTag, "")
		wantInd = strings.TrimSuffix(cleaned, "/>") + ` w:firstLine="0" w:firstLineChars="0"/>`
	}
	if wantInd == indTag {
		return paraXML
	}
	return paraXML[:pPrLoc[0]] + pPr[:indLoc[0]] + wantInd + pPr[indLoc[1]:] + paraXML[pPrLoc[1]:]
}

// suppressUnusedImportGuard 仅确保 strconv 在后续扩展时保留（此处直接用于解析）
func formatTwipsAttr(v int) string {
	return strconv.Itoa(v)
}
