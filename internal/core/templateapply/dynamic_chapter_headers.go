package templateapply

import (
	"context"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	hdrPageBreakTagPattern = regexp.MustCompile(`<w:pageBreakBefore\b[^>]*(?:/>|>\s*</w:pageBreakBefore>)`)
	hdrPStyleTagPattern    = regexp.MustCompile(`<w:pStyle\b[^>]*/>`)
	hdrStyleBlockPattern   = `(?s)<w:style\b[^>]*\bw:styleId="%s"[^>]*>.*?</w:style>|<w:style\b[^>]*\bw:styleId="%s"[^>]*/>`
)

// ApplyChapterSectionBreaksAndBlankLines 按模板章标题“空一行”及“按章分节”规范，
// 对前置（摘要/ABSTRACT/目录）、各一级章（1..N）、参考文献与致谢执行独立分节，并在章标题前后补充标准空行。
func ApplyChapterSectionBreaksAndBlankLines(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil || (!profile.RulePack.DynamicChapterHeader && !profile.RulePack.ChapterBlankLineBefore && !profile.RulePack.ChapterBlankLineAfter) {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	docBytes, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := string(docBytes)

	allSpans, err := roleclassify.ExtractBodyChildSpans(docXML)
	if err != nil {
		return 0, err
	}
	bodyOpenIdx := strings.Index(docXML, "<w:body")
	bodyOpenEnd := -1
	if bodyOpenIdx >= 0 {
		bodyOpenEnd = strings.Index(docXML[bodyOpenIdx:], ">")
	}
	bodyCloseIdx := strings.LastIndex(docXML, "</w:body>")
	if bodyOpenIdx < 0 || bodyOpenEnd < 0 || bodyCloseIdx < 0 {
		return 0, fmt.Errorf("malformed <w:body>")
	}
	docPrefix := docXML[:bodyOpenIdx+bodyOpenEnd+1]
	docSuffix := docXML[bodyCloseIdx:]

	var finalSectPr string
	var elems []roleclassify.BodyChildSpan
	for _, sp := range allSpans {
		if sp.LocalName == "sectPr" {
			finalSectPr = sp.RawXML
		} else {
			elems = append(elems, sp)
		}
	}
	if len(elems) == 0 {
		return 0, nil
	}

	// 判断每个顶层元素是否为独立大章/独立部分起始标题（跳过封面与自动目录 TOC 域内部条目）
	isChapterBoundary := make([]bool, len(elems))
	isBodyH1Boundary := make([]bool, len(elems))
	inCover := true
	inTOCBlock := false
	seenChapterTitle := 0
	h1BoundaryPat := regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|[1-9]\d?\s+[^\d.\s年])`)
	coverDateGuardPat := regexp.MustCompile(`^20\d{2}\s*年`)
	for i, el := range elems {
		if el.LocalName != "p" {
			continue
		}
		if updateTOCBlockState(el.RawXML, &inTOCBlock) {
			continue
		}
		plain := strings.TrimSpace(paragraphPlainText(el.RawXML))
		compact := strings.Join(strings.Fields(plain), "")
		lower := strings.ToLower(compact)
		isStandaloneSectionTitle := compact == "摘要" || compact == "中文摘要" ||
			lower == "abstract" ||
			compact == "目录" || compact == "目次" ||
			compact == "参考文献" || compact == "主要参考文献" ||
			compact == "致谢" || compact == "谢辞" ||
			compact == "附录"
		isH1 := false
		if !inCover && plain != "" && !coverDateGuardPat.MatchString(plain) && !strings.ContainsAny(plain, "。！？；") && len([]rune(plain)) <= 45 {
			if h1BoundaryPat.MatchString(plain) {
				isH1 = true
			}
		}
		if compact == "摘要" || compact == "中文摘要" || lower == "abstract" || compact == "目录" || compact == "目次" || isH1 {
			inCover = false
		}
		if isStandaloneSectionTitle || isH1 {
			isChapterBoundary[i] = true
			if isH1 {
				isBodyH1Boundary[i] = true
			}
			seenChapterTitle++
		}
	}
	if seenChapterTitle == 0 {
		return 0, nil
	}

	// 识别是否已在上一元素闭节（封面尾部通常已经带有 nextPage sectPr）
	hasCoverSect := false
	for _, el := range elems {
		if el.LocalName == "p" && strings.Contains(el.RawXML, "<w:sectPr") {
			hasCoverSect = true
			break
		}
	}

	bodyStartBreakType := ""
	if profile != nil {
		if sec, ok := profile.Sections["body_start"]; ok && (sec.SectionBreakType == "oddPage" || sec.SectionBreakType == "evenPage") {
			bodyStartBreakType = sec.SectionBreakType
		}
	}

	cleanSectTemplate := buildCleanCoverSectPr(profile)
	// 从正文第一个独立章开始处理（摘要前已有封面 sectPr，不再在封面内重复插分节符）
	out := make([]string, 0, len(elems)*2)
	changes := 0
	passedFirstSectionTitle := false
	seenFirstBodyH1 := false
	inBodyStartSection := false

	for i, el := range elems {
		raw := el.RawXML
		if isChapterBoundary[i] {
			if profile.RulePack.DynamicChapterHeader {
				if passedFirstSectionTitle || !hasCoverSect {
					// 在进入本独立章节之前确保上一个非空要素已完成上一节闭合（若刚经过 body_start 首章且模板要求 oddPage/evenPage 则保留该起始类型）
					endSectTemplate := cleanSectTemplate
					if inBodyStartSection && bodyStartBreakType != "" {
						endSectTemplate = updateExistingSectionType(cleanSectTemplate, bodyStartBreakType)
					}
					out = ensurePreviousElementEndsSection(out, endSectTemplate, &changes)
				}
				inBodyStartSection = false
				passedFirstSectionTitle = true
				if isBodyH1Boundary[i] && !seenFirstBodyH1 {
					seenFirstBodyH1 = true
					inBodyStartSection = true
				}
				// 章/独立节标题自身若残留旧 <w:sectPr>（例如“目  录”原段落附带分节符），需剥离以确保标题位于新节开头而非旧节末尾
				if strings.Contains(raw, "<w:sectPr") {
					raw = docSectPrPattern.ReplaceAllString(raw, "")
					changes++
				}
				// 已有分节符另起一页时移除同段多余的 pageBreakBefore
				if strings.Contains(raw, "pageBreakBefore") {
					raw = hdrPageBreakTagPattern.ReplaceAllString(raw, "")
					changes++
				}
			}

			// 章标题前标准“空一行”（在本节顶部）
			if profile.RulePack.ChapterBlankLineBefore {
				prevIsBlankPara := len(out) > 0 &&
					strings.HasPrefix(out[len(out)-1], "<w:p") &&
					!strings.Contains(out[len(out)-1], "<w:sectPr") &&
					strings.TrimSpace(paragraphPlainText(out[len(out)-1])) == ""
				if !prevIsBlankPara {
					out = append(out, buildStandardBlankLineParagraph(profile))
					changes++
				}
			}
			out = append(out, raw)

			// 章标题后标准“空一行”
			if profile.RulePack.ChapterBlankLineAfter {
				nextHasBlank := false
				for j := i + 1; j < len(elems); j++ {
					name := elems[j].LocalName
					if name == "bookmarkStart" || name == "bookmarkEnd" || name == "commentRangeStart" || name == "commentRangeEnd" {
						continue
					}
					nextHasBlank = name == "p" &&
						strings.TrimSpace(paragraphPlainText(elems[j].RawXML)) == "" &&
						!strings.Contains(elems[j].RawXML, "<w:drawing") &&
						!strings.Contains(elems[j].RawXML, "<w:sectPr")
					break
				}
				if !nextHasBlank {
					out = append(out, buildStandardBlankLineParagraph(profile))
					changes++
				}
			}
			continue
		}

		// 若原非标题段在正文内部意外携带旧 <w:sectPr>（比如目录后手敲空段携带旧分节符），
		// 当我们启用 DynamicChapterHeader 重新按章分节时，剔除已无用且非封面末尾的孤立旧分节符
		if profile.RulePack.DynamicChapterHeader && passedFirstSectionTitle && el.LocalName == "p" && strings.Contains(raw, "<w:sectPr") {
			if strings.TrimSpace(paragraphPlainText(raw)) == "" && !containsProtectedNonTextMarkup(raw) {
				changes++
				continue
			}
			raw = docSectPrPattern.ReplaceAllString(raw, "")
			changes++
		}
		out = append(out, raw)
	}

	if finalSectPr == "" {
		finalSectPr = cleanSectTemplate
	}
	if inBodyStartSection && bodyStartBreakType != "" {
		nextTail := updateExistingSectionType(finalSectPr, bodyStartBreakType)
		if nextTail != finalSectPr {
			finalSectPr = nextTail
			changes++
		}
	}
	rebuilt := docPrefix + strings.Join(out, "") + finalSectPr + docSuffix
	if err := pkg.Set(documentTarget, []byte(rebuilt)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	_, _ = ooxmlpkg.RepairPropertyOrder(path)
	return changes, nil
}

func ensurePreviousElementEndsSection(out []string, cleanSectPr string, changes *int) []string {
	if len(out) == 0 {
		return out
	}
	// 检查最后一项（或若最后一项已经是 sectPr）
	lastIdx := len(out) - 1
	if strings.Contains(out[lastIdx], "<w:sectPr") {
		return out
	}
	// 如果前一段只是正文尾段的纯文本段，直接追加独立极小高度分节符或合入前段 pPr：
	// 直接把 sectPr 附着在前段 <w:pPr> 内（若前段是 <w:p>），在 Word 和 LibreOffice 中都能零多余空行地切页分节
	last := out[lastIdx]
	if strings.HasPrefix(last, "<w:p") && !strings.Contains(last, "<w:fldChar") && !strings.Contains(last, "<w:tbl") {
		if pPrLoc := paragraphPropertiesPattern.FindStringIndex(last); pPrLoc != nil {
			inner := elementInnerBody(last[pPrLoc[0]:pPrLoc[1]], "w:pPr")
			out[lastIdx] = last[:pPrLoc[0]] + `<w:pPr>` + inner + cleanSectPr + `</w:pPr>` + last[pPrLoc[1]:]
		} else if openEnd := strings.Index(last, ">"); openEnd >= 0 {
			out[lastIdx] = last[:openEnd+1] + `<w:pPr>` + cleanSectPr + `</w:pPr>` + last[openEnd+1:]
		}
		*changes++
		return out
	}
	out = append(out, `<w:p><w:pPr>`+cleanSectPr+`</w:pPr></w:p>`)
	*changes++
	return out
}

func buildStandardBlankLineParagraph(profile *templateprofile.Profile) string {
	line, lineRule, sz := "400", "exact", "24"
	if profile != nil {
		if b, ok := profile.Styles["body"]; ok {
			if b.Line != "" {
				line = b.Line
				if b.LineRule != "" {
					lineRule = b.LineRule
				} else {
					lineRule = "auto"
				}
			}
			if b.FontSizeHalfPt != "" {
				sz = b.FontSizeHalfPt
			}
		}
	}
	return fmt.Sprintf(`<w:p><w:pPr><w:spacing w:line="%s" w:lineRule="%s"/><w:rPr><w:sz w:val="%s"/><w:szCs w:val="%s"/></w:rPr></w:pPr></w:p>`,
		html.EscapeString(line), html.EscapeString(lineRule), html.EscapeString(sz), html.EscapeString(sz))
}

// InjectCleanRoleStyles 在 word/styles.xml 写入干净的中/英论文角色命名样式集（含 docDefaults），
// 并为正文/标题/题注段落绑定规范 pStyle，使其与人工精修 Word 样式窗格一致。
func InjectCleanRoleStyles(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil || len(profile.Styles) == 0 {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	stylesRaw, ok := pkg.Get("word/styles.xml")
	if !ok {
		stylesRaw = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"></w:styles>`)
	}
	stylesXML := string(stylesRaw)

	type roleStyleDef struct {
		styleID string
		name    string
		ruleKey string
		outline int
	}
	defs := []roleStyleDef{
		{styleID: "0zw", name: "0zw", ruleKey: "body", outline: -1},
		{styleID: "0bt1", name: "0bt1", ruleKey: "heading_1", outline: 0},
		{styleID: "0bt2", name: "0bt2", ruleKey: "heading_2", outline: 1},
		{styleID: "0bt3", name: "0bt3", ruleKey: "heading_3", outline: 2},
		{styleID: "0tbw", name: "0tbw", ruleKey: "table_caption", outline: -1},
		{styleID: "TOC1", name: "toc 1", ruleKey: "toc_1", outline: -1},
		{styleID: "TOC2", name: "toc 2", ruleKey: "toc_2", outline: -1},
		{styleID: "TOC3", name: "toc 3", ruleKey: "toc_3", outline: -1},
	}

	styleCount := 0
	var appendBlocks strings.Builder
	for _, d := range defs {
		rule, exists := profile.Styles[d.ruleKey]
		if !exists {
			if strings.HasPrefix(d.ruleKey, "toc_") {
				rule = profile.Styles["body"]
				if d.styleID == "TOC2" {
					rule.LeftChars = "200"
				} else if d.styleID == "TOC3" {
					rule.LeftChars = "400"
				} else {
					rule.LeftChars = ""
				}
				rule.FirstLineChars = "0"
			} else {
				continue
			}
		}
		// 清除旧同名 styleId
		re := regexp.MustCompile(fmt.Sprintf(hdrStyleBlockPattern, regexp.QuoteMeta(d.styleID), regexp.QuoteMeta(d.styleID)))
		stylesXML = re.ReplaceAllString(stylesXML, "")
		appendBlocks.WriteString(buildNamedParagraphStyleXML(d.styleID, d.name, rule, d.outline))
		styleCount++
	}
	if styleCount == 0 {
		return 0, nil
	}
	if strings.Contains(stylesXML, "</w:styles>") {
		stylesXML = strings.Replace(stylesXML, "</w:styles>", appendBlocks.String()+"</w:styles>", 1)
	} else {
		stylesXML += appendBlocks.String()
	}
	if err := pkg.Set("word/styles.xml", []byte(stylesXML)); err != nil {
		return 0, err
	}

	// 将干净样式 pStyle 绑定到正文及标题段落
	docRaw, hasDoc := pkg.Get(documentTarget)
	if hasDoc {
		docXML := bindNamedPStylesInDocumentXML(string(docRaw), profile)
		_ = pkg.Set(documentTarget, []byte(docXML))
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	_, _ = ooxmlpkg.RepairPropertyOrder(path)
	return styleCount, nil
}

func buildNamedParagraphStyleXML(styleID, name string, rule templateprofile.StyleRule, outlineLvl int) string {
	ea := rule.FontEastAsia
	if ea == "" {
		ea = "宋体"
	}
	asc := rule.FontASCII
	if asc == "" {
		asc = "Times New Roman"
	}
	sz := rule.FontSizeHalfPt
	if sz == "" {
		sz = "24"
	}
	var pPr strings.Builder
	pPr.WriteString(`<w:pPr>`)
	if outlineLvl >= 0 && outlineLvl <= 2 {
		pPr.WriteString(`<w:keepNext/><w:keepLines/>`)
	}
	if rule.Line != "" {
		lr := rule.LineRule
		if lr == "" {
			lr = "auto"
		}
		pPr.WriteString(fmt.Sprintf(`<w:spacing w:line="%s" w:lineRule="%s"/>`, html.EscapeString(rule.Line), html.EscapeString(lr)))
	}
	if rule.LeftChars != "" {
		pPr.WriteString(fmt.Sprintf(`<w:ind w:leftChars="%s"/>`, html.EscapeString(rule.LeftChars)))
	} else if rule.FirstLineChars != "" && rule.FirstLineChars != "0" {
		firstLineTwips := computeFirstLineTwips(rule.FirstLineChars, sz)
		pPr.WriteString(fmt.Sprintf(`<w:ind w:firstLineChars="%s" w:firstLine="%d"/>`, html.EscapeString(rule.FirstLineChars), firstLineTwips))
	}
	if rule.Alignment != "" {
		pPr.WriteString(fmt.Sprintf(`<w:jc w:val="%s"/>`, html.EscapeString(rule.Alignment)))
	}
	if outlineLvl >= 0 {
		pPr.WriteString(fmt.Sprintf(`<w:outlineLvl w:val="%d"/>`, outlineLvl))
	}
	pPr.WriteString(`</w:pPr>`)

	bTag := ""
	if rule.BoldSet && rule.Bold {
		bTag = `<w:b/>`
	}
	rPr := fmt.Sprintf(`<w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="%s" w:cs="%s"/>%s<w:sz w:val="%s"/><w:szCs w:val="%s"/></w:rPr>`,
		html.EscapeString(asc), html.EscapeString(asc), html.EscapeString(ea), html.EscapeString(asc), bTag, html.EscapeString(sz), html.EscapeString(sz))

	return fmt.Sprintf(`<w:style w:type="paragraph" w:customStyle="1" w:styleId="%s"><w:name w:val="%s"/><w:qFormat/>%s%s</w:style>`,
		html.EscapeString(styleID), html.EscapeString(name), pPr.String(), rPr)
}

// computeFirstLineTwips 根据首行缩进字符数（百分之一字符，如 "200"=2字符）与字号（半磅，如 "24"=12pt/小四）动态计算 twips；无法解析时兜底 480。
func computeFirstLineTwips(firstLineChars, fontSizeHalfPt string) int {
	charsVal, errC := strconv.Atoi(strings.TrimSpace(firstLineChars))
	szVal, errS := strconv.Atoi(strings.TrimSpace(fontSizeHalfPt))
	if errC != nil || charsVal <= 0 || errS != nil || szVal <= 0 {
		return 480
	}
	// 1 字符宽度 = fontSizePt = szVal / 2 pt = szVal * 10 twips；charsVal/100 字符 -> charsVal * szVal / 10 twips
	twips := int(math.Round(float64(charsVal) * float64(szVal) / 10.0))
	if twips <= 0 {
		return 480
	}
	return twips
}

func updateTOCBlockState(paraXML string, inTOCBlock *bool) bool {
	if nativeTOCFieldDetectPattern.MatchString(paraXML) {
		if !strings.Contains(paraXML, `fldCharType="end"`) || strings.Contains(paraXML, `fldCharType="separate"`) {
			*inTOCBlock = true
		}
		return true
	}
	if *inTOCBlock {
		isStandaloneEnd := !strings.Contains(paraXML, "<w:hyperlink") &&
			!strings.Contains(paraXML, "PAGEREF") &&
			!strings.Contains(paraXML, `fldCharType="begin"`) &&
			strings.Contains(paraXML, `fldCharType="end"`)
		if isStandaloneEnd {
			*inTOCBlock = false
		}
		return true
	}
	return strings.Contains(paraXML, "<w:hyperlink") ||
		strings.Contains(paraXML, "PAGEREF") ||
		strings.Contains(paraXML, "<w:instrText")
}

func bindNamedPStylesInDocumentXML(docXML string, profile *templateprofile.Profile) string {
	spans, err := roleclassify.ExtractBodyChildSpans(docXML)
	if err != nil || len(spans) == 0 {
		return docXML
	}
	h1Pat := regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|[1-9]\d?\s+[^\d.\s年])`)
	h2Pat := regexp.MustCompile(`^[1-9]\d*\.[1-9]\d*\s+[^\d.\s]`)
	h3Pat := regexp.MustCompile(`^[1-9]\d*\.[1-9]\d*\.[1-9]\d*\s+[^\d.\s]`)
	capPat := regexp.MustCompile(`^(?:表|图)\s*\d+(?:[-.．]\d+)?`)
	coverDatePat := regexp.MustCompile(`^20\d{2}\s*年`)

	inCover := true
	inRefs := false
	inTOCBlock := false

	var out strings.Builder
	out.Grow(len(docXML))
	cursor := 0
	for _, sp := range spans {
		if sp.Start > cursor {
			out.WriteString(docXML[cursor:sp.Start])
		}
		elem := sp.RawXML
		if sp.LocalName == "p" {
			if updateTOCBlockState(elem, &inTOCBlock) {
				out.WriteString(elem)
				cursor = sp.End
				continue
			}
			plain := strings.TrimSpace(paragraphPlainText(elem))
			compact := strings.Join(strings.Fields(plain), "")
			lower := strings.ToLower(compact)
			if compact == "摘要" || compact == "中文摘要" || lower == "abstract" || compact == "目录" || compact == "目次" {
				inCover = false
			}
			if compact == "参考文献" || compact == "主要参考文献" {
				inRefs = true
			} else if compact == "致谢" || compact == "谢辞" || compact == "附录" {
				inRefs = false
			}
			if !inCover && plain != "" {
				targetStyle := ""
				switch {
				case compact == "摘要" || compact == "中文摘要" || lower == "abstract" || compact == "目录" || compact == "目次" || compact == "参考文献" || compact == "主要参考文献" || compact == "致谢" || compact == "谢辞":
					targetStyle = "0bt1"
				case !coverDatePat.MatchString(plain) && h1Pat.MatchString(plain) && !strings.ContainsAny(plain, "。！？；") && len([]rune(plain)) <= 45:
					inCover = false
					targetStyle = "0bt1"
				case h2Pat.MatchString(plain) && !strings.ContainsAny(plain, "。！？；") && len([]rune(plain)) <= 48:
					targetStyle = "0bt2"
				case h3Pat.MatchString(plain) && !strings.ContainsAny(plain, "。！？；") && len([]rune(plain)) <= 48:
					targetStyle = "0bt3"
				case capPat.MatchString(plain) && !strings.ContainsAny(plain, "。！？") && len([]rune(plain)) <= 60:
					targetStyle = "0tbw"
				case !inRefs && !strings.HasPrefix(compact, "关键词") && !strings.HasPrefix(lower, "keywords"):
					if _, ok := profile.Styles["body"]; ok && !strings.Contains(elem, "<w:drawing") && !strings.Contains(elem, "<w:pict") && !strings.Contains(elem, "<mc:AlternateContent") {
						targetStyle = "0zw"
					}
				}
				if targetStyle != "" {
					if pPrLoc := paragraphPropertiesPattern.FindStringIndex(elem); pPrLoc != nil {
						inner := hdrPStyleTagPattern.ReplaceAllString(elementInnerBody(elem[pPrLoc[0]:pPrLoc[1]], "w:pPr"), "")
						elem = elem[:pPrLoc[0]] + `<w:pPr><w:pStyle w:val="` + targetStyle + `"/>` + inner + `</w:pPr>` + elem[pPrLoc[1]:]
					} else if openEnd := strings.Index(elem, ">"); openEnd >= 0 {
						elem = elem[:openEnd+1] + `<w:pPr><w:pStyle w:val="` + targetStyle + `"/></w:pPr>` + elem[openEnd+1:]
					}
				}
			}
		}
		out.WriteString(elem)
		cursor = sp.End
	}
	if cursor < len(docXML) {
		out.WriteString(docXML[cursor:])
	}
	return out.String()
}

// ApplyDynamicPerChapterHeadersAndFooters 为支持每章动态章名页眉的模板（如重工模板），
// 根据分节真实章节标题生成右制表位精确对齐页眉、罗马前置页码与阿拉伯正文页码，并按页数阈值自动切换单/双面规则。
func ApplyDynamicPerChapterHeadersAndFooters(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	totalRenderedPages int,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil || !profile.RulePack.DynamicChapterHeader {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	rawDoc, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := ensureTerminalSectionAfterElements(string(rawDoc))
	sectLocs := docSectPrPattern.FindAllStringIndex(docXML, -1)
	if len(sectLocs) < 2 {
		return 0, nil
	}

	// 按 <w:sectPr> 切分每一节的顶层内容并识别该节的章名与大区类型
	leftPrefix := strings.TrimSpace(profile.RulePack.HeaderLeftText)
	if leftPrefix == "" {
		leftPrefix = "本科生毕业设计（论文）"
	}
	tabPos := tablePrintableWidthTwips(profile.PageSetup)
	if tabPos <= 0 {
		tabPos = 9070
	}
	duplex := profile.RulePack.DuplexPageThreshold > 0 && totalRenderedPages >= profile.RulePack.DuplexPageThreshold

	hdrFontEA := strings.TrimSpace(profile.Header.FontEastAsia)
	if hdrFontEA == "" {
		hdrFontEA = "宋体"
	}
	hdrFontASCII := strings.TrimSpace(profile.Header.FontAscii)
	if hdrFontASCII == "" {
		hdrFontASCII = "Times New Roman"
	}
	hdrSize := "21" // 五号 10.5pt
	if profile.Header.FontSizeHalfPt != "" {
		hdrSize = profile.Header.FontSizeHalfPt
	}

	borderXML := `<w:pBdr><w:bottom w:val="single" w:sz="6" w:space="1" w:color="auto"/></w:pBdr>`
	if profile.RulePack.HeaderLine == "double" {
		borderXML = `<w:pBdr><w:bottom w:val="double" w:sz="4" w:space="1" w:color="auto"/></w:pBdr>`
	} else if profile.RulePack.HeaderLine == "none" {
		borderXML = ""
	}
	underlineXML := ""
	if profile.Header.HasUnderline {
		underlineXML = `<w:u w:val="single"/>`
	}

	buildRightTabHeader := func(rightTitle string) string {
		rPr := fmt.Sprintf(`<w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="%s"/><w:sz w:val="%s"/><w:szCs w:val="%s"/>%s</w:rPr>`,
			html.EscapeString(hdrFontASCII), html.EscapeString(hdrFontASCII), html.EscapeString(hdrFontEA), html.EscapeString(hdrSize), html.EscapeString(hdrSize), underlineXML)
		return fmt.Sprintf(
			`<?xml version="1.0" encoding="UTF-8"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr>%s<w:tabs><w:tab w:val="right" w:pos="%d"/></w:tabs><w:jc w:val="left"/></w:pPr><w:r>%s<w:t>%s</w:t><w:tab/><w:t>%s</w:t></w:r></w:p></w:hdr>`,
			borderXML, tabPos, rPr, html.EscapeString(leftPrefix), html.EscapeString(rightTitle))
	}
	buildCenterHeader := func(centerText string) string {
		rPr := fmt.Sprintf(`<w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="%s"/><w:sz w:val="%s"/><w:szCs w:val="%s"/>%s</w:rPr>`,
			html.EscapeString(hdrFontASCII), html.EscapeString(hdrFontASCII), html.EscapeString(hdrFontEA), html.EscapeString(hdrSize), html.EscapeString(hdrSize), underlineXML)
		return fmt.Sprintf(
			`<?xml version="1.0" encoding="UTF-8"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr>%s<w:jc w:val="center"/></w:pPr><w:r>%s<w:t>%s</w:t></w:r></w:p></w:hdr>`,
			borderXML, rPr, html.EscapeString(centerText))
	}
	buildFooterWithCache := func(initText string) string {
		rPr := fmt.Sprintf(`<w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="%s"/><w:sz w:val="%s"/><w:szCs w:val="%s"/></w:rPr>`,
			html.EscapeString(hdrFontASCII), html.EscapeString(hdrFontASCII), html.EscapeString(hdrFontEA), html.EscapeString(hdrSize), html.EscapeString(hdrSize))
		return fmt.Sprintf(
			`<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r>%s<w:fldChar w:fldCharType="begin"/></w:r><w:r>%s<w:instrText xml:space="preserve"> PAGE </w:instrText></w:r><w:r>%s<w:fldChar w:fldCharType="separate"/></w:r><w:r>%s<w:t>%s</w:t></w:r><w:r>%s<w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`,
			rPr, rPr, rPr, rPr, html.EscapeString(initText), rPr,
		)
	}
	frontFooterXML := buildFooterWithCache("I")
	bodyFooterXML := buildFooterWithCache("1")

	frontFmt := detectFrontPageFormat(profile)
	if frontFmt == "" {
		frontFmt = "upperRoman"
	}
	bodyFmt := detectBodyPageFormat(profile)
	if bodyFmt == "" {
		bodyFmt = "decimal"
	}

	var specs []ooxmlpatch.SectionHeaderFooterSpec
	prevStart := 0
	startedFront, startedBody := false, false
	lastTitle := ""
	for secIdx, loc := range sectLocs {
		chunk := docXML[prevStart:loc[1]]
		prevStart = loc[1]

		kind, secTitle := detectSectionKindAndHeaderTitle(chunk, secIdx, lastTitle)
		if secTitle != "" {
			lastTitle = secTitle
		}

		switch kind {
		case sectionKindCover:
			specs = append(specs, ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:    secIdx,
				ClearHeader:     true,
				ClearFooter:     true,
				ClearPageNumber: true,
			})
		case sectionKindFrontmatter:
			if secTitle == "" {
				secTitle = "目录"
			}
			spec := ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:     secIdx,
				DefaultHeaderXML: buildRightTabHeader(secTitle),
				ClearEvenHeader:  !duplex,
				ClearFirstHeader: true,
				DefaultFooterXML: frontFooterXML,
				ClearEvenFooter:  !duplex,
				ClearFirstFooter: true,
				PageNumberFormat: frontFmt,
			}
			if duplex {
				spec.DefaultHeaderXML = buildCenterHeader(secTitle)
				spec.EvenHeaderXML = buildCenterHeader(leftPrefix)
				spec.EvenFooterXML = frontFooterXML
			}
			if !startedFront {
				spec.PageNumberStart = 1
				startedFront = true
			}
			specs = append(specs, spec)
		case sectionKindBody:
			if secTitle == "" {
				secTitle = "正文"
			}
			spec := ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:     secIdx,
				DefaultHeaderXML: buildRightTabHeader(secTitle),
				ClearEvenHeader:  !duplex,
				ClearFirstHeader: true,
				DefaultFooterXML: bodyFooterXML,
				ClearEvenFooter:  !duplex,
				ClearFirstFooter: true,
				PageNumberFormat: bodyFmt,
			}
			if duplex {
				spec.DefaultHeaderXML = buildCenterHeader(secTitle)
				spec.EvenHeaderXML = buildCenterHeader(leftPrefix)
				spec.EvenFooterXML = bodyFooterXML
			}
			if !startedBody {
				spec.PageNumberStart = 1
				startedBody = true
			}
			specs = append(specs, spec)
		}
	}

	if docXML != string(rawDoc) {
		_ = pkg.Set(documentTarget, []byte(docXML))
	}
	changed, err := ooxmlpatch.ApplySectionHeaderFooterSpecs(pkg, documentTarget, specs)
	if err != nil {
		return 0, err
	}
	if settingsBytes, ok := pkg.Get("word/settings.xml"); ok {
		settingsXML := string(settingsBytes)
		nextSettings := settingsXML
		if duplex {
			if updated, applied := ooxmlpatch.ApplySettingsProperties(nextSettings, ooxmlpatch.SettingsPropertiesSpec{
				EvenAndOddHeaders:  true,
				UpdateFieldsOnOpen: true,
			}); applied {
				nextSettings = updated
			}
		} else {
			nextSettings = physEvenOddHeadersPattern.ReplaceAllString(nextSettings, "")
		}
		if nextSettings != settingsXML {
			if err := pkg.Set("word/settings.xml", []byte(nextSettings)); err != nil {
				return 0, err
			}
			changed++
		}
	}
	if changed > 0 {
		if err := pkg.Write(path); err != nil {
			return 0, err
		}
	}
	return changed, nil
}

func detectSectionKindAndHeaderTitle(chunkXML string, secIdx int, prevTitle string) (sectionRoleKind, string) {
	paras := templateProfileDocElementPattern.FindAllString(chunkXML, -1)
	fullCompact := strings.Join(strings.Fields(skelTextQuick(chunkXML)), "")
	if secIdx == 0 && (strings.Contains(fullCompact, "原创性声明") || strings.Contains(fullCompact, "学号") || strings.Contains(fullCompact, "指导教师") || strings.Contains(fullCompact, "毕业设计（论文）")) {
		return sectionKindCover, ""
	}
	inTOC := false
	h1HdrPat := regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|[1-9]\d?\s+[^\d.\s年])`)
	for _, p := range paras {
		if !strings.HasPrefix(p, "<w:p") {
			continue
		}
		if updateTOCBlockState(p, &inTOC) {
			continue
		}
		plain := strings.TrimSpace(paragraphPlainText(p))
		if plain == "" {
			continue
		}
		compact := strings.Join(strings.Fields(plain), "")
		lower := strings.ToLower(compact)
		switch {
		case compact == "摘要" || compact == "中文摘要":
			return sectionKindFrontmatter, "摘要"
		case lower == "abstract":
			return sectionKindFrontmatter, "ABSTRACT"
		case compact == "目录" || compact == "目次":
			return sectionKindFrontmatter, "目录"
		case compact == "参考文献" || compact == "主要参考文献":
			return sectionKindBody, "参考文献"
		case compact == "致谢" || compact == "谢辞":
			return sectionKindBody, "致谢"
		case compact == "附录" || strings.HasPrefix(compact, "附录"):
			return sectionKindBody, plain
		}
		if h1HdrPat.MatchString(plain) && len([]rune(plain)) <= 45 {
			return sectionKindBody, plain
		}
	}
	if strings.Contains(fullCompact, "原创性声明") || strings.Contains(fullCompact, "学号") {
		return sectionKindCover, ""
	}
	if prevTitle != "" {
		return sectionKindBody, prevTitle
	}
	return sectionKindFrontmatter, "目录"
}
