package templateskeleton

import (
	"context"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperparse"
	"github.com/paper-format-checker/backend/internal/core/transplant"
)

var (
	sectPrHeaderFooterRefRegex         = regexp.MustCompile(`<w:(?:headerReference|footerReference)\b[^>]*/>`)
	sectPrInlineRegex                  = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>|<w:sectPr\b[^>]*/>`)
	pageBreakBeforeInlineRegex         = regexp.MustCompile(`<w:pageBreakBefore\b[^>]*/>`)
	headerPlaceholderYearRegex         = regexp.MustCompile(`(?:20(?:2[Xx×]|[Xx×]{2})|[Xx×]{3,4})\s*届`)
	headerPlaceholderMajorRegex        = regexp.MustCompile(`(?:[Xx×]{2,4}|某某|请填写)\s*专业`)
	coverDatePlaceholderRegex          = regexp.MustCompile(`(?:20(?:2[Xx×]|[Xx×]{2})|二[〇○零O]二[Xx×]|[Xx×]{4})\s*年\s*(?:[Xx×]{1,2}|\d{0,2})?\s*月(?:\s*(?:[Xx×]{1,2}|\d{0,2})?\s*日)?`)
	coverGenericPromptPlaceholderRegex = regexp.MustCompile(`^(?:[（(\[【]\s*(?:请在此填写|请填写|此处填写|填写)[^）)\]】]{0,30}[）)\]】]|[Xx×]{4,})$`)
	coverTextBoxContentRegex           = regexp.MustCompile(`(?s)<w:txbxContent\b[^>]*>.*?</w:txbxContent>`)
	bookmarkStartTagRegex              = regexp.MustCompile(`<w:bookmarkStart\b[^>]*/>`)
	bookmarkEndTagRegex                = regexp.MustCompile(`<w:bookmarkEnd\b[^>]*/>`)
	bookmarkStartFullRegex             = regexp.MustCompile(`<w:bookmarkStart\b[^>]*/>|<w:bookmarkStart\b[^>]*></w:bookmarkStart>`)
	bookmarkEndFullRegex               = regexp.MustCompile(`<w:bookmarkEnd\b[^>]*/>|<w:bookmarkEnd\b[^>]*></w:bookmarkEnd>`)
	bookmarkIDAttrRegex                = regexp.MustCompile(`\bw:id="(-?\d+)"`)
)

// stripImportedTemplateBookmarks 剥离从学校模板封面/声明页抽取来的全部书签标记，
// 防止跨节/跨页截断的半截模板书签（如声明页末段未闭合的 _Toc*）污染学生论文并破坏目录刷新。
func stripImportedTemplateBookmarks(blocks []string) []string {
	if len(blocks) == 0 {
		return blocks
	}
	out := make([]string, len(blocks))
	for i, blk := range blocks {
		next := bookmarkStartFullRegex.ReplaceAllString(blk, "")
		next = bookmarkEndFullRegex.ReplaceAllString(next, "")
		out[i] = next
	}
	return out
}

// GraftFrontMatter 执行“分区无损嫁接”：
// 从模板无损抽取校徽/校名图、标准封面、声明页、摘要页标题、双样式摘要/关键词与目录骨架并嫁接到学生 .docx 前置区；
// 同时保持学生正文（第 1 章～参考文献/致谢/附录）及其内部公式、图片、表格、批注、脚注 100% 原样零损毁。
func GraftFrontMatter(ctx context.Context, templatePath string, studentOutputPath string, fallbackTitle string, parsed *paperparse.ParsedPaper) (*GraftReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	report := &GraftReport{
		CoverAction: CoverActionUnchanged,
	}
	if strings.TrimSpace(templatePath) == "" || strings.TrimSpace(studentOutputPath) == "" {
		return report, nil
	}

	skel, err := ExtractTemplateSkeleton(ctx, templatePath, "")
	if err != nil {
		return nil, err
	}
	if !skel.HasAnySkeletonFeature() {
		return report, nil
	}

	student, err := DetectStudentFrontMatter(ctx, studentOutputPath, fallbackTitle, parsed, skel)
	if err != nil {
		return nil, err
	}

	tplPkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return nil, fmt.Errorf("open template for grafting: %w", err)
	}
	stuPkg, err := ooxmlpkg.Open(studentOutputPath)
	if err != nil {
		return nil, fmt.Errorf("open student docx for grafting: %w", err)
	}
	rawStuDoc, ok := stuPkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("student docx missing word/document.xml")
	}
	stuBody, ok := splitDocumentBody(string(rawStuDoc))
	if !ok {
		return nil, fmt.Errorf("student word/document.xml missing body")
	}
	elements := stuBody.Elements

	var rebuiltFront []string
	cursor := 0
	protectedFrontCount := 0

	// ── 1. 封面分区处理 ──
	if skel.HasCover && (!student.HasCover || !student.CoverMatchesTemplateStructure) {
		filledCover, missing := fillCoverElements(skel.CoverElements, skel, student.ExtractedFields)
		filledCover = stripImportedTemplateBookmarks(filledCover)
		mergedCover, mergeErr := transplant.MergeFrontMatterPackageResources(tplPkg, stuPkg, filledCover)
		if mergeErr != nil {
			return nil, fmt.Errorf("merge cover resources: %w", mergeErr)
		}
		mergedCover = ensureCoverSectionBoundary(mergedCover)
		rebuiltFront = append(rebuiltFront, mergedCover...)
		protectedFrontCount += len(mergedCover)
		cursor = student.CoverEndIndex
		report.Changed = true
		report.CoverAction = CoverActionGrafted
		report.MissingCoverFields = appendUniqueList(report.MissingCoverFields, missing...)
		if !student.HasCover && skel.CoverHasVisualEmblem {
			report.AppliedActions = appendUniqueStr(report.AppliedActions, "已自动补齐学校校徽与标准封面")
		} else if !student.HasCover {
			report.AppliedActions = appendUniqueStr(report.AppliedActions, "已自动补齐学校标准封面骨架")
		} else if skel.CoverHasVisualEmblem && !student.CoverHasVisualEmblem {
			report.AppliedActions = appendUniqueStr(report.AppliedActions, "已替换为含校徽与标准表格的学校封面")
		} else {
			report.AppliedActions = appendUniqueStr(report.AppliedActions, "已按模板标准信息表重构封面")
		}
	} else {
		if student.CoverEndIndex > 0 {
			rebuiltFront = append(rebuiltFront, elements[cursor:student.CoverEndIndex]...)
			cursor = student.CoverEndIndex
		}
		if skel.HasCover && student.HasCover && student.CoverMatchesTemplateStructure {
			report.CoverAction = CoverActionStyledInPlace
		}
	}

	// ── 2. 声明/授权页处理 ──
	if skel.HasDeclaration && !student.HasDeclaration {
		declBlocks := sanitizeImportedSectionBoundaries(skel.DeclarationElements)
		declBlocks = stripImportedTemplateBookmarks(declBlocks)
		mergedDecl, mergeErr := transplant.MergeFrontMatterPackageResources(tplPkg, stuPkg, declBlocks)
		if mergeErr != nil {
			return nil, fmt.Errorf("merge declaration resources: %w", mergeErr)
		}
		if len(mergedDecl) > 0 && !elementStartsNewPage(mergedDecl[0]) {
			mergedDecl[0] = prependPageBreakBefore(mergedDecl[0])
		}
		rebuiltFront = append(rebuiltFront, mergedDecl...)
		protectedFrontCount += len(mergedDecl)
		report.Changed = true
		report.AppliedActions = appendUniqueStr(report.AppliedActions, "已补齐原创性声明/授权页")
	} else if student.HasDeclaration && student.DeclarationStart >= cursor && student.DeclarationEnd <= student.BodyStartIndex {
		if student.DeclarationStart > cursor {
			rebuiltFront = append(rebuiltFront, elements[cursor:student.DeclarationStart]...)
		}
		rebuiltFront = append(rebuiltFront, elements[student.DeclarationStart:student.DeclarationEnd]...)
		cursor = student.DeclarationEnd
	}

	// ── 3. 摘要页重复论文标题与中英文摘要/关键词重排 ──
	// 确定摘要起始位置以便先插入可能缺失的摘要页主/副标题
	absInsertPoint := firstValidIndex(student.BodyStartIndex, student.AbstractTitleIndex, student.AbstractCNStart, student.AbstractENStart, student.TOCStart)
	if absInsertPoint > cursor {
		rebuiltFront = append(rebuiltFront, elements[cursor:absInsertPoint]...)
		cursor = absInsertPoint
	}

	if skel.AbstractPageHasThesisTitle && !student.AbstractPageHasTitle && student.ExtractedFields["title"] != "" &&
		(student.AbstractCNStart >= 0 || student.AbstractENStart >= 0) {
		titlePara := buildParagraphWithRuns(stripPageBreakAndSectPr(skel.AbstractTitlePPr), []struct {
			rPr  string
			text string
		}{{rPr: skel.AbstractTitleRPr, text: student.ExtractedFields["title"]}})
		// 若这是封面/声明之后的摘要首页首段，且前一块未以 sectPr 结尾，确保在新页展示
		if len(rebuiltFront) == 0 || !strings.Contains(rebuiltFront[len(rebuiltFront)-1], "<w:sectPr") {
			titlePara = prependPageBreakBefore(titlePara)
		}
		rebuiltFront = append(rebuiltFront, titlePara)
		protectedFrontCount++
		if sub := student.ExtractedFields["subtitle"]; sub != "" && skel.AbstractSubtitleRPr != "" {
			subPara := buildParagraphWithRuns(stripPageBreakAndSectPr(skel.AbstractSubtitlePPr), []struct {
				rPr  string
				text string
			}{{rPr: skel.AbstractSubtitleRPr, text: "——" + strings.TrimLeft(sub, "—- ")}})
			rebuiltFront = append(rebuiltFront, subPara)
			protectedFrontCount++
		}
		report.Changed = true
		report.AppliedActions = appendUniqueStr(report.AppliedActions, "已补齐摘要页论文标题")
	} else if student.AbstractPageHasTitle && student.AbstractTitleIndex >= cursor && student.AbstractTitleIndex < student.BodyStartIndex {
		rebuiltFront = append(rebuiltFront, elements[student.AbstractTitleIndex])
		cursor = student.AbstractTitleIndex + 1
	}

	rearrangedAbstractOrKeywords := false

	// 中文摘要
	if student.AbstractCNStart >= 0 && student.AbstractCNStart < student.BodyStartIndex {
		if student.AbstractCNStart > cursor {
			rebuiltFront = append(rebuiltFront, elements[cursor:student.AbstractCNStart]...)
		}
		orig := elements[student.AbstractCNStart:student.AbstractCNEnd]
		stuMode := detectStudentSectionMode(orig, "中文摘要", "摘要")
		if skel.AbstractCN.Mode != AbstractModeUnknown && stuMode != skel.AbstractCN.Mode && len(student.AbstractCNText) > 0 {
			aligned, changed := renderAlignedSection(skel.AbstractCN, student.AbstractCNText, false, nil)
			if changed {
				aligned = preserveOriginalSectionMarkers(aligned, orig)
				rebuiltFront = append(rebuiltFront, aligned...)
				rearrangedAbstractOrKeywords = true
				if skel.AbstractCN.Mode == AbstractModeInlinePrefix && skel.AbstractCN.Prefix != "" {
					report.PreservedInlinePrefixes = appendUniqueStr(report.PreservedInlinePrefixes, extractPlainText(aligned[0]))
				}
			} else {
				rebuiltFront = append(rebuiltFront, orig...)
			}
		} else {
			rebuiltFront = append(rebuiltFront, orig...)
		}
		cursor = student.AbstractCNEnd
	}

	// 中文关键词
	if student.KeywordsCNStart >= 0 && student.KeywordsCNStart < student.BodyStartIndex {
		if student.KeywordsCNStart > cursor {
			rebuiltFront = append(rebuiltFront, elements[cursor:student.KeywordsCNStart]...)
		}
		orig := elements[student.KeywordsCNStart:student.KeywordsCNEnd]
		stuMode := detectStudentSectionMode(orig, "关键词")
		if skel.KeywordsCN.Mode != AbstractModeUnknown && stuMode != skel.KeywordsCN.Mode && len(student.KeywordsCNList) > 0 {
			aligned, changed := renderAlignedSection(skel.KeywordsCN, nil, true, student.KeywordsCNList)
			if changed {
				aligned = preserveOriginalSectionMarkers(aligned, orig)
				rebuiltFront = append(rebuiltFront, aligned...)
				rearrangedAbstractOrKeywords = true
				if skel.KeywordsCN.Mode == AbstractModeInlinePrefix && skel.KeywordsCN.Prefix != "" {
					report.PreservedInlinePrefixes = appendUniqueStr(report.PreservedInlinePrefixes, extractPlainText(aligned[0]))
				}
			} else {
				rebuiltFront = append(rebuiltFront, orig...)
			}
		} else {
			rebuiltFront = append(rebuiltFront, orig...)
		}
		cursor = student.KeywordsCNEnd
	}

	// 英文摘要
	if student.AbstractENStart >= 0 && student.AbstractENStart < student.BodyStartIndex {
		if student.AbstractENStart > cursor {
			rebuiltFront = append(rebuiltFront, elements[cursor:student.AbstractENStart]...)
		}
		orig := elements[student.AbstractENStart:student.AbstractENEnd]
		stuMode := detectStudentSectionMode(orig, "abstract")
		if skel.AbstractEN.Mode != AbstractModeUnknown && stuMode != skel.AbstractEN.Mode && len(student.AbstractENText) > 0 {
			aligned, changed := renderAlignedSection(skel.AbstractEN, student.AbstractENText, false, nil)
			if changed {
				aligned = preserveOriginalSectionMarkers(aligned, orig)
				rebuiltFront = append(rebuiltFront, aligned...)
				rearrangedAbstractOrKeywords = true
				if skel.AbstractEN.Mode == AbstractModeInlinePrefix && skel.AbstractEN.Prefix != "" {
					report.PreservedInlinePrefixes = appendUniqueStr(report.PreservedInlinePrefixes, extractPlainText(aligned[0]))
				}
			} else {
				rebuiltFront = append(rebuiltFront, orig...)
			}
		} else {
			rebuiltFront = append(rebuiltFront, orig...)
		}
		cursor = student.AbstractENEnd
	}

	// 英文关键词
	if student.KeywordsENStart >= 0 && student.KeywordsENStart < student.BodyStartIndex {
		if student.KeywordsENStart > cursor {
			rebuiltFront = append(rebuiltFront, elements[cursor:student.KeywordsENStart]...)
		}
		orig := elements[student.KeywordsENStart:student.KeywordsENEnd]
		stuMode := detectStudentSectionMode(orig, "keywords", "key words")
		if skel.KeywordsEN.Mode != AbstractModeUnknown && stuMode != skel.KeywordsEN.Mode && len(student.KeywordsENList) > 0 {
			aligned, changed := renderAlignedSection(skel.KeywordsEN, nil, true, student.KeywordsENList)
			if changed {
				aligned = preserveOriginalSectionMarkers(aligned, orig)
				rebuiltFront = append(rebuiltFront, aligned...)
				rearrangedAbstractOrKeywords = true
				if skel.KeywordsEN.Mode == AbstractModeInlinePrefix && skel.KeywordsEN.Prefix != "" {
					report.PreservedInlinePrefixes = appendUniqueStr(report.PreservedInlinePrefixes, extractPlainText(aligned[0]))
				}
			} else {
				rebuiltFront = append(rebuiltFront, orig...)
			}
		} else {
			rebuiltFront = append(rebuiltFront, orig...)
		}
		cursor = student.KeywordsENEnd
	}

	if rearrangedAbstractOrKeywords {
		report.Changed = true
		report.AppliedActions = appendUniqueStr(report.AppliedActions, "已按模板骨架重排中英文摘要与关键词格式")
	}

	// ── 4. 目录骨架补齐 ──
	if cursor < student.BodyStartIndex {
		rebuiltFront = append(rebuiltFront, elements[cursor:student.BodyStartIndex]...)
		cursor = student.BodyStartIndex
	}
	if skel.HasTOC && !student.HasTOC && student.BodyStartIndex < len(elements) {
		tocBlocks := buildMissingTOCElems(skel.TOCHeadingElement, elements[student.BodyStartIndex:], skel.TOCIncludedUnnumbered)
		rebuiltFront = append(rebuiltFront, tocBlocks...)
		protectedFrontCount += len(tocBlocks)
		report.Changed = true
		report.AppliedActions = appendUniqueStr(report.AppliedActions, "已补齐目录页骨架")
	}

	// 页眉占位缺失提示（若模板页眉存在 XXX专业 而学生未填写专业）
	if skel.HeaderHasDynamicPlaceholder && strings.TrimSpace(student.ExtractedFields["major"]) == "" {
		report.MissingCoverFields = appendUniqueList(report.MissingCoverFields, "专业")
	}
	report.MissingCoverFields = orderMissingFields(report.MissingCoverFields)
	report.ProtectedFrontElementCount = protectedFrontCount

	if !report.Changed {
		return report, nil
	}

	// ── 5. 拼接原封不动的学生正文与后置区，以及末尾 sectPr ──
	var outDoc strings.Builder
	outDoc.WriteString(stuBody.Prefix)
	for _, el := range rebuiltFront {
		outDoc.WriteString(el)
	}
	for i := student.BodyStartIndex; i < len(elements); i++ {
		outDoc.WriteString(elements[i])
	}
	outDoc.WriteString(stuBody.TerminalSectPr)
	outDoc.WriteString(stuBody.Suffix)

	if err := stuPkg.Set("word/document.xml", []byte(outDoc.String())); err != nil {
		return nil, fmt.Errorf("write grafted document.xml: %w", err)
	}
	if err := stuPkg.Write(studentOutputPath); err != nil {
		return nil, fmt.Errorf("save grafted student docx: %w", err)
	}
	return report, nil
}

// FillHeaderFooterPlaceholders 在完成页眉页脚模板移植后，把“XXX专业 / 202X届 / 论文题目”等动态占位替换为学生真实信息；
// 对学长往届成稿中的旧专业或旧年份也同步执行防串味清洗。
func FillHeaderFooterPlaceholders(docxPath string, fields map[string]string) (int, error) {
	if strings.TrimSpace(docxPath) == "" {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, fmt.Errorf("open docx for header placeholder fill: %w", err)
	}
	major := strings.TrimSpace(fields["major"])
	year := strings.TrimSpace(fields["year"])
	title := strings.TrimSpace(fields["title"])

	changed := 0
	for _, partName := range pkg.Names() {
		base := filepath.Base(partName)
		if (!strings.HasPrefix(base, "header") && !strings.HasPrefix(base, "footer")) || !strings.HasSuffix(base, ".xml") {
			continue
		}
		raw, ok := pkg.Get(partName)
		if !ok {
			continue
		}
		xmlStr := string(raw)
		orig := xmlStr

		if major != "" {
			cleanMajor := strings.TrimSuffix(major, "专业")
			replacement := cleanMajor + "专业"
			xmlStr = headerPlaceholderMajorRegex.ReplaceAllString(xmlStr, xmlEscapeText(replacement))
		}
		if year != "" {
			cleanYear := strings.TrimSuffix(year, "届")
			xmlStr = headerPlaceholderYearRegex.ReplaceAllString(xmlStr, xmlEscapeText(cleanYear)+"届")
		}
		if title != "" {
			xmlStr = strings.ReplaceAll(xmlStr, "{{title}}", xmlEscapeText(title))
			xmlStr = strings.ReplaceAll(xmlStr, "{{论文题目}}", xmlEscapeText(title))
		}

		// 若 <w:t> 被拆分在邻近 run 中（例如 <w:t>XXX</w:t> 与 <w:t> 专业</w:t>），按段级降级替换一次
		if major != "" && (strings.Contains(xmlStr, "XXX") || strings.Contains(xmlStr, "×××")) {
			xmlStr = paraSplitPattern.ReplaceAllStringFunc(xmlStr, func(p string) string {
				plain := extractPlainText(p)
				if !headerPlaceholderMajorRegex.MatchString(plain) && !headerPlaceholderYearRegex.MatchString(plain) {
					return p
				}
				nextText := plain
				if major != "" {
					cleanMajor := strings.TrimSuffix(major, "专业")
					nextText = headerPlaceholderMajorRegex.ReplaceAllString(nextText, cleanMajor+"专业")
				}
				if year != "" {
					cleanYear := strings.TrimSuffix(year, "届")
					nextText = headerPlaceholderYearRegex.ReplaceAllString(nextText, cleanYear+"届")
				}
				if nextText == plain {
					return p
				}
				return replaceParagraphContentKeepingStyle(p, nextText, true)
			})
		}

		if xmlStr != orig {
			_ = pkg.Set(partName, []byte(xmlStr))
			changed++
		}
	}
	if changed > 0 {
		if err := pkg.Write(docxPath); err != nil {
			return 0, fmt.Errorf("write header placeholder updates: %w", err)
		}
	}
	return changed, nil
}

func fillCoverElements(coverElems []string, skel *TemplateSkeleton, fields map[string]string) ([]string, []string) {
	filled := make([]string, 0, len(coverElems))
	var missing []string

	sampleSet := map[string]string{}
	if skel != nil {
		for k, v := range skel.TemplateSampleValues {
			if strings.TrimSpace(v) != "" {
				sampleSet[k] = v
			}
		}
	}

	for _, elem := range coverElems {
		trimmed := strings.TrimSpace(elem)
		if strings.HasPrefix(trimmed, "<w:tbl") {
			tbl, tblMissing := fillCoverTableElement(elem, fields)
			filled = append(filled, tbl)
			missing = appendUniqueList(missing, tblMissing...)
			continue
		}
		if strings.Contains(elem, "<w:txbxContent") {
			tbxElem, tbxMissing := fillCoverTextBoxElement(elem, fields)
			filled = append(filled, tbxElem)
			missing = appendUniqueList(missing, tbxMissing...)
			continue
		}
		if elementHasVisualDrawing(elem) {
			filled = append(filled, elem)
			continue
		}

		txt := extractPlainText(elem)
		if txt == "" {
			filled = append(filled, elem)
			continue
		}

		// 处理日期行（如“202X 年 月”）
		if coverDatePlaceholderRegex.MatchString(txt) || (strings.Contains(txt, "202") && strings.Contains(txt, "年") && strings.Contains(txt, "月") && len([]rune(txt)) <= 20) {
			if d := strings.TrimSpace(fields["date"]); d != "" {
				filled = append(filled, replaceParagraphContentKeepingStyle(elem, d, true))
			} else if coverDatePlaceholderRegex.MatchString(txt) || (skel != nil && skel.IsPureCompletedExemplar) {
				filled = append(filled, replaceParagraphContentKeepingStyle(elem, "    年   月", true))
				missing = appendUniqueList(missing, "日期")
			} else {
				filled = append(filled, elem)
			}
			continue
		}

		// 处理副标题占位于段中（例如“——以XXXX为例”）
		if strings.HasPrefix(strings.TrimSpace(txt), "——") || strings.HasPrefix(strings.TrimSpace(txt), "--") {
			if sub := strings.TrimSpace(fields["subtitle"]); sub != "" {
				filled = append(filled, replaceParagraphContentKeepingStyle(elem, "——"+strings.TrimLeft(sub, "—- "), true))
			} else {
				filled = append(filled, replaceParagraphContentKeepingStyle(elem, "", true))
			}
			continue
		}

		// 处理非表格冒号字段行（如“学院：计算机工程学院”）
		if m := studentFieldColonRegex.FindStringSubmatch(txt); len(m) == 3 {
			if k, disp := CanonicalCoverFieldKey(m[1]); k != "" {
				if val := strings.TrimSpace(fields[k]); val != "" {
					filled = append(filled, replaceParagraphContentKeepingStyle(elem, m[1]+"："+val, true))
				} else {
					filled = append(filled, replaceParagraphContentKeepingStyle(elem, m[1]+"：", true))
					if k != "subtitle" {
						missing = appendUniqueList(missing, disp)
					}
				}
				continue
			}
		}

		// 往届学长完整成稿防串味：若段落恰好等于学长示例值，替换或清空
		if skel != nil && skel.IsPureCompletedExemplar {
			matchedSampleKey := ""
			for k, sv := range sampleSet {
				if strings.TrimSpace(sv) == strings.TrimSpace(txt) {
					matchedSampleKey = k
					break
				}
			}
			if matchedSampleKey != "" {
				if val := strings.TrimSpace(fields[matchedSampleKey]); val != "" {
					filled = append(filled, replaceParagraphContentKeepingStyle(elem, val, true))
				} else {
					filled = append(filled, replaceParagraphContentKeepingStyle(elem, "", true))
				}
				continue
			}
		}

		// 清洗纯占位提示段落（如“[请在此填写题目]”、“××××”）
		if coverGenericPromptPlaceholderRegex.MatchString(strings.TrimSpace(txt)) {
			filled = append(filled, replaceParagraphContentKeepingStyle(elem, "", true))
			continue
		}

		filled = append(filled, elem)
	}
	return filled, missing
}

func fillCoverTextBoxElement(elem string, fields map[string]string) (string, []string) {
	var missing []string
	updated := coverTextBoxContentRegex.ReplaceAllStringFunc(elem, func(box string) string {
		return paraSplitPattern.ReplaceAllStringFunc(box, func(p string) string {
			txt := strings.TrimSpace(extractPlainText(p))
			if txt == "" {
				return p
			}
			if coverDatePlaceholderRegex.MatchString(txt) {
				if d := strings.TrimSpace(fields["date"]); d != "" {
					return replaceParagraphContentKeepingStyle(p, d, true)
				}
				missing = appendUniqueList(missing, "日期")
				return replaceParagraphContentKeepingStyle(p, "    年   月", true)
			}
			if m := studentFieldColonRegex.FindStringSubmatch(txt); len(m) == 3 {
				if k, disp := CanonicalCoverFieldKey(m[1]); k != "" {
					if val := strings.TrimSpace(fields[k]); val != "" {
						return replaceParagraphContentKeepingStyle(p, m[1]+"："+val, true)
					}
					if k != "subtitle" {
						missing = appendUniqueList(missing, disp)
					}
					return replaceParagraphContentKeepingStyle(p, m[1]+"：", true)
				}
			}
			if coverGenericPromptPlaceholderRegex.MatchString(txt) {
				return replaceParagraphContentKeepingStyle(p, "", true)
			}
			return p
		})
	})
	return updated, missing
}

func fillCoverTableElement(tblXML string, fields map[string]string) (string, []string) {
	var missing []string
	lastKey := ""
	updated := tblRowSplitPattern.ReplaceAllStringFunc(tblXML, func(row string) string {
		cells := tblCellSplitPattern.FindAllString(row, -1)
		if len(cells) < 2 {
			return row
		}
		labelText := extractPlainText(cells[0])
		key, display := CanonicalCoverFieldKey(labelText)
		valText := extractPlainText(cells[len(cells)-1])

		// 特殊处理题目紧接的第二行副标题“ | ——以 XXXX 为例”
		if key == "" && lastKey == "title" && (strings.HasPrefix(valText, "——") || strings.HasPrefix(valText, "--") || strings.Contains(valText, "XXXX") || strings.Contains(valText, "xxx")) {
			key = "subtitle"
			display = "副标题"
		}
		if key == "" {
			return row
		}
		lastKey = key

		// 在第 1..len(cells)-1 找目标值单元格（优先最后一个，通常即右列输入格）
		targetIdx := len(cells) - 1
		studentVal := strings.TrimSpace(fields[key])
		var newCell string
		if key == "subtitle" {
			if studentVal != "" {
				newCell = replaceCellValueKeepingFormat(cells[targetIdx], "——"+strings.TrimLeft(studentVal, "—- "), true)
			} else {
				newCell = replaceCellValueKeepingFormat(cells[targetIdx], "", true)
			}
		} else if studentVal != "" {
			newCell = replaceCellValueKeepingFormat(cells[targetIdx], studentVal, true)
		} else {
			// 未抽到字段时彻底清空模板示范红字或学长值，保持下划线边框与空段落占位
			newCell = replaceCellValueKeepingFormat(cells[targetIdx], "", true)
			if display != "" {
				missing = appendUniqueList(missing, display)
			}
		}
		return strings.Replace(row, cells[targetIdx], newCell, 1)
	})
	return updated, missing
}

func ensureCoverSectionBoundary(coverBlocks []string) []string {
	out := sanitizeImportedSectionBoundaries(coverBlocks)
	if len(out) == 0 {
		return out
	}
	for _, b := range out {
		if strings.Contains(b, "<w:sectPr") {
			return out
		}
	}
	coverSectPr := `<w:sectPr><w:type w:val="nextPage"/></w:sectPr>`
	lastIdx := len(out) - 1
	if strings.HasPrefix(strings.TrimSpace(out[lastIdx]), "<w:p") {
		out[lastIdx] = attachSectPrIntoParagraph(out[lastIdx], coverSectPr)
		return out
	}
	out = append(out, `<w:p><w:pPr>`+coverSectPr+`</w:pPr></w:p>`)
	return out
}

func sanitizeImportedSectionBoundaries(blocks []string) []string {
	out := make([]string, len(blocks))
	for i, b := range blocks {
		if strings.Contains(b, "<w:sectPr") {
			b = sectPrInlineRegex.ReplaceAllStringFunc(b, func(sp string) string {
				return sectPrHeaderFooterRefRegex.ReplaceAllString(sp, "")
			})
		}
		out[i] = b
	}
	return out
}

func attachSectPrIntoParagraph(paraXML string, sectPr string) string {
	if strings.Contains(paraXML, "<w:sectPr") {
		return paraXML
	}
	if strings.Contains(paraXML, "</w:pPr>") {
		return strings.Replace(paraXML, "</w:pPr>", sectPr+"</w:pPr>", 1)
	}
	if strings.HasSuffix(paraXML, "/>") {
		return `<w:p><w:pPr>` + sectPr + `</w:pPr></w:p>`
	}
	if idx := strings.IndexByte(paraXML, '>'); idx >= 0 {
		return paraXML[:idx+1] + `<w:pPr>` + sectPr + `</w:pPr>` + paraXML[idx+1:]
	}
	return paraXML
}

func stripPageBreakAndSectPr(pPr string) string {
	if pPr == "" {
		return ""
	}
	out := sectPrInlineRegex.ReplaceAllString(pPr, "")
	out = pageBreakBeforeInlineRegex.ReplaceAllString(out, "")
	return out
}

func prependPageBreakBefore(paraXML string) string {
	if strings.Contains(paraXML, "<w:pageBreakBefore") {
		return paraXML
	}
	if strings.Contains(paraXML, "<w:pPr>") {
		return strings.Replace(paraXML, "<w:pPr>", "<w:pPr><w:pageBreakBefore/>", 1)
	}
	if strings.HasSuffix(paraXML, "/>") {
		return `<w:p><w:pPr><w:pageBreakBefore/></w:pPr></w:p>`
	}
	if idx := strings.IndexByte(paraXML, '>'); idx >= 0 {
		return paraXML[:idx+1] + `<w:pPr><w:pageBreakBefore/></w:pPr>` + paraXML[idx+1:]
	}
	return paraXML
}

func elementStartsNewPage(elem string) bool {
	return strings.Contains(elem, "<w:pageBreakBefore") ||
		strings.Contains(elem, `<w:br w:type="page"`)
}

func renderAlignedSection(spec InlineSectionSkeleton, paras []string, isKeywords bool, keywords []string) ([]string, bool) {
	if isKeywords {
		if len(keywords) == 0 {
			return nil, false
		}
		sep := spec.Separator
		if sep == "" {
			sep = "；"
		}
		joined := strings.Join(keywords, sep)
		if spec.Mode == AbstractModeInlinePrefix {
			p := buildParagraphWithRuns(spec.ParagraphPPr, []struct {
				rPr  string
				text string
			}{
				{rPr: spec.PrefixRPr, text: spec.Prefix},
				{rPr: spec.BodyRPr, text: joined},
			})
			return []string{p}, true
		}
		if spec.Mode == AbstractModeStandaloneHeading {
			head := spec.RawHeadingXML
			if head == "" {
				head = buildParagraphWithRuns("", []struct {
					rPr  string
					text string
				}{{rPr: spec.PrefixRPr, text: strings.TrimRight(spec.Prefix, ":： ")}})
			}
			body := buildParagraphWithRuns(stripPageBreakAndSectPr(spec.ParagraphPPr), []struct {
				rPr  string
				text string
			}{{rPr: spec.BodyRPr, text: joined}})
			return []string{head, body}, true
		}
		return nil, false
	}

	if len(paras) == 0 {
		return nil, false
	}
	if spec.Mode == AbstractModeInlinePrefix {
		out := make([]string, 0, len(paras))
		for idx, text := range paras {
			if idx == 0 {
				out = append(out, buildParagraphWithRuns(spec.ParagraphPPr, []struct {
					rPr  string
					text string
				}{
					{rPr: spec.PrefixRPr, text: spec.Prefix},
					{rPr: spec.BodyRPr, text: text},
				}))
			} else {
				out = append(out, buildParagraphWithRuns(stripPageBreakAndSectPr(spec.ParagraphPPr), []struct {
					rPr  string
					text string
				}{
					{rPr: spec.BodyRPr, text: text},
				}))
			}
		}
		return out, true
	}
	if spec.Mode == AbstractModeStandaloneHeading {
		out := make([]string, 0, len(paras)+1)
		head := spec.RawHeadingXML
		if head == "" {
			head = buildParagraphWithRuns("", []struct {
				rPr  string
				text string
			}{{rPr: spec.PrefixRPr, text: strings.TrimRight(spec.Prefix, ":： ")}})
		}
		out = append(out, head)
		for _, text := range paras {
			out = append(out, buildParagraphWithRuns(stripPageBreakAndSectPr(spec.ParagraphPPr), []struct {
				rPr  string
				text string
			}{{rPr: spec.BodyRPr, text: text}}))
		}
		return out, true
	}
	return nil, false
}

var (
	tocArabicHeadingRegex = regexp.MustCompile(`^([1-9]\d*(?:\.\d+){0,2})\s+\S+`)
	tocCNChapterRegex     = regexp.MustCompile(`^第[一二三四五六七八九十百零]+章\s*\S*`)
)

type tocCachedItem struct {
	title string
	level int
}

func extractCachedTOCEntriesFromBody(bodyElems []string, allowedUnnumbered map[string]bool) []tocCachedItem {
	items := make([]tocCachedItem, 0, 24)
	seen := make(map[string]bool)
	for _, el := range bodyElems {
		if !strings.HasPrefix(strings.TrimSpace(el), "<w:p") {
			continue
		}
		text := strings.TrimSpace(strings.Join(strings.Fields(extractPlainText(el)), " "))
		if text == "" || len([]rune(text)) > 48 {
			continue
		}
		// 跳过明显属于正文句子的文本（以中文句末标点结尾）
		if strings.HasSuffix(text, "。") || strings.HasSuffix(text, "；") || strings.HasSuffix(text, "，") {
			continue
		}
		level := 0
		display := text
		if m := tocArabicHeadingRegex.FindStringSubmatch(text); len(m) == 2 {
			dots := strings.Count(m[1], ".")
			if dots <= 2 {
				level = dots + 1
			}
		} else if tocCNChapterRegex.MatchString(text) {
			level = 1
		} else if transplant.MatchAllowedUnnumberedTOCHeading(text, allowedUnnumbered) {
			level = 1
			display = transplant.NormalizeUnnumberedTOCHeadingDisplay(text)
		}
		if level == 0 || display == "" || seen[display] {
			continue
		}
		seen[display] = true
		items = append(items, tocCachedItem{title: display, level: level})
	}
	return items
}

func buildMissingTOCElems(tocHeadingXML string, bodyElems []string, allowedUnnumbered map[string]bool) []string {
	heading := strings.TrimSpace(tocHeadingXML)
	if heading == "" {
		heading = `<w:p><w:pPr><w:pageBreakBefore/><w:jc w:val="center"/></w:pPr><w:r><w:t>目      录</w:t></w:r></w:p>`
	} else {
		heading = prependPageBreakBefore(stripPageBreakAndSectPrPreserveBreak(heading))
	}
	entries := extractCachedTOCEntriesFromBody(bodyElems, allowedUnnumbered)
	if len(entries) == 0 {
		tocFieldPara := `<w:p><w:pPr><w:pStyle w:val="TOC1"/><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr>` +
			`<w:r><w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r>` +
			`<w:r><w:instrText xml:space="preserve"> TOC \o "1-3" \h \z \u </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
			`<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
		return []string{heading, tocFieldPara}
	}

	out := make([]string, 0, len(entries)+3)
	out = append(out, heading)
	// TOC 域起始段（带 dirty=true，Word/LibreOffice 刷新时用真实页码替换 separate..end 之间条目，未刷新时直接展示下方缓存条目）
	out = append(out, `<w:p><w:r><w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \o "1-3" \h \z \u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`)
	for _, entry := range entries {
		styleID := fmt.Sprintf("TOC%d", entry.level)
		escaped := html.EscapeString(entry.title)
		tTag := `<w:t>` + escaped + `</w:t>`
		if strings.Contains(entry.title, " ") {
			tTag = `<w:t xml:space="preserve">` + escaped + `</w:t>`
		}
		out = append(out, fmt.Sprintf(
			`<w:p><w:pPr><w:pStyle w:val="%s"/><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="9000"/></w:tabs></w:pPr>`+
				`<w:r>%s</w:r><w:r><w:tab/></w:r><w:r><w:t>1</w:t></w:r></w:p>`,
			styleID, tTag,
		))
	}
	// TOC 域结束段兼节尾分节符（保证整个目录位于独立分节，后续正文另页起）
	out = append(out, `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)
	return out
}

func stripPageBreakAndSectPrPreserveBreak(paraXML string) string {
	return sectPrInlineRegex.ReplaceAllString(paraXML, "")
}

// preserveOriginalSectionMarkers 从重排前的原学生段落集合中提取全部目录书签 (<w:bookmarkStart>/<w:bookmarkEnd>) 与内联分节符 (<w:sectPr>)，
// 无损迁入重排后的目标段落中，确保 Word 自动目录锚点与原文档节划分零丢失。
func preserveOriginalSectionMarkers(rebuiltParas []string, origElems []string) []string {
	if len(rebuiltParas) == 0 || len(origElems) == 0 {
		return rebuiltParas
	}
	out := append([]string(nil), rebuiltParas...)

	var starts []string
	var ends []string
	startIDs := map[string]bool{}
	endIDs := map[string]bool{}
	var origSectPr string
	for _, el := range origElems {
		for _, bm := range bookmarkStartTagRegex.FindAllString(el, -1) {
			starts = append(starts, bm)
			if m := bookmarkIDAttrRegex.FindStringSubmatch(bm); len(m) == 2 {
				startIDs[m[1]] = true
			}
		}
		for _, bm := range bookmarkEndTagRegex.FindAllString(el, -1) {
			ends = append(ends, bm)
			if m := bookmarkIDAttrRegex.FindStringSubmatch(bm); len(m) == 2 {
				endIDs[m[1]] = true
			}
		}
		if sects := sectPrInlineRegex.FindAllString(el, -1); len(sects) > 0 {
			origSectPr = sects[len(sects)-1]
		}
	}

	var endForFirst []string
	var endForLast []string
	for _, bm := range ends {
		id := ""
		if m := bookmarkIDAttrRegex.FindStringSubmatch(bm); len(m) == 2 {
			id = m[1]
		}
		if id != "" && startIDs[id] {
			endForFirst = append(endForFirst, bm)
		} else {
			endForLast = append(endForLast, bm)
		}
	}
	_ = endIDs

	if len(starts) > 0 {
		out[0] = insertBookmarkStartsInParagraph(out[0], strings.Join(starts, ""))
	}
	if len(endForFirst) > 0 {
		out[0] = appendBookmarkEndsInParagraph(out[0], strings.Join(endForFirst, ""))
	}
	if len(endForLast) > 0 {
		lastIdx := len(out) - 1
		out[lastIdx] = appendBookmarkEndsInParagraph(out[lastIdx], strings.Join(endForLast, ""))
	}
	if origSectPr != "" {
		hasSect := false
		for _, p := range out {
			if strings.Contains(p, "<w:sectPr") {
				hasSect = true
				break
			}
		}
		if !hasSect {
			lastIdx := len(out) - 1
			out[lastIdx] = attachSectPrIntoParagraph(out[lastIdx], origSectPr)
		}
	}
	return out
}

func insertBookmarkStartsInParagraph(paraXML, starts string) string {
	if starts == "" {
		return paraXML
	}
	if pPrEnd := strings.Index(paraXML, "</w:pPr>"); pPrEnd >= 0 {
		pos := pPrEnd + len("</w:pPr>")
		return paraXML[:pos] + starts + paraXML[pos:]
	}
	if idx := strings.IndexByte(paraXML, '>'); idx >= 0 && !strings.HasSuffix(paraXML, "/>") {
		return paraXML[:idx+1] + starts + paraXML[idx+1:]
	}
	return paraXML
}

func detectStudentSectionMode(origElems []string, matchLabels ...string) AbstractLayoutMode {
	for _, el := range origElems {
		txt := extractPlainText(el)
		if txt == "" {
			continue
		}
		_, rem := splitInlinePrefixAndBody(txt, matchLabels...)
		if strings.TrimSpace(rem) != "" {
			return AbstractModeInlinePrefix
		}
		return AbstractModeStandaloneHeading
	}
	return AbstractModeUnknown
}

func appendBookmarkEndsInParagraph(paraXML, ends string) string {
	if ends == "" {
		return paraXML
	}
	if idx := strings.LastIndex(paraXML, "</w:p>"); idx >= 0 {
		return paraXML[:idx] + ends + paraXML[idx:]
	}
	return paraXML
}

func firstValidIndex(limit int, values ...int) int {
	best := limit
	for _, v := range values {
		if v >= 0 && v < best {
			best = v
		}
	}
	return best
}

func appendUniqueList(dst []string, items ...string) []string {
	for _, item := range items {
		dst = appendUniqueStr(dst, item)
	}
	return dst
}

func orderMissingFields(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	has := map[string]bool{}
	for _, r := range raw {
		has[r] = true
	}
	var ordered []string
	for _, spec := range CanonicalFieldDisplayOrder {
		if has[spec.Label] {
			ordered = append(ordered, spec.Label)
			delete(has, spec.Label)
		}
	}
	for _, r := range raw {
		if has[r] {
			ordered = append(ordered, r)
			delete(has, r)
		}
	}
	return ordered
}
