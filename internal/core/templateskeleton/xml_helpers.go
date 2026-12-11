package templateskeleton

import (
	"encoding/xml"
	"html"
	"regexp"
	"strconv"
	"strings"
)

var (
	ooxmlTagNamePattern  = regexp.MustCompile(`^<\s*(/?)\s*([A-Za-z0-9_:-]+)`)
	runPattern           = regexp.MustCompile(`(?s)<w:r\b[^>]*>.*?</w:r>|<w:r/>`)
	rPrPattern           = regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>`)
	pPrPattern           = regexp.MustCompile(`(?s)<w:pPr\b[^>]*>.*?</w:pPr>`)
	colorAttrPattern     = regexp.MustCompile(`(?i)<w:color\b[^>]*\bw:val="([0-9a-f]{6})"`)
	tblRowSplitPattern   = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	tblCellSplitPattern  = regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	paraSplitPattern     = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>|<w:p\b[^>]*/>`)
	xmlTagStripPattern   = regexp.MustCompile(`(?s)<[^>]+>`)
	textTagPattern       = regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
	placeholderOnlyRegex = regexp.MustCompile(`(?i)^[x×·.\-\s—_()（）/:：年月日届]+$`)
	instructionHintRegex = regexp.MustCompile(`用黑体|用宋体|Times New Roman|小三号|小四号|小二号|三号|二号|五号|倍行距|首行缩进|段后|段前|用时请删除|无.*可删除|300.{1,3}500字|3.{1,2}5个关键词|英文摘要和关键词的内容|相邻关键词|不要调整|直接填写|根据实际情况|删除另一个|不能使用.{0,8}公司`)
)

// bodyParts 保存切分后的 word/document.xml 骨架组成。
type bodyParts struct {
	Prefix         string
	Elements       []string
	TerminalSectPr string
	Suffix         string
}

func splitDocumentBody(docXML string) (bodyParts, bool) {
	bodyIdx := strings.Index(docXML, "<w:body")
	if bodyIdx < 0 {
		return bodyParts{}, false
	}
	openEndRel := strings.Index(docXML[bodyIdx:], ">")
	if openEndRel < 0 {
		return bodyParts{}, false
	}
	contentStart := bodyIdx + openEndRel + 1
	closeIdx := strings.LastIndex(docXML, "</w:body>")
	if closeIdx < contentStart {
		return bodyParts{}, false
	}

	out := bodyParts{
		Prefix: docXML[:contentStart],
		Suffix: docXML[closeIdx:],
	}
	rawBody := docXML[contentStart:closeIdx]
	directChildren := splitTopLevelXMLChildren(rawBody)
	if n := len(directChildren); n > 0 && strings.HasPrefix(strings.TrimSpace(directChildren[n-1]), "<w:sectPr") {
		out.TerminalSectPr = directChildren[n-1]
		directChildren = directChildren[:n-1]
	}
	out.Elements = directChildren
	return out, true
}

// splitTopLevelXMLChildren 基于标签嵌套深度精确拆分 XML 片段的直接子元素。
// 可完整保留含嵌套 <w:p> 的 <w:tbl>、以及 <w:sdt>、<w:p>、<w:sectPr> 等。
func splitTopLevelXMLChildren(raw string) []string {
	var children []string
	i := 0
	n := len(raw)
	for i < n {
		lt := strings.IndexByte(raw[i:], '<')
		if lt < 0 {
			break
		}
		start := i + lt
		if strings.HasPrefix(raw[start:], "<!--") {
			endC := strings.Index(raw[start+4:], "-->")
			if endC < 0 {
				break
			}
			i = start + 4 + endC + 3
			continue
		}
		gt := strings.IndexByte(raw[start:], '>')
		if gt < 0 {
			break
		}
		openTag := raw[start : start+gt+1]
		if strings.HasPrefix(openTag, "<?") || strings.HasPrefix(openTag, "<!") {
			i = start + gt + 1
			continue
		}
		if strings.HasSuffix(openTag, "/>") {
			children = append(children, openTag)
			i = start + gt + 1
			continue
		}
		m := ooxmlTagNamePattern.FindStringSubmatch(openTag)
		if len(m) < 3 || m[1] == "/" {
			i = start + gt + 1
			continue
		}
		tagName := m[2]
		depth := 1
		pos := start + gt + 1
		for pos < n && depth > 0 {
			nextLt := strings.IndexByte(raw[pos:], '<')
			if nextLt < 0 {
				pos = n
				break
			}
			cur := pos + nextLt
			if strings.HasPrefix(raw[cur:], "<!--") {
				endC := strings.Index(raw[cur+4:], "-->")
				if endC < 0 {
					pos = n
					break
				}
				pos = cur + 4 + endC + 3
				continue
			}
			nextGt := strings.IndexByte(raw[cur:], '>')
			if nextGt < 0 {
				pos = n
				break
			}
			tag := raw[cur : cur+nextGt+1]
			if !strings.HasSuffix(tag, "/>") && !strings.HasPrefix(tag, "<?") && !strings.HasPrefix(tag, "<!") {
				tm := ooxmlTagNamePattern.FindStringSubmatch(tag)
				if len(tm) == 3 && tm[2] == tagName {
					if tm[1] == "/" {
						depth--
					} else {
						depth++
					}
				}
			}
			pos = cur + nextGt + 1
		}
		children = append(children, raw[start:pos])
		i = pos
	}
	return children
}

func extractPlainText(fragment string) string {
	// 先跳过已删除的修订文本
	cleaned := regexp.MustCompile(`(?s)<w:(?:del|moveFrom)\b[^>]*>.*?</w:(?:del|moveFrom)>`).ReplaceAllString(fragment, "")
	var b strings.Builder
	decoder := xml.NewDecoder(strings.NewReader("<root>" + cleaned + "</root>"))
	inText := false
	for {
		tok, err := decoder.Token()
		if err != nil {
			break
		}
		switch v := tok.(type) {
		case xml.StartElement:
			switch v.Name.Local {
			case "t", "delText":
				inText = true
			case "tab":
				b.WriteByte('\t')
			case "br":
				b.WriteByte('\n')
			}
		case xml.EndElement:
			if v.Name.Local == "t" || v.Name.Local == "delText" {
				inText = false
			}
		case xml.CharData:
			if inText {
				b.Write(v)
			}
		}
	}
	if b.Len() > 0 {
		return strings.TrimSpace(b.String())
	}
	// fallback
	var fallback strings.Builder
	for _, m := range textTagPattern.FindAllStringSubmatch(cleaned, -1) {
		fallback.WriteString(xmlTagStripPattern.ReplaceAllString(m[1], ""))
	}
	return strings.TrimSpace(html.UnescapeString(fallback.String()))
}

func extractParagraphPPr(paraXML string) string {
	m := pPrPattern.FindString(paraXML)
	return m
}

func extractRunRPr(runXML string) string {
	return rPrPattern.FindString(runXML)
}

var misspelledTimeFontRegex = regexp.MustCompile(`(?i)\b(w:(?:ascii|hAnsi|cs))="time"`)

func stripColorAndUnderlineFromRPr(rPr string, stripColor bool, stripUnderline bool) string {
	if rPr == "" {
		return ""
	}
	out := misspelledTimeFontRegex.ReplaceAllString(rPr, `${1}="Times New Roman"`)
	if stripColor {
		out = regexp.MustCompile(`<w:color\b[^>]*/>`).ReplaceAllString(out, "")
	}
	if stripUnderline {
		out = regexp.MustCompile(`<w:u\b[^>]*/>`).ReplaceAllString(out, "")
	}
	return out
}

func isRedHexColor(hexStr string) bool {
	if len(hexStr) != 6 {
		return false
	}
	r, errR := strconv.ParseInt(hexStr[0:2], 16, 64)
	g, errG := strconv.ParseInt(hexStr[2:4], 16, 64)
	b, errB := strconv.ParseInt(hexStr[4:6], 16, 64)
	if errR != nil || errG != nil || errB != nil {
		return false
	}
	return r >= 160 && g <= 90 && b <= 90
}

func runHasRedColor(runXML string) bool {
	m := colorAttrPattern.FindStringSubmatch(runXML)
	if len(m) != 2 {
		return false
	}
	return isRedHexColor(m[1])
}

func isInstructionRedRun(runXML string) bool {
	txt := extractPlainText(runXML)
	if txt == "" {
		return false
	}
	if runHasRedColor(runXML) {
		if instructionHintRegex.MatchString(txt) || strings.HasPrefix(txt, "(") || strings.HasPrefix(txt, "（") || strings.Contains(txt, "注：") {
			return true
		}
	}
	return instructionHintRegex.MatchString(txt) && (strings.Contains(txt, "（") || strings.Contains(txt, "(") || strings.Contains(txt, "用时请删除"))
}

// stripInlineTemplateInstructions 清除段落内嵌的红字规范说明、纯指导性浮动气泡与括号指导语。
func stripInlineTemplateInstructions(paraXML string) string {
	result := paraXML
	if strings.Contains(result, "txbxContent") || strings.Contains(result, "textbox") {
		if idx := strings.Index(result, ">"); idx >= 0 && strings.HasSuffix(result, "</w:p>") {
			inner := result[idx+1 : len(result)-len("</w:p>")]
			children := splitTopLevelXMLChildren(inner)
			var kept strings.Builder
			for _, child := range children {
				if (strings.Contains(child, "txbxContent") || strings.Contains(child, "textbox")) &&
					!strings.Contains(child, "<a:blip") && !strings.Contains(child, "<v:imagedata") &&
					instructionHintRegex.MatchString(extractPlainText(child)) {
					continue
				}
				kept.WriteString(child)
			}
			result = result[:idx+1] + kept.String() + "</w:p>"
		}
	}
	if !strings.Contains(result, "<w:r") {
		return result
	}
	// 逐 run 过滤明确的红字或带说明括号 run
	result = runPattern.ReplaceAllStringFunc(result, func(run string) string {
		if isInstructionRedRun(run) {
			return ""
		}
		return run
	})
	return result
}

func elementHasVisualDrawing(xmlElem string) bool {
	return strings.Contains(xmlElem, "<w:drawing") ||
		strings.Contains(xmlElem, "<w:pict") ||
		strings.Contains(xmlElem, "<mc:AlternateContent") ||
		strings.Contains(xmlElem, "<a:blip") ||
		strings.Contains(xmlElem, "<v:imagedata")
}

func compactAllWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u00a0' || r == '\u3000' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isPlaceholderOrSampleValue(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	compact := compactAllWhitespace(trimmed)
	if compact == "" || placeholderOnlyRegex.MatchString(compact) {
		return true
	}
	lower := strings.ToLower(compact)
	if strings.Contains(lower, "xxx") || strings.Contains(compact, "××") || strings.Contains(compact, "202X") || strings.Contains(compact, "请在此") || strings.Contains(compact, "请填写") || strings.Contains(compact, "示例") || strings.Contains(compact, "以XXXX为例") || strings.Contains(compact, "某企业") {
		return true
	}
	return false
}

func xmlEscapeText(text string) string {
	return html.EscapeString(text)
}

// buildParagraphWithRuns 根据给定的 pPr 和一组 (rPr, text) 构造规范 <w:p>。
func buildParagraphWithRuns(pPr string, runs []struct {
	rPr  string
	text string
}) string {
	var b strings.Builder
	b.WriteString("<w:p>")
	if pPr != "" {
		b.WriteString(pPr)
	}
	for _, r := range runs {
		if r.text == "" {
			continue
		}
		b.WriteString("<w:r>")
		if r.rPr != "" {
			b.WriteString(r.rPr)
		}
		b.WriteString(`<w:t xml:space="preserve">`)
		b.WriteString(xmlEscapeText(r.text))
		b.WriteString(`</w:t></w:r>`)
	}
	b.WriteString("</w:p>")
	return b.String()
}

// replaceParagraphContentKeepingStyle 将一个已有 <w:p> 的内容替换为新文本，保留原 <w:pPr> 与首个 run 的 <w:rPr>（可选清红字）。
func replaceParagraphContentKeepingStyle(paraXML string, newText string, clearRedColor bool) string {
	pPr := extractParagraphPPr(paraXML)
	firstRPr := ""
	if runs := runPattern.FindAllString(paraXML, -1); len(runs) > 0 {
		for _, r := range runs {
			if rPr := extractRunRPr(r); rPr != "" {
				firstRPr = rPr
				break
			}
		}
	}
	if clearRedColor && firstRPr != "" {
		firstRPr = stripColorAndUnderlineFromRPr(firstRPr, true, false)
	}
	if newText == "" {
		var b strings.Builder
		b.WriteString("<w:p>")
		if pPr != "" {
			b.WriteString(pPr)
		}
		if firstRPr != "" {
			b.WriteString("<w:r><w:rPr>")
			inner := strings.TrimPrefix(strings.TrimSuffix(firstRPr, "</w:rPr>"), "<w:rPr>")
			b.WriteString(inner)
			b.WriteString("</w:rPr></w:r>")
		}
		b.WriteString("</w:p>")
		return b.String()
	}
	return buildParagraphWithRuns(pPr, []struct {
		rPr  string
		text string
	}{{rPr: firstRPr, text: newText}})
}

// replaceCellValueKeepingFormat 替换表格单元格第一个段落（或合并后仅留一段）的显示文本，保留列样式/网格属性/底边框。
func replaceCellValueKeepingFormat(tcXML string, newText string, clearRedColor bool) string {
	openTag := "<w:tc>"
	if idx := strings.IndexByte(tcXML, '>'); idx >= 0 {
		openTag = tcXML[:idx+1]
	}
	tcPrPattern := regexp.MustCompile(`(?s)<w:tcPr\b[^>]*>.*?</w:tcPr>`)
	tcPr := tcPrPattern.FindString(tcXML)
	paras := paraSplitPattern.FindAllString(tcXML, -1)
	firstPara := "<w:p/>"
	if len(paras) > 0 {
		firstPara = paras[0]
	}
	updatedPara := replaceParagraphContentKeepingStyle(firstPara, newText, clearRedColor)
	return openTag + tcPr + updatedPara + "</w:tc>"
}
