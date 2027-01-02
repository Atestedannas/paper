package templateskeleton

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/transplant"
)

var (
	tplAbstractCNRegex = regexp.MustCompile(`^(?:中文)?摘\s*要(?:\s*[:：].*)?$`)
	tplKeywordsCNRegex = regexp.MustCompile(`^关\s*键\s*词(?:\s*[:：].*)?$`)
	tplAbstractENRegex = regexp.MustCompile(`(?i)^abstract(?:\s*[:：].*)?$`)
	tplKeywordsENRegex = regexp.MustCompile(`(?i)^key\s*words?(?:\s*[:：].*)?$`)
	tplTOCRegex        = regexp.MustCompile(`^(?:目\s*录|目\s*次)$`)
	tplBodyStartRegex  = regexp.MustCompile(`^第\s*[1一]\s*[章部分篇]|^1(?:\.0)?[\s　、.]*(?:绪\s*论|引\s*言|总\s*论|overview|introduction|\S+)|^一[\s　、.．]+\S+`)
	tplDeclStartRegex  = regexp.MustCompile(`原创性声明|独创性声明|版权使用授权书|学位论文版权使用|诚信承诺书`)
	tplHeaderXXXRegex  = regexp.MustCompile(`XXX|202X`)
	tplDateLineRegex   = regexp.MustCompile(`202[0-9X]\s*年`)
	trailingNoteRegex  = regexp.MustCompile(`(?s)[（(]\s*(?:“|")?(?:摘要|关键词|Abstract|Key words|英文摘要|注|用时请删除).*?[)）]\s*$`)
)

// ExtractTemplateSkeleton 以纯确定性 OOXML 方式提取模板的前置骨架（封面/校徽/声明/摘要形态/目录/页眉槽位）。
func ExtractTemplateSkeleton(ctx context.Context, templatePath string, preferredSample string) (*TemplateSkeleton, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(templatePath) == "" {
		return nil, fmt.Errorf("template path is empty")
	}
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return nil, fmt.Errorf("open template docx: %w", err)
	}
	rawDoc, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("template missing word/document.xml")
	}
	cleanedDoc, _ := templateprofile.StripInstructionCalloutsFromXML(string(rawDoc))
	body, ok := splitDocumentBody(cleanedDoc)
	if !ok || len(body.Elements) == 0 {
		return &TemplateSkeleton{}, nil
	}

	elements := cropTemplateElementsToTargetSample(body.Elements, preferredSample)
	if len(elements) == 0 {
		return &TemplateSkeleton{}, nil
	}

	skel := &TemplateSkeleton{
		TemplateSampleValues: map[string]string{},
	}

	// 1. 先定位核心结构锚点（都在目录/正文第1章之前，不触碰正文尾部规则说明）
	declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx, bodyStartIdx := locateTemplateAnchors(elements)
	if bodyStartIdx < 0 {
		bodyStartIdx = len(elements)
	}

	// 判断是否属于“无示范占位、无红字说明的往届完整成稿”
	skel.IsPureCompletedExemplar = detectPureCompletedExemplar(cleanedDoc, elements, bodyStartIdx)

	// 2. 切分并提取封面区
	firstAfterCover := minPositiveIdx(len(elements), declIdx, absCNIdx, tocIdx, bodyStartIdx)
	if absENIdx >= 0 && absENIdx < firstAfterCover && absCNIdx < 0 {
		firstAfterCover = absENIdx
	}
	if firstAfterCover > 0 {
		coverEnd := firstAfterCover
		// 如果封面与首个摘要（且中间无声明）共享节，需排除属于摘要页顶部重复的“论文题目/副标题”
		if declIdx < 0 && absCNIdx > 0 {
			coverBoundary, absTitleIdx, absSubIdx := splitCoverAndAbstractPageTitle(elements[:firstAfterCover])
			coverEnd = coverBoundary
			if absTitleIdx >= 0 && absTitleIdx < firstAfterCover {
				skel.AbstractPageHasThesisTitle = true
				skel.AbstractTitlePPr, skel.AbstractTitleRPr = extractCleanTitleStyle(elements[absTitleIdx], false)
			}
			if absSubIdx >= 0 && absSubIdx < firstAfterCover {
				skel.AbstractSubtitlePPr, skel.AbstractSubtitleRPr = extractCleanTitleStyle(elements[absSubIdx], false)
			}
		}
		if coverEnd > 0 && looksLikeTemplateCoverRegion(elements[:coverEnd]) {
			skel.HasCover = true
			for _, elem := range elements[:coverEnd] {
				cleanedElem := cleanCoverElementInstructions(elem)
				skel.CoverElements = append(skel.CoverElements, cleanedElem)
				if elementHasVisualDrawing(cleanedElem) {
					skel.CoverHasVisualEmblem = true
				}
				if strings.HasPrefix(strings.TrimSpace(cleanedElem), "<w:tbl") {
					slots := inspectCoverTableSlots(cleanedElem, skel.TemplateSampleValues)
					if len(slots) >= 2 {
						skel.CoverHasInfoTable = true
					}
					skel.CoverFieldSlots = appendCoverFieldSlots(skel.CoverFieldSlots, slots)
				}
			}
			// 检测段落型日期或副标题占位
			scanParagraphCoverSlots(skel.CoverElements, skel)
		}
	}

	// 3. 声明页（若存在）
	if declIdx >= 0 {
		declEnd := minIdxAfter(declIdx, len(elements), absCNIdx, absENIdx, tocIdx, bodyStartIdx)
		if declEnd > declIdx {
			// 如果封面后有分页/分节符归属声明之前，注意不重复吞摘要页标题
			if absCNIdx > declIdx {
				_, absTitleIdx, absSubIdx := splitCoverAndAbstractPageTitle(elements[declIdx:absCNIdx])
				if absTitleIdx >= 0 {
					absTitleGlobal := declIdx + absTitleIdx
					if absTitleGlobal > declIdx {
						declEnd = absTitleGlobal
					}
					skel.AbstractPageHasThesisTitle = true
					skel.AbstractTitlePPr, skel.AbstractTitleRPr = extractCleanTitleStyle(elements[absTitleGlobal], false)
					if absSubIdx >= 0 {
						skel.AbstractSubtitlePPr, skel.AbstractSubtitleRPr = extractCleanTitleStyle(elements[declIdx+absSubIdx], false)
					}
				}
			}
			for _, elem := range elements[declIdx:declEnd] {
				skel.DeclarationElements = append(skel.DeclarationElements, stripInlineTemplateInstructions(elem))
			}
			if len(skel.DeclarationElements) > 0 {
				skel.HasDeclaration = true
			}
		}
	}

	// 4. 中文摘要 / 关键词 / 英文 Abstract / Key words 形态与双 run 样式提取
	if absCNIdx >= 0 {
		skel.AbstractCN = extractSectionSkeleton(elements[absCNIdx], "摘要：", "中文摘要", "摘要")
	}
	if kwCNIdx >= 0 {
		skel.KeywordsCN = extractSectionSkeleton(elements[kwCNIdx], "关键词：", "关键词")
		skel.KeywordsCN.Separator = detectKeywordSeparator(elements[kwCNIdx], "；")
	}
	if absENIdx >= 0 {
		skel.AbstractEN = extractSectionSkeleton(elements[absENIdx], "Abstract: ", "abstract")
	}
	if kwENIdx >= 0 {
		skel.KeywordsEN = extractSectionSkeleton(elements[kwENIdx], "Key words: ", "keywords", "key words")
		skel.KeywordsEN.Separator = detectKeywordSeparator(elements[kwENIdx], ",  ")
	}

	// 5. 目录标题与目录收录无编号标题规则提取
	if tocIdx >= 0 {
		skel.HasTOC = true
		tocHeading := stripInlineTemplateInstructions(elements[tocIdx])
		tocHeading = bookmarkStartFullRegex.ReplaceAllString(tocHeading, "")
		tocHeading = bookmarkEndFullRegex.ReplaceAllString(tocHeading, "")
		skel.TOCHeadingElement = tocHeading
		tocEnd := bodyStartIdx
		if tocEnd < tocIdx+1 || tocEnd > len(elements) {
			tocEnd = len(elements)
		}
		var tocLines []string
		for _, el := range elements[tocIdx+1 : tocEnd] {
			txt := strings.TrimSpace(extractPlainText(stripInlineTemplateInstructions(el)))
			if txt != "" {
				tocLines = append(tocLines, txt)
			}
		}
		skel.TOCIncludedUnnumbered = transplant.ExtractTemplateTOCUnnumberedCategories(tocLines)
	}

	// 6. 页眉动态占位符扫描
	for _, partName := range pkg.Names() {
		base := filepath.Base(partName)
		if strings.HasPrefix(base, "header") && strings.HasSuffix(base, ".xml") {
			if hBytes, ok := pkg.Get(partName); ok {
				cleanedH, _ := templateprofile.StripInstructionCalloutsFromXML(string(hBytes))
				hText := extractPlainText(cleanedH)
				if tokens := tplHeaderXXXRegex.FindAllString(hText, -1); len(tokens) > 0 {
					skel.HeaderHasDynamicPlaceholder = true
					for _, tok := range tokens {
						skel.HeaderPlaceholderTokens = appendUniqueStr(skel.HeaderPlaceholderTokens, tok)
					}
				}
			}
		}
	}

	return skel, nil
}

func locateTemplateAnchors(elements []string) (declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx, bodyStartIdx int) {
	declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx, bodyStartIdx = -1, -1, -1, -1, -1, -1, -1
	for i, elem := range elements {
		trimmed := strings.TrimSpace(elem)
		txt := extractPlainText(stripInlineTemplateInstructions(elem))
		if txt == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "<w:tbl") {
			continue
		}
		isDotTOC := strings.Contains(txt, "……") || strings.Contains(txt, "...") || strings.Contains(txt, "．．．")
		switch {
		case declIdx < 0 && i < 60 && tplDeclStartRegex.MatchString(compactAllWhitespace(txt)):
			declIdx = i
		case absCNIdx < 0 && tplAbstractCNRegex.MatchString(txt):
			absCNIdx = i
		case kwCNIdx < 0 && tplKeywordsCNRegex.MatchString(txt):
			kwCNIdx = i
		case absENIdx < 0 && tplAbstractENRegex.MatchString(txt):
			absENIdx = i
		case kwENIdx < 0 && tplKeywordsENRegex.MatchString(txt):
			kwENIdx = i
		case tocIdx < 0 && tplTOCRegex.MatchString(txt):
			tocIdx = i
		case bodyStartIdx < 0 && !isDotTOC && !strings.HasPrefix(txt, "表") && !strings.HasPrefix(txt, "图") && tplBodyStartRegex.MatchString(strings.ToLower(txt)):
			// 确保不会在极靠前封面行（如序号）误触
			if i >= 1 || absCNIdx >= 0 || tocIdx >= 0 {
				bodyStartIdx = i
			}
		}
	}
	return
}

// splitCoverAndAbstractPageTitle 根据节边界/分页符切分封面与摘要页顶部重复的论文题目、副标题。
func splitCoverAndAbstractPageTitle(front []string) (coverEnd int, absTitleIdx int, absSubIdx int) {
	coverEnd = len(front)
	absTitleIdx, absSubIdx = -1, -1

	// 从后往前寻找最后一个显式分节符或分页符作为封面结束界限
	lastBreak := -1
	for i := len(front) - 1; i >= 0; i-- {
		el := front[i]
		if strings.Contains(el, "<w:sectPr") || strings.Contains(el, `<w:br w:type="page"`) || strings.Contains(el, "<w:pageBreakBefore") {
			// 如果是 pageBreakBefore 且该段有文字，说明这一段本身已经处于新页（即摘要页）
			if strings.Contains(el, "<w:pageBreakBefore") && !strings.Contains(el, "<w:sectPr") && extractPlainText(el) != "" {
				lastBreak = i - 1
			} else {
				lastBreak = i
			}
			break
		}
	}
	if lastBreak >= 0 && lastBreak+1 < len(front) {
		afterStart := lastBreak + 1
		var nonEmpty []int
		for i := afterStart; i < len(front); i++ {
			t := extractPlainText(stripInlineTemplateInstructions(front[i]))
			if t != "" && !strings.HasPrefix(strings.TrimSpace(front[i]), "<w:tbl") {
				nonEmpty = append(nonEmpty, i)
			}
		}
		if len(nonEmpty) > 0 && len(nonEmpty) <= 3 {
			coverEnd = afterStart
			absTitleIdx = nonEmpty[0]
			if len(nonEmpty) >= 2 {
				secondText := extractPlainText(stripInlineTemplateInstructions(front[nonEmpty[1]]))
				if strings.HasPrefix(secondText, "——") || strings.HasPrefix(secondText, "--") || strings.Contains(strings.ToLower(secondText), "xxx") {
					absSubIdx = nonEmpty[1]
				}
			}
			return coverEnd, absTitleIdx, absSubIdx
		}
	}

	// 兜底：若没有分节符，但最后一段紧靠中文摘要前且形如“XXXX / ——XXXX”，也剥离出来作为摘要页标题
	for i := len(front) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(front[i]), "<w:tbl") {
			break
		}
		t := extractPlainText(stripInlineTemplateInstructions(front[i]))
		if t == "" {
			continue
		}
		if tplDateLineRegex.MatchString(t) || strings.Contains(t, "202X") {
			break
		}
		if strings.HasPrefix(t, "——") || strings.HasPrefix(t, "--") {
			absSubIdx = i
			coverEnd = i
			continue
		}
		if (strings.Contains(strings.ToUpper(t), "XXX") || absSubIdx >= 0) && !strings.Contains(t, "毕业论文") && !strings.Contains(t, "毕业设计") {
			absTitleIdx = i
			coverEnd = i
			break
		}
		break
	}
	return coverEnd, absTitleIdx, absSubIdx
}

func looksLikeTemplateCoverRegion(coverElems []string) bool {
	if len(coverElems) == 0 {
		return false
	}
	hasTitleKeyword := false
	hasVisual := false
	fieldLabelCount := 0
	for _, el := range coverElems {
		if elementHasVisualDrawing(el) {
			hasVisual = true
		}
		txt := extractPlainText(el)
		compact := compactAllWhitespace(txt)
		if strings.Contains(compact, "毕业论文") || strings.Contains(compact, "毕业设计") || strings.Contains(compact, "学位论文") {
			hasTitleKeyword = true
		}
		if strings.HasPrefix(strings.TrimSpace(el), "<w:tbl") {
			for _, row := range tblRowSplitPattern.FindAllString(el, -1) {
				cells := tblCellSplitPattern.FindAllString(row, -1)
				if len(cells) >= 1 {
					if key, _ := CanonicalCoverFieldKey(extractPlainText(cells[0])); key != "" {
						fieldLabelCount++
					}
				}
			}
		} else if k, _ := CanonicalCoverFieldKey(strings.SplitN(txt, "：", 2)[0]); k != "" {
			fieldLabelCount++
		}
	}
	return hasVisual || fieldLabelCount >= 2 || (hasTitleKeyword && fieldLabelCount >= 1)
}

func cleanCoverElementInstructions(elem string) string {
	if strings.HasPrefix(strings.TrimSpace(elem), "<w:tbl") {
		return tblRowSplitPattern.ReplaceAllStringFunc(elem, func(row string) string {
			return tblCellSplitPattern.ReplaceAllStringFunc(row, func(cell string) string {
				return paraSplitPattern.ReplaceAllStringFunc(cell, func(p string) string {
					// 封面单元格内只删真正的指导性括弧 run，保留红字示例文本交由槽位回填阶段按键处理
					return runPattern.ReplaceAllStringFunc(p, func(r string) string {
						txt := extractPlainText(r)
						if instructionHintRegex.MatchString(txt) {
							return ""
						}
						return r
					})
				})
			})
		})
	}
	return stripInlineTemplateInstructions(elem)
}

func inspectCoverTableSlots(tblXML string, sampleValues map[string]string) []CoverFieldSlot {
	var slots []CoverFieldSlot
	for _, row := range tblRowSplitPattern.FindAllString(tblXML, -1) {
		cells := tblCellSplitPattern.FindAllString(row, -1)
		if len(cells) == 0 {
			continue
		}
		labelText := extractPlainText(cells[0])
		key, display := CanonicalCoverFieldKey(labelText)
		if key == "" && len(cells) >= 2 {
			valText := compactAllWhitespace(extractPlainText(cells[1]))
			if strings.HasPrefix(valText, "——") || strings.HasPrefix(valText, "--") || strings.Contains(valText, "以XXXX为例") {
				key, display = "subtitle", "副标题"
			}
		}
		if key == "" {
			continue
		}
		if len(cells) >= 2 && sampleValues != nil {
			if val := strings.TrimSpace(extractPlainText(cells[1])); val != "" && !isPlaceholderOrSampleValue(val) {
				sampleValues[key] = val
			}
		}
		slots = append(slots, CoverFieldSlot{
			CanonicalKey: key,
			DisplayLabel: display,
			SourceLabel:  labelText,
			IsSubtitle:   key == "subtitle",
			IsDate:       key == "date",
		})
	}
	return slots
}

func scanParagraphCoverSlots(coverElems []string, skel *TemplateSkeleton) {
	for _, el := range coverElems {
		if strings.HasPrefix(strings.TrimSpace(el), "<w:tbl") {
			continue
		}
		txt := extractPlainText(el)
		if txt == "" {
			continue
		}
		if tplDateLineRegex.MatchString(txt) || (strings.Contains(txt, "202") && strings.Contains(txt, "年") && strings.Contains(txt, "月")) {
			skel.CoverFieldSlots = appendCoverFieldSlots(skel.CoverFieldSlots, []CoverFieldSlot{{
				CanonicalKey: "date",
				DisplayLabel: "日期",
				SourceLabel:  txt,
				IsDate:       true,
			}})
		}
		if strings.HasPrefix(txt, "——") || strings.HasPrefix(txt, "--") {
			skel.CoverFieldSlots = appendCoverFieldSlots(skel.CoverFieldSlots, []CoverFieldSlot{{
				CanonicalKey: "subtitle",
				DisplayLabel: "副标题",
				SourceLabel:  txt,
				IsSubtitle:   true,
			}})
		}
	}
}

func appendCoverFieldSlots(dst []CoverFieldSlot, additions []CoverFieldSlot) []CoverFieldSlot {
	seen := map[string]bool{}
	for _, s := range dst {
		seen[s.CanonicalKey] = true
	}
	for _, s := range additions {
		if s.CanonicalKey == "" || seen[s.CanonicalKey] {
			continue
		}
		seen[s.CanonicalKey] = true
		dst = append(dst, s)
	}
	return dst
}

func extractCleanTitleStyle(paraXML string, stripUnderline bool) (pPr string, rPr string) {
	pPr = extractParagraphPPr(paraXML)
	// 去除分页/分节附着在 title pPr 上，以便插在正确位置时自主控制是否分页
	pPr = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>`).ReplaceAllString(pPr, "")
	for _, r := range runPattern.FindAllString(paraXML, -1) {
		if isInstructionRedRun(r) {
			continue
		}
		if extractPlainText(r) == "" {
			continue
		}
		rPr = stripColorAndUnderlineFromRPr(extractRunRPr(r), true, stripUnderline)
		if rPr != "" {
			break
		}
	}
	return pPr, rPr
}

func extractSectionSkeleton(paraXML string, defaultPrefix string, matchLabels ...string) InlineSectionSkeleton {
	cleaned := stripInlineTemplateInstructions(paraXML)
	cleaned = bookmarkStartFullRegex.ReplaceAllString(cleaned, "")
	cleaned = bookmarkEndFullRegex.ReplaceAllString(cleaned, "")
	plain := trailingNoteRegex.ReplaceAllString(extractPlainText(cleaned), "")
	plain = strings.TrimSpace(plain)

	out := InlineSectionSkeleton{
		ParagraphPPr:  extractParagraphPPr(cleaned),
		Prefix:        defaultPrefix,
		RawHeadingXML: cleaned,
	}
	// 移除误带在摘要 pPr 中的 sectPr
	out.ParagraphPPr = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>`).ReplaceAllString(out.ParagraphPPr, "")

	// 判断是 standalone_heading 还是 inline_prefix
	prefixFound, remainder := splitInlinePrefixAndBody(plain, matchLabels...)
	if prefixFound != "" {
		out.Prefix = prefixFound
	}
	if remainder == "" {
		out.Mode = AbstractModeStandaloneHeading
		_, out.PrefixRPr = extractCleanTitleStyle(cleaned, true)
		return out
	}

	out.Mode = AbstractModeInlinePrefix
	runs := runPattern.FindAllString(cleaned, -1)
	matchedPrefixIdx := -1
	for i, r := range runs {
		if isInstructionRedRun(r) {
			continue
		}
		rt := strings.TrimSpace(extractPlainText(r))
		if rt == "" {
			continue
		}
		if matchedPrefixIdx < 0 {
			for _, lb := range matchLabels {
				if strings.Contains(strings.ToLower(compactAllWhitespace(rt)), strings.ToLower(compactAllWhitespace(lb))) {
					matchedPrefixIdx = i
					out.PrefixRPr = stripColorAndUnderlineFromRPr(extractRunRPr(r), true, false)
					break
				}
			}
			continue
		}
		// 跳过纯格式括号说明文字，寻找模板正文示例（例如 xxxx / Machine / Numuber）的 rPr
		if !instructionHintRegex.MatchString(rt) && !strings.HasPrefix(rt, "(") && !strings.HasPrefix(rt, "（") {
			out.BodyRPr = stripColorAndUnderlineFromRPr(extractRunRPr(r), true, true)
			break
		}
	}
	if out.PrefixRPr == "" && len(runs) > 0 {
		out.PrefixRPr = stripColorAndUnderlineFromRPr(extractRunRPr(runs[0]), true, false)
	}
	return out
}

func splitInlinePrefixAndBody(plain string, matchLabels ...string) (prefix string, remainder string) {
	trimmed := strings.TrimSpace(plain)
	for _, lb := range matchLabels {
		nlb := strings.ToLower(compactAllWhitespace(lb))
		if strings.EqualFold(compactAllWhitespace(trimmed), nlb) {
			return "", ""
		}
		// 在原文寻找前缀字符后紧跟冒号
		var cb strings.Builder
		cut := -1
		for idx, r := range strings.ToLower(trimmed) {
			if r == ' ' || r == '\t' || r == '\u00a0' || r == '\u3000' {
				continue
			}
			cb.WriteRune(r)
			if cb.String() == nlb {
				cut = idx + len(string(r))
				break
			}
			if !strings.HasPrefix(nlb, cb.String()) {
				break
			}
		}
		if cut > 0 && cut <= len(trimmed) {
			rest := strings.TrimLeft(trimmed[cut:], " \t")
			if strings.HasPrefix(rest, "：") || strings.HasPrefix(rest, ":") {
				sepLen := 1
				if strings.HasPrefix(rest, "：") {
					sepLen = len("：")
				}
				rawPrefix := trimmed[:cut] + rest[:sepLen]
				if strings.HasPrefix(rest[sepLen:], " ") && !strings.HasPrefix(rest, "：") {
					rawPrefix += " "
				}
				rem := strings.TrimSpace(rest[sepLen:])
				return rawPrefix, rem
			}
		}
	}
	return "", trimmed
}

func detectKeywordSeparator(paraXML string, fallback string) string {
	txt := trailingNoteRegex.ReplaceAllString(extractPlainText(stripInlineTemplateInstructions(paraXML)), "")
	_, body := splitInlinePrefixAndBody(txt, "关键词", "keywords", "key words")
	if strings.Contains(body, "；") {
		return "；"
	}
	if strings.Contains(body, "; ") {
		return "; "
	}
	if strings.Contains(body, ",  ") {
		return ",  "
	}
	if strings.Contains(body, ", ") {
		return ", "
	}
	if strings.Contains(body, "、") {
		return "、"
	}
	return fallback
}

func detectPureCompletedExemplar(cleanedDocXML string, elements []string, bodyStartIdx int) bool {
	// 若原文含有指令括号说明或占位符（XXX/202X），说明这是官方模板，不是往届成稿
	if strings.Contains(cleanedDocXML, "XXX") || strings.Contains(cleanedDocXML, "202X") {
		return false
	}
	for i := 0; i < len(elements) && i < bodyStartIdx+10; i++ {
		txt := extractPlainText(elements[i])
		if instructionHintRegex.MatchString(txt) || strings.Contains(txt, "请填写") || strings.Contains(txt, "示例") {
			return false
		}
	}
	longBodyParas := 0
	for i := bodyStartIdx; i < len(elements); i++ {
		if len([]rune(extractPlainText(elements[i]))) >= 60 {
			longBodyParas++
		}
	}
	return longBodyParas >= 10
}

func cropTemplateElementsToTargetSample(elements []string, preferredSample string) []string {
	sciAnchor, artsAnchor := -1, -1
	for i, elem := range elements {
		txt := compactAllWhitespace(extractPlainText(elem))
		if sciAnchor < 0 && strings.Contains(txt, "理工类") && (strings.Contains(txt, "范本") || strings.Contains(txt, "模板") || strings.Contains(txt, "示例")) {
			sciAnchor = i
		}
		if artsAnchor < 0 && (strings.Contains(txt, "文科类") || strings.Contains(txt, "经管类") || strings.Contains(txt, "人文社科")) && (strings.Contains(txt, "范本") || strings.Contains(txt, "模板") || strings.Contains(txt, "示例")) {
			artsAnchor = i
		}
	}
	if sciAnchor >= 0 {
		end := len(elements)
		if artsAnchor > sciAnchor {
			end = artsAnchor
		}
		if strings.EqualFold(strings.TrimSpace(preferredSample), templateprofile.SampleArts) && artsAnchor > sciAnchor && artsAnchor+1 < len(elements) {
			return elements[artsAnchor+1:]
		}
		if sciAnchor+1 < end {
			return elements[sciAnchor+1 : end]
		}
	}
	// 检查“前置撰写规范 + 后半部嵌入范本”结构
	if len(elements) > 10 {
		firstNonEmpty := ""
		for _, el := range elements {
			if t := compactAllWhitespace(extractPlainText(el)); t != "" {
				firstNonEmpty = t
				break
			}
		}
		if strings.Contains(firstNonEmpty, "撰写规范") || strings.Contains(firstNonEmpty, "写作规范") || strings.Contains(firstNonEmpty, "撰写要求") || strings.HasPrefix(firstNonEmpty, "附件") {
			for i := 3; i < len(elements); i++ {
				t := compactAllWhitespace(extractPlainText(elements[i]))
				if t == "毕业论文（设计）" || t == "毕业设计（论文）" || t == "本科毕业论文（设计）" || t == "本科毕业设计（论文）" || t == "本科毕业论文/设计" {
					start := i
					for j := i - 1; j >= 0 && j >= i-6; j-- {
						if elementHasVisualDrawing(elements[j]) {
							start = j
							continue
						}
						prev := compactAllWhitespace(extractPlainText(elements[j]))
						if strings.HasPrefix(prev, "学号") || strings.HasPrefix(prev, "分类号") || strings.HasSuffix(prev, "大学") || strings.HasSuffix(prev, "学院") {
							start = j
						}
					}
					return elements[start:]
				}
			}
		}
	}
	return elements
}

func minPositiveIdx(limit int, values ...int) int {
	best := limit
	for _, v := range values {
		if v >= 0 && v < best {
			best = v
		}
	}
	return best
}

// minIdxAfter 返回严格大于 start 且小于 limit 的最小候选索引；无合适候选时返回 limit（且保证不小于 start）。
func minIdxAfter(start, limit int, values ...int) int {
	best := limit
	for _, v := range values {
		if v > start && v < best {
			best = v
		}
	}
	if best < start {
		return start
	}
	return best
}

func appendUniqueStr(dst []string, item string) []string {
	if item == "" {
		return dst
	}
	for _, v := range dst {
		if v == item {
			return dst
		}
	}
	return append(dst, item)
}
