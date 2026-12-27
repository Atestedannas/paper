package templateapply

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const (
	microStructureCodeBlock   = "code_block"
	microStructureCaptionNote = "caption_note"
)

var (
	captionNotePrefixPattern = regexp.MustCompile(`(?i)^\s*(?:(?:表|图)?注\s*[:：]|(?:数据|资料)?来源\s*[:：]|note\s*[:：]|source\s*[:：])`)
	codeMonospaceFonts       = []string{"consolas", "courier", "menlo", "monaco", "fira code", "jetbrains mono"}
	codeContinuationPattern  = regexp.MustCompile(`^(?:[ \t\x{3000}]{2,}|[\{\}\[\]\(\);])|[;\{\}]$`)
)

func isProtectedCodeParagraphXML(paraXML string) bool {
	if !strings.HasPrefix(paraXML, "<w:p") {
		return false
	}
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	if plain == "" || looksLikeChineseSentence(plain) {
		return false
	}
	// 仅当段内绝大多数可见字符确实使用等宽字体时才视作代码块，
	// 避免把“中文正文中夹杂单个 Courier New 英文词”的段落误判为整段代码。
	if paragraphPredominantlyMonospace(paraXML) {
		return true
	}
	return dirtyCodeLineStartPattern.MatchString(plain)
}

var codeASCIIFontAttrPattern = regexp.MustCompile(`(?i)\bw:ascii="([^"]+)"`)

func paragraphPredominantlyMonospace(paraXML string) bool {
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	totalPlain := 0
	hanCount := 0
	for _, r := range plain {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			continue
		}
		totalPlain++
		if r >= 0x4E00 && r <= 0x9FFF {
			hanCount++
		}
	}
	// 以汉字为主的散文段落即便误配了等宽字体槽，也不是代码块
	if totalPlain == 0 || hanCount*2 >= totalPlain {
		return false
	}

	runs := runPattern.FindAllString(paraXML, -1)
	if len(runs) == 0 {
		return false
	}
	totalRunes := 0
	monoRunes := 0
	for _, r := range runs {
		t := strings.TrimSpace(paragraphPlainText(r))
		n := len([]rune(t))
		if n == 0 {
			continue
		}
		totalRunes += n
		if match := codeASCIIFontAttrPattern.FindStringSubmatch(r); len(match) == 2 {
			asciiFont := strings.ToLower(match[1])
			for _, font := range codeMonospaceFonts {
				if strings.Contains(asciiFont, font) {
					monoRunes += n
					break
				}
			}
		}
	}
	return totalRunes > 0 && monoRunes*10 >= totalRunes*7
}

func isCodeContinuationParagraph(paraXML string, prevWasCode bool) bool {
	if !prevWasCode || !strings.HasPrefix(paraXML, "<w:p") {
		return false
	}
	rawText := paragraphPlainText(paraXML)
	plain := strings.TrimSpace(rawText)
	if plain == "" || looksLikeChineseSentence(plain) {
		return false
	}
	if codeContinuationPattern.MatchString(rawText) || codeContinuationPattern.MatchString(plain) {
		return true
	}
	asciiCount := 0
	hanCount := 0
	for _, r := range plain {
		if r < 128 && r > ' ' {
			asciiCount++
		} else if r >= 0x4E00 && r <= 0x9FFF {
			hanCount++
		}
	}
	return asciiCount >= 6 && hanCount == 0
}

func looksLikeChineseSentence(plain string) bool {
	hanCount := 0
	for _, r := range plain {
		if r >= 0x4E00 && r <= 0x9FFF {
			hanCount++
		}
	}
	return hanCount >= 10 && strings.ContainsAny(plain, "。！？；")
}

func isTableOrFigureNoteText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len([]rune(trimmed)) > 180 {
		return false
	}
	return captionNotePrefixPattern.MatchString(trimmed)
}

func isBodyOrAppendixRole(role string) bool {
	return role == "body" || role == "appendix"
}

func elemContainsFigureMedia(elem string) bool {
	return strings.Contains(elem, "<w:drawing") || strings.Contains(elem, "<w:pict")
}

// detectMicroStructureKinds 识别正文中的微观特殊结构（代码块、紧邻图/表的注与来源说明），
// 返回顶层 body 元素索引 -> 微观结构类型映射，供 Apply/Check/Validate 统一消费以保持幂等与零误报。
func detectMicroStructureKinds(documentXML string, assignments []roleclassify.Assignment) map[int]string {
	kinds := map[int]string{}
	if strings.TrimSpace(documentXML) == "" || len(assignments) == 0 {
		return kinds
	}
	roleByParaID := map[string]string{}
	roleByIndex := map[int]string{}
	for _, a := range assignments {
		if strings.HasPrefix(strings.ToUpper(a.NodeID), "P:") {
			roleByParaID[strings.ToUpper(a.NodeID)] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	elements := templateProfileDocElementPattern.FindAllString(documentXML, -1)
	if len(elements) == 0 {
		return kinds
	}

	// 记录每个元素是否为可作为注/来源锚点的表格、图题或含图段落
	isAnchor := make([]bool, len(elements))
	isBlankPara := make([]bool, len(elements))
	prevCode := false
	for i, elem := range elements {
		if strings.HasPrefix(elem, "<w:tbl") {
			isAnchor[i] = true
			prevCode = false
			continue
		}
		if !strings.HasPrefix(elem, "<w:p") {
			prevCode = false
			continue
		}
		plain := strings.TrimSpace(paragraphPlainText(elem))
		if plain == "" && !elemContainsFigureMedia(elem) {
			isBlankPara[i] = true
			continue
		}
		role := roleByIndex[i]
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			if r, ok := roleByParaID["P:"+strings.ToUpper(id)]; ok {
				role = r
			}
		}
		if role == "figure_caption" || elemContainsFigureMedia(elem) {
			isAnchor[i] = true
		}

		// 1. 代码块保护（含连续行上下文）
		if isBodyOrAppendixRole(role) && (isProtectedCodeParagraphXML(elem) || isCodeContinuationParagraph(elem, prevCode)) {
			kinds[i] = microStructureCodeBlock
			prevCode = true
			continue
		}
		prevCode = false

		// 2. 紧邻表格/图片/图题的“注：/数据来源：/Note:/Source:”段落
		if role == "body" && isTableOrFigureNoteText(plain) {
			nonBlankSeen := 0
			for j := i - 1; j >= 0 && nonBlankSeen < 2; j-- {
				if isBlankPara[j] {
					continue
				}
				if isAnchor[j] || kinds[j] == microStructureCaptionNote {
					kinds[i] = microStructureCaptionNote
					break
				}
				nonBlankSeen++
			}
		}
	}
	return kinds
}

var notesStylePtPattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*(?:pt|磅)`)

func resolveCaptionNoteStyle(profile *templateprofile.Profile) paragraphStyle {
	zero := 0
	style := paragraphStyle{
		eastAsiaFont:   "宋体",
		asciiFont:      "Times New Roman",
		hAnsiFont:      "Times New Roman",
		fontSize:       "21", // 兜底五号
		bold:           false,
		boldSet:        true,
		alignment:      "left",
		line:           "240",
		lineRule:       "auto",
		firstLineChars: &zero,
		firstLineTwips: &zero,
	}
	if profile == nil {
		return style
	}
	// 1. 优先消费模板显式提取的 table_note / figure_note / note 样式
	explicitMatched := false
	for _, key := range []string{"table_note", "figure_note", "note"} {
		rule, ok := resolveTemplateProfileStyle(profile.Styles, key)
		if !ok {
			continue
		}
		if rule.FontEastAsia != "" {
			style.eastAsiaFont = rule.FontEastAsia
			explicitMatched = true
		}
		if rule.FontASCII != "" {
			style.asciiFont = rule.FontASCII
			explicitMatched = true
		}
		if rule.FontHAnsi != "" {
			style.hAnsiFont = rule.FontHAnsi
			explicitMatched = true
		}
		if rule.FontSizeHalfPt != "" {
			style.fontSize = rule.FontSizeHalfPt
			explicitMatched = true
		}
		if rule.BoldSet {
			style.bold = rule.Bold
			style.boldSet = true
			explicitMatched = true
		}
		if rule.Alignment != "" {
			style.alignment = rule.Alignment
			explicitMatched = true
		}
		if rule.Line != "" {
			style.line = rule.Line
			if rule.LineRule != "" {
				style.lineRule = rule.LineRule
			}
			explicitMatched = true
		}
		if explicitMatched {
			return style
		}
	}
	// 2. 其次解析 RulePack.NotesStyle 文本规范（如“仿宋小五号左对齐”）
	if strings.TrimSpace(profile.RulePack.NotesStyle) != "" {
		if applyNotesStyleSpec(&style, profile.RulePack.NotesStyle) {
			return style
		}
	}
	// 3. 兜底回退 table_body / figure_caption
	for _, key := range []string{"table_body", "figure_caption"} {
		rule, ok := resolveTemplateProfileStyle(profile.Styles, key)
		if !ok {
			continue
		}
		if rule.FontEastAsia != "" {
			style.eastAsiaFont = rule.FontEastAsia
		}
		if rule.FontASCII != "" {
			style.asciiFont = rule.FontASCII
		}
		if rule.FontHAnsi != "" {
			style.hAnsiFont = rule.FontHAnsi
		}
		if rule.FontSizeHalfPt != "" {
			style.fontSize = rule.FontSizeHalfPt
		}
		break
	}
	return style
}

func applyNotesStyleSpec(style *paragraphStyle, spec string) bool {
	if style == nil {
		return false
	}
	matched := false
	// 中文字体（长名称优先匹配）
	for _, font := range []string{"仿宋_GB2312", "楷体_GB2312", "微软雅黑", "宋体", "黑体", "楷体", "仿宋"} {
		if strings.Contains(spec, font) {
			style.eastAsiaFont = font
			matched = true
			break
		}
	}
	// 西文字体
	lower := strings.ToLower(spec)
	for _, font := range []string{"Times New Roman", "Arial", "Calibri"} {
		if strings.Contains(lower, strings.ToLower(font)) {
			style.asciiFont = font
			style.hAnsiFont = font
			matched = true
			break
		}
	}
	// 字号（中文称谓与磅值）
	sizeMap := []struct {
		token  string
		halfPt string
	}{
		{"小四", "24"},
		{"四号", "28"}, {"4号", "28"},
		{"小五", "18"}, {"小5", "18"},
		{"五号", "21"}, {"5号", "21"},
		{"六号", "15"}, {"6号", "15"},
	}
	sizeSet := false
	for _, item := range sizeMap {
		if strings.Contains(spec, item.token) {
			style.fontSize = item.halfPt
			sizeSet = true
			matched = true
			break
		}
	}
	if !sizeSet {
		if m := notesStylePtPattern.FindStringSubmatch(lower); len(m) == 2 {
			if pt, err := strconv.ParseFloat(m[1], 64); err == nil && pt > 4 && pt < 72 {
				style.fontSize = fmt.Sprintf("%d", int(math.Round(pt*2)))
				matched = true
			}
		}
	}
	// 对齐方式
	switch {
	case strings.Contains(spec, "居中"):
		style.alignment = "center"
		matched = true
	case strings.Contains(spec, "右对齐"):
		style.alignment = "right"
		matched = true
	case strings.Contains(spec, "两端对齐"):
		style.alignment = "both"
		matched = true
	case strings.Contains(spec, "左对齐"):
		style.alignment = "left"
		matched = true
	}
	// 加粗
	if strings.Contains(spec, "不加粗") || strings.Contains(spec, "非加粗") {
		style.bold = false
		style.boldSet = true
		matched = true
	} else if strings.Contains(spec, "加粗") || strings.Contains(spec, "粗体") {
		style.bold = true
		style.boldSet = true
		matched = true
	}
	return matched
}

func applyCaptionNoteStyle(paraXML string, profile *templateprofile.Profile) string {
	return applyParagraphStyle(paraXML, resolveCaptionNoteStyle(profile))
}
