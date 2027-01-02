package templateapply

import (
	"context"
	"fmt"
	"html"
	"os"
	pathpkg "path"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// StructuralNormReport 汇总分区双策略（封面克隆填槽 + 正文受控结构整形）的执行结果与保留项告警。
type StructuralNormReport struct {
	CoverGrafted             bool
	CoverFieldsFilled        map[string]string
	RemovedRedundantTitle    bool
	SplitInlineAbstractCN    bool
	SplitInlineAbstractEN    bool
	NormalizedKeywords       int
	RemovedWildBlanks        int
	MergedContinuationTables int
	AlignedHeadingTexts      int
	AlignedCaptionsAndRefs   int
	CenteredFigureCanvases   int
	Warnings                 []roleclassify.SkeletonWarning
}

var (
	normLeadingAbsCNPat     = regexp.MustCompile(`^摘\s*要\s*[：:]\s*`)
	normLeadingAbsENPat     = regexp.MustCompile(`(?i)^abstract\s*[：:]\s*`)
	normLeadingKwCNPat      = regexp.MustCompile(`^(?:关键词|关键字)\s*[：:]\s*`)
	normLeadingKwENPat      = regexp.MustCompile(`(?i)^key\s*words?\s*[：:]\s*`)
	normHeadingNumSpacePat  = regexp.MustCompile(`^(\d+(?:\.\d+){0,3})[\s　]*([^\d.\s].*)$`)
	normChineseChPat        = regexp.MustCompile(`^(第\s*[0-9一二三四五六七八九十百]+\s*章)[\s　]*(.*)$`)
	normRefNumMultiSpacePat = regexp.MustCompile(`^(\[\d+\])\s{2,}(.+)$`)
	normRelTagPattern       = regexp.MustCompile(`<Relationship\b([^>]*)/>`)
	normEmbedAttrPattern    = regexp.MustCompile(`\b(r:(?:embed|id))="([^"]+)"`)
	normMediaTargetPat      = regexp.MustCompile(`"media/([^"]+)"`)
)

// NormalizeDocumentStructureToTemplate 以“人工逐段修改”精度执行分区双策略：
//  1. 封面与声明区：克隆目标模板选定范本（理工/文科）的封面与声明原件骨架（含校徽图标与表格结构），
//     精准填入学生论文的题目/学院/专业/姓名/学号/导师/日期（模板缺失“职称”则留空告警）；
//  2. 正文前中后区：移除摘要前冗余大标题、拆分“摘要：/Abstract:”连写段、规范双样式关键词、清理野生回车空行、
//     合并手工“表X + 续表X”为原生跨页表、对齐标题与题注编号空格及去除标题末尾多余冒号；
//     严格保留正文 Run 内上标、斜体、公式与自绘组合图画布。
func NormalizeDocumentStructureToTemplate(
	ctx context.Context,
	srcPath string,
	templatePath string,
	dstPath string,
	profile *templateprofile.Profile,
	preferredSample string,
) (*StructuralNormReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	skeleton, err := roleclassify.AnalyzeDocumentSkeleton(srcPath, profile)
	if err != nil {
		return nil, err
	}
	report := &StructuralNormReport{
		CoverFieldsFilled: map[string]string{},
		Warnings:          append([]roleclassify.SkeletonWarning(nil), skeleton.Warnings...),
	}

	rawSrc, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	if srcPath != dstPath {
		if err := os.WriteFile(dstPath, rawSrc, 0o644); err != nil {
			return nil, err
		}
	}

	dstPkg, err := ooxmlpkg.Open(dstPath)
	if err != nil {
		return nil, err
	}
	docBytes, ok := dstPkg.Get(documentTarget)
	if !ok {
		return nil, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := string(docBytes)

	allSpans, err := roleclassify.ExtractBodyChildSpans(docXML)
	if err != nil {
		return nil, err
	}
	bodyOpenIdx := strings.Index(docXML, "<w:body")
	if bodyOpenIdx < 0 {
		return nil, fmt.Errorf("missing <w:body> in %s", documentTarget)
	}
	bodyOpenEnd := strings.Index(docXML[bodyOpenIdx:], ">")
	bodyCloseIdx := strings.LastIndex(docXML, "</w:body>")
	if bodyOpenEnd < 0 || bodyCloseIdx < 0 {
		return nil, fmt.Errorf("malformed <w:body> in %s", documentTarget)
	}
	docPrefix := docXML[:bodyOpenIdx+bodyOpenEnd+1]
	docSuffix := docXML[bodyCloseIdx:]

	var finalSectPr string
	var contentSpans []roleclassify.BodyChildSpan
	for _, sp := range allSpans {
		if sp.LocalName == "sectPr" {
			finalSectPr = sp.RawXML
		} else if sp.LocalName == "p" || sp.LocalName == "tbl" || sp.LocalName == "sdt" {
			contentSpans = append(contentSpans, sp)
		}
	}

	// 建立索引查表
	contByMain := map[int]roleclassify.ContinuationTableGroup{}
	contDrop := map[int]bool{}
	for _, grp := range skeleton.ContinuationTables {
		contByMain[grp.MainTableIndex] = grp
		contDrop[grp.ContinueCapIndex] = true
		contDrop[grp.ContinueTblIndex] = true
	}

	coverRangeEnd := 0
	var graftedCoverBlocks []string
	if templatePath != "" {
		grafted, filled, okGraft, graftErr := buildGraftedCoverBlocks(templatePath, dstPkg, skeleton.Cover, profile, preferredSample)
		if graftErr != nil {
			return nil, graftErr
		}
		if okGraft && len(grafted) > 0 {
			for i, n := range skeleton.Nodes {
				if n.Role == "cover_region" || n.Role == "declaration_region" {
					coverRangeEnd = i + 1
				} else {
					break
				}
			}
			graftedCoverBlocks = grafted
			report.CoverGrafted = true
			report.CoverFieldsFilled = filled
		}
	}

	wantTwoCharSpaced := profile != nil && profile.RulePack.TwoCharTitleSpaced
	wantKwPrefixBold := profile != nil && (profile.RulePack.KeywordsPrefixBold ||
		profile.Styles["keywords_cn"].FontEastAsia == "黑体" ||
		profile.Styles["keywords_cn"].Bold)

	var outElems []string
	if report.CoverGrafted && coverRangeEnd > 0 {
		outElems = append(outElems, graftedCoverBlocks...)
	}

	startLoop := 0
	if report.CoverGrafted && coverRangeEnd > 0 {
		startLoop = coverRangeEnd
	}
	contentIdx := 0
	for _, sp := range allSpans {
		if sp.LocalName == "sectPr" {
			continue
		}
		if sp.LocalName != "p" && sp.LocalName != "tbl" && sp.LocalName != "sdt" {
			// 封面嫁接区间外的顶层标记（如 <w:bookmarkEnd>）必须按原位保留，防止破坏书签配对
			if contentIdx >= startLoop {
				outElems = append(outElems, sp.RawXML)
			}
			continue
		}
		i := contentIdx
		contentIdx++
		if i < startLoop {
			continue
		}
		if i >= len(skeleton.Nodes) {
			outElems = append(outElems, sp.RawXML)
			continue
		}
		n := skeleton.Nodes[i]
		raw := sp.RawXML

		if contDrop[i] {
			continue
		}

		switch n.Role {
		case "redundant_abstract_doc_title":
			report.RemovedRedundantTitle = true
			continue

		case "wild_blank":
			// 丢弃正文内多余野生空回车；若原段携带媒体/对象/公式/分节载体则原样保留，严禁吞掉 Visio/OLE 等无文本节点
			if strings.Contains(raw, "<w:object") || strings.Contains(raw, "<w:drawing") || strings.Contains(raw, "<w:pict") || strings.Contains(raw, "<m:oMath") || strings.Contains(raw, "<w:sectPr") {
				outElems = append(outElems, raw)
				continue
			}
			report.RemovedWildBlanks++
			continue

		case "inline_abstract_cn":
			absTitle := "摘  要"
			if profile != nil && !profile.RulePack.TwoCharTitleSpaced && !wantTwoCharSpaced {
				absTitle = "摘要"
			}
			outElems = append(outElems, buildCleanTitleParagraph(absTitle))
			outElems = append(outElems, stripPrefixFromFirstRun(raw, normLeadingAbsCNPat))
			report.SplitInlineAbstractCN = true
			continue

		case "inline_abstract_en":
			outElems = append(outElems, buildCleanTitleParagraph("ABSTRACT"))
			outElems = append(outElems, stripPrefixFromFirstRun(raw, normLeadingAbsENPat))
			report.SplitInlineAbstractEN = true
			continue

		case "keywords_cn":
			outElems = append(outElems, buildFormattedKeywordsCNParagraph(raw, n.Text, wantKwPrefixBold))
			report.NormalizedKeywords++
			continue

		case "keywords_en":
			outElems = append(outElems, buildFormattedKeywordsENParagraph(raw, n.Text))
			report.NormalizedKeywords++
			continue

		case "split_continuation_table":
			if grp, isMain := contByMain[i]; isMain && grp.ContinueTblIndex < len(contentSpans) {
				merged := mergeMainAndContinuationTables(raw, contentSpans[grp.ContinueTblIndex].RawXML)
				outElems = append(outElems, merged)
				report.MergedContinuationTables++
				continue
			}

		case "figure_canvas":
			centered := centerFigureCanvasParagraphOnly(raw, false)
			if centered != raw {
				report.CenteredFigureCanvases++
			}
			outElems = append(outElems, centered)
			continue

		case "heading_1", "heading_2", "heading_3", "heading_4":
			fixed := normalizeHeadingSurfaceText(raw, n.Level)
			if fixed != raw {
				report.AlignedHeadingTexts++
			}
			outElems = append(outElems, fixed)
			continue

		case "references":
			fixed := normalizeReferenceSpacing(raw)
			outElems = append(outElems, fixed)
			continue

		case "abstract_cn":
			if wantTwoCharSpaced {
				raw = replaceParagraphVisibleTextKeepProps(raw, "摘  要")
			}
			outElems = append(outElems, raw)
			continue

		case "toc_title":
			if wantTwoCharSpaced {
				raw = replaceParagraphVisibleTextKeepProps(raw, "目  录")
			}
			outElems = append(outElems, raw)
			continue

		case "acknowledgements_title":
			if wantTwoCharSpaced {
				raw = replaceParagraphVisibleTextKeepProps(raw, "致  谢")
			}
			outElems = append(outElems, raw)
			continue
		}

		outElems = append(outElems, raw)
	}

	rebuiltDoc := docPrefix + strings.Join(outElems, "") + finalSectPr + docSuffix
	rebuiltDoc = ensureDocXMLStandardNamespaces(rebuiltDoc)
	if err := dstPkg.Set(documentTarget, []byte(rebuiltDoc)); err != nil {
		return nil, err
	}
	if report.CoverGrafted {
		pruneUnusedDocumentMedia(dstPkg)
	}
	if err := dstPkg.Write(dstPath); err != nil {
		return nil, err
	}
	_, _ = ooxmlpkg.RepairPropertyOrder(dstPath)
	return report, nil
}

func buildGraftedCoverBlocks(
	templatePath string,
	dstPkg *ooxmlpkg.DocxPackage,
	cover roleclassify.CoverMetadata,
	profile *templateprofile.Profile,
	preferredSample string,
) ([]string, map[string]string, bool, error) {
	tplPkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return nil, nil, false, nil
	}
	docBytes, ok := tplPkg.Get("word/document.xml")
	if !ok {
		return nil, nil, false, nil
	}
	tplDocXML := string(docBytes)
	tplSpans, err := roleclassify.ExtractBodyChildSpans(tplDocXML)
	if err != nil {
		return nil, nil, false, nil
	}
	// 仅保留 p 和 tbl 顶层元素（跳过模板正文中可能游离的 top-level bookmarkStart 等）
	var elems []roleclassify.BodyChildSpan
	for _, sp := range tplSpans {
		if sp.LocalName == "p" || sp.LocalName == "tbl" {
			elems = append(elems, sp)
		}
	}

	start, end := findExemplarCoverBounds(elems, preferredSample)
	if start < 0 || end <= start {
		return nil, nil, false, nil
	}

	// 验证该区间是否真含模板封面/声明特征（防止非标准模板误替换）
	hasCoverTable := false
	for i := start; i < end; i++ {
		if elems[i].LocalName == "tbl" {
			t := skelTextQuick(elems[i].RawXML)
			if strings.Contains(t, "题目") || strings.Contains(t, "课题名称") || strings.Contains(t, "学院") || strings.Contains(t, "学号") || strings.Contains(t, "指导教师") {
				hasCoverTable = true
				break
			}
		}
	}
	if !hasCoverTable {
		return nil, nil, false, nil
	}

	tplRelsRaw, _ := tplPkg.Get("word/_rels/document.xml.rels")
	relTargetByID := parseRelationshipTargets(string(tplRelsRaw))
	ridRemap := map[string]string{}

	filled := map[string]string{}
	var blocks []string
	trailingBlanks := 0
	for i := start; i < end; i++ {
		raw := elems[i].RawXML
		if i == start {
			txt := strings.Join(strings.Fields(skelTextQuick(raw)), "")
			if strings.Contains(txt, "理工类") || strings.Contains(txt, "文科类") || strings.Contains(txt, "范本") {
				continue
			}
		}
		cleaned, strippedCallouts := templateprofile.StripInstructionCalloutsFromXML(raw)
		if elems[i].LocalName == "p" {
			hasMedia := strings.Contains(cleaned, "<w:drawing") || strings.Contains(cleaned, "<w:pict")
			hasSectPr := strings.Contains(cleaned, "<w:sectPr")
			plain := strings.TrimSpace(paragraphPlainText(cleaned))

			// 若原本只是承接批注框的空段落，剥离后即弃掉
			if strippedCallouts > 0 && plain == "" && !hasMedia && !hasSectPr {
				continue
			}
			// 剥离尾部残留过度空行（保留 sectPr 本身），避免在声明页后多出一张空白页
			if plain == "" && !hasMedia && !hasSectPr {
				trailingBlanks++
				if trailingBlanks > 4 {
					continue
				}
			} else if !hasSectPr {
				trailingBlanks = 0
			}

			// 处理分节符：清除原模板封面/声明尾节的页眉页脚引用，仅保留干净页边距与 nextPage
			if hasSectPr {
				cleaned = stripHeaderFooterAndNumFromSectPr(cleaned, profile)
			}
			// 填入封面日期
			if plain != "" && regexp.MustCompile(`20\d{2}\s*年`).MatchString(plain) && cover.DateText != "" {
				cleaned = replaceParagraphVisibleTextKeepProps(cleaned, cover.DateText)
				filled["日期"] = cover.DateText
			}
		} else if elems[i].LocalName == "tbl" {
			cleaned = fillTemplateCoverTable(cleaned, cover, filled)
		}

		cleaned = migrateCoverMediaRelationships(cleaned, tplPkg, dstPkg, relTargetByID, ridRemap)
		blocks = append(blocks, cleaned)
	}

	// 确保封面+声明块末尾必以 nextPage 分节符收束，与后续摘要节隔离无页眉页码
	if len(blocks) > 0 && !strings.Contains(blocks[len(blocks)-1], "<w:sectPr") {
		blocks = append(blocks, cleanCoverEndSectPrParagraph(profile))
	}
	return blocks, filled, len(blocks) > 0, nil
}

func findExemplarCoverBounds(elems []roleclassify.BodyChildSpan, preferredSample string) (int, int) {
	sciBanner, artsBanner := -1, -1
	for i, el := range elems {
		if el.LocalName != "p" {
			continue
		}
		txt := strings.Join(strings.Fields(skelTextQuick(el.RawXML)), "")
		if sciBanner < 0 && strings.Contains(txt, "理工类") && (strings.Contains(txt, "范本") || strings.Contains(txt, "模板")) {
			sciBanner = i
		}
		if artsBanner < 0 && strings.Contains(txt, "文科类") && (strings.Contains(txt, "范本") || strings.Contains(txt, "模板")) {
			artsBanner = i
		}
	}
	start := 0
	limit := len(elems)
	if preferredSample == templateprofile.SampleArts && artsBanner >= 0 {
		start = artsBanner + 1
	} else if sciBanner >= 0 {
		start = sciBanner + 1
		if artsBanner > sciBanner {
			limit = artsBanner
		}
	}
	end := limit
	for i := start; i < limit; i++ {
		if elems[i].LocalName != "p" {
			continue
		}
		host, _ := templateprofile.ExtractParagraphHostAndCallouts(elems[i].RawXML)
		compact := strings.Join(strings.Fields(host), "")
		if compact == "摘要" || compact == "中文摘要" || compact == "目录" || compact == "目次" || strings.EqualFold(compact, "abstract") {
			end = i
			break
		}
	}
	return start, end
}

func fillTemplateCoverTable(tableXML string, cover roleclassify.CoverMetadata, filled map[string]string) string {
	// 从表内找一个标准字号/字体样式（三号宋体居中）供空单元格复用
	fallbackRPr := `<w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="32"/><w:szCs w:val="32"/></w:rPr>`
	if m := regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>`).FindString(tableXML); m != "" && strings.Contains(m, "宋体") {
		fallbackRPr = m
	}

	titleLines := cover.TitleLines
	if len(titleLines) == 0 && cover.FullTitle != "" {
		titleLines = []string{cover.FullTitle}
	}
	if len(titleLines) == 1 && len([]rune(titleLines[0])) > 16 {
		r := []rune(titleLines[0])
		mid := len(r) / 2
		titleLines = []string{string(r[:mid]), string(r[mid:])}
	}

	rowIdx := -1
	expectingSecondTitleRow := false
	return tblRowPattern.ReplaceAllStringFunc(tableXML, func(row string) string {
		rowIdx++
		cells := tblCellPattern.FindAllString(row, -1)
		if len(cells) < 2 {
			expectingSecondTitleRow = false
			return row
		}
		lbl := strings.Join(strings.Fields(skelTextQuick(cells[0])), "")
		valIdx := 1
		if expectingSecondTitleRow && lbl == "" {
			expectingSecondTitleRow = false
			if len(titleLines) >= 2 {
				cells[valIdx] = fillCoverTableCell(cells[valIdx], titleLines[1], fallbackRPr, false)
				filled["课题名称2"] = titleLines[1]
			} else {
				// 模板要求“若名称只有一行，第二行横线取消”
				cells[valIdx] = fillCoverTableCell(cells[valIdx], "", fallbackRPr, true)
			}
			return rebuildTableRowWithCells(row, cells)
		}
		expectingSecondTitleRow = false

		switch {
		case strings.Contains(lbl, "课题名称") || strings.Contains(lbl, "题目"):
			expectingSecondTitleRow = true
			line1 := ""
			if len(titleLines) >= 1 {
				line1 = titleLines[0]
			}
			cells[valIdx] = fillCoverTableCell(cells[valIdx], line1, fallbackRPr, false)
			filled["课题名称1"] = line1
		case strings.Contains(lbl, "学院"):
			cells[valIdx] = fillCoverTableCell(cells[valIdx], cover.College, fallbackRPr, false)
			filled["学院"] = cover.College
		case strings.Contains(lbl, "专业"):
			cells[valIdx] = fillCoverTableCell(cells[valIdx], cover.Major, fallbackRPr, false)
			filled["专业"] = cover.Major
		case strings.Contains(lbl, "学生姓名") || lbl == "姓名":
			cells[valIdx] = fillCoverTableCell(cells[valIdx], cover.StudentName, fallbackRPr, false)
			filled["学生姓名"] = cover.StudentName
		case strings.Contains(lbl, "学号"):
			cells[valIdx] = fillCoverTableCell(cells[valIdx], cover.StudentID, fallbackRPr, false)
			filled["学号"] = cover.StudentID
		case strings.Contains(lbl, "指导教师") || lbl == "导师":
			cells[valIdx] = fillCoverTableCell(cells[valIdx], cover.Advisor, fallbackRPr, false)
			filled["指导教师"] = cover.Advisor
		case strings.Contains(lbl, "职称"):
			cells[valIdx] = fillCoverTableCell(cells[valIdx], cover.AdvisorTitle, fallbackRPr, false)
			filled["职称"] = cover.AdvisorTitle
		}
		return rebuildTableRowWithCells(row, cells)
	})
}

func fillCoverTableCell(cellXML, text, fallbackRPr string, clearBottomBorder bool) string {
	updated := cellXML
	if clearBottomBorder {
		updated = regexp.MustCompile(`<w:bottom\b[^>]*/>`).ReplaceAllString(updated, `<w:bottom w:val="nil"/>`)
	}
	closeTcIdx := strings.LastIndex(updated, "</w:tc>")
	if closeTcIdx < 0 {
		return updated
	}
	insertStart := -1
	if tcPrLoc := tblCellPropsPattern.FindStringIndex(updated); tcPrLoc != nil {
		insertStart = tcPrLoc[1]
	} else if openEnd := strings.Index(updated, ">"); openEnd >= 0 {
		insertStart = openEnd + 1
	}
	if insertStart < 0 || insertStart > closeTcIdx {
		return updated
	}
	innerExisting := updated[insertStart:closeTcIdx]
	pPr := `<w:pPr><w:jc w:val="center"/></w:pPr>`
	// 若单元格已有非嵌套 <w:pPr>，仅提取最外层第一组 <w:pPr> 属性
	if outerPStart := strings.Index(innerExisting, "<w:p"); outerPStart >= 0 {
		if pPrLoc := paragraphPropertiesPattern.FindStringIndex(innerExisting[outerPStart:]); pPrLoc != nil {
			cand := innerExisting[outerPStart+pPrLoc[0] : outerPStart+pPrLoc[1]]
			if !strings.Contains(cand, "<w:txbxContent") {
				inner := elementInnerBody(cand, "w:pPr")
				inner = regexp.MustCompile(`<w:jc\b[^>]*/>`).ReplaceAllString(inner, "")
				pPr = `<w:pPr>` + inner + `<w:jc w:val="center"/></w:pPr>`
			}
		}
	}
	rPr := fallbackRPr
	if m := regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>`).FindString(innerExisting); m != "" && strings.Contains(m, "宋体") && !strings.Contains(m, "<w:txbxContent") {
		rPr = m
	}
	newPara := `<w:p>` + pPr
	if text != "" {
		newPara += `<w:r>` + rPr + `<w:t xml:space="preserve">` + html.EscapeString(text) + `</w:t></w:r>`
	}
	newPara += `</w:p>`
	return updated[:insertStart] + newPara + updated[closeTcIdx:]
}

func rebuildTableRowWithCells(rowXML string, cells []string) string {
	idx := 0
	return tblCellPattern.ReplaceAllStringFunc(rowXML, func(orig string) string {
		if idx < len(cells) {
			rep := cells[idx]
			idx++
			return rep
		}
		return orig
	})
}

func migrateCoverMediaRelationships(
	xmlFrag string,
	tplPkg *ooxmlpkg.DocxPackage,
	dstPkg *ooxmlpkg.DocxPackage,
	tplRelTargets map[string]string,
	ridRemap map[string]string,
) string {
	return normEmbedAttrPattern.ReplaceAllStringFunc(xmlFrag, func(attr string) string {
		m := normEmbedAttrPattern.FindStringSubmatch(attr)
		if len(m) != 3 {
			return attr
		}
		attrName, oldID := m[1], m[2]
		target, exists := tplRelTargets[oldID]
		if !exists || (!strings.HasPrefix(target, "media/") && !strings.HasPrefix(target, "/word/media/")) {
			return attr
		}
		if mapped, already := ridRemap[oldID]; already {
			return attrName + `="` + mapped + `"`
		}
		cleanRel := strings.TrimPrefix(strings.TrimPrefix(target, "/"), "word/")
		mediaBytes, ok := tplPkg.Get("word/" + cleanRel)
		if !ok {
			return attr
		}
		ext := pathpkg.Ext(cleanRel)
		if ext == "" {
			ext = ".png"
		}
		newTarget := nextUniqueCoverMediaTarget(dstPkg, ext)
		_ = dstPkg.Set("word/"+newTarget, mediaBytes)
		ensureMediaContentTypeExtension(dstPkg, strings.TrimPrefix(ext, "."))
		newRID := registerDocumentImageRel(dstPkg, newTarget)
		ridRemap[oldID] = newRID
		return attrName + `="` + newRID + `"`
	})
}

func parseRelationshipTargets(relsXML string) map[string]string {
	out := map[string]string{}
	idPat := regexp.MustCompile(`\bId="([^"]+)"`)
	tgtPat := regexp.MustCompile(`\bTarget="([^"]+)"`)
	for _, tag := range normRelTagPattern.FindAllString(relsXML, -1) {
		im := idPat.FindStringSubmatch(tag)
		tm := tgtPat.FindStringSubmatch(tag)
		if len(im) == 2 && len(tm) == 2 {
			out[im[1]] = tm[1]
		}
	}
	return out
}

func nextUniqueCoverMediaTarget(pkg *ooxmlpkg.DocxPackage, ext string) string {
	used := map[string]bool{}
	for _, name := range pkg.Names() {
		used[strings.ToLower(name)] = true
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("media/tpl_cover_%d%s", i, ext)
		if !used[strings.ToLower("word/"+cand)] {
			return cand
		}
	}
}

func ensureMediaContentTypeExtension(pkg *ooxmlpkg.DocxPackage, ext string) {
	raw, ok := pkg.Get("[Content_Types].xml")
	if !ok {
		return
	}
	s := string(raw)
	if strings.Contains(strings.ToLower(s), `extension="`+strings.ToLower(ext)+`"`) {
		return
	}
	ct := "image/" + strings.ToLower(ext)
	if strings.ToLower(ext) == "jpg" {
		ct = "image/jpeg"
	} else if strings.ToLower(ext) == "wmf" {
		ct = "image/x-wmf"
	}
	def := fmt.Sprintf(`<Default Extension="%s" ContentType="%s"/>`, ext, ct)
	s = strings.Replace(s, "</Types>", def+"</Types>", 1)
	_ = pkg.Set("[Content_Types].xml", []byte(s))
}

func registerDocumentImageRel(pkg *ooxmlpkg.DocxPackage, target string) string {
	raw, _ := pkg.Get("word/_rels/document.xml.rels")
	s := string(raw)
	if strings.TrimSpace(s) == "" {
		s = `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"></Relationships>`
	}
	for i := 1; ; i++ {
		rid := fmt.Sprintf("rIdCover%d", i)
		if !strings.Contains(s, `Id="`+rid+`"`) {
			entry := fmt.Sprintf(`<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="%s"/>`, rid, target)
			s = strings.Replace(s, "</Relationships>", entry+"</Relationships>", 1)
			_ = pkg.Set("word/_rels/document.xml.rels", []byte(s))
			return rid
		}
	}
}

func pruneUnusedDocumentMedia(pkg *ooxmlpkg.DocxPackage) {
	docRaw, ok := pkg.Get(documentTarget)
	if !ok {
		return
	}
	relsRaw, ok := pkg.Get("word/_rels/document.xml.rels")
	if !ok {
		return
	}
	docStr := string(docRaw)
	var extra strings.Builder
	extra.WriteString(docStr)
	for _, n := range pkg.Names() {
		if (strings.HasPrefix(n, "word/header") || strings.HasPrefix(n, "word/footer")) && strings.HasSuffix(n, ".xml") {
			if b, has := pkg.Get(n); has {
				extra.Write(b)
			}
		}
	}
	allRef := extra.String()
	relsStr := string(relsRaw)
	idPat := regexp.MustCompile(`\bId="([^"]+)"`)
	tgtPat := regexp.MustCompile(`\bTarget="([^"]+)"`)
	typePat := regexp.MustCompile(`\bType="([^"]+)"`)

	referencedMedia := map[string]bool{}
	var removedIDs []string
	relsOut := normRelTagPattern.ReplaceAllStringFunc(relsStr, func(tag string) string {
		tm := typePat.FindStringSubmatch(tag)
		im := idPat.FindStringSubmatch(tag)
		tg := tgtPat.FindStringSubmatch(tag)
		if len(tm) == 2 && strings.HasSuffix(tm[1], "/image") && len(im) == 2 && len(tg) == 2 {
			mediaPart := "word/" + strings.TrimPrefix(strings.TrimPrefix(tg[1], "/"), "word/")
			if !strings.Contains(allRef, `"`+im[1]+`"`) {
				removedIDs = append(removedIDs, mediaPart)
				return ""
			}
			referencedMedia[mediaPart] = true
		}
		return tag
	})
	if len(removedIDs) > 0 {
		_ = pkg.Set("word/_rels/document.xml.rels", []byte(relsOut))
		for _, m := range removedIDs {
			if !referencedMedia[m] {
				pkg.Delete(m)
			}
		}
	}
}

func stripHeaderFooterAndNumFromSectPr(paraXML string, profile *templateprofile.Profile) string {
	loc := docSectPrPattern.FindStringIndex(paraXML)
	if loc == nil {
		return paraXML
	}
	return paraXML[:loc[0]] + buildCleanCoverSectPr(profile) + paraXML[loc[1]:]
}

func cleanCoverEndSectPrParagraph(profile *templateprofile.Profile) string {
	return `<w:p><w:pPr>` + buildCleanCoverSectPr(profile) + `</w:pPr></w:p>`
}

func buildCleanCoverSectPr(profile *templateprofile.Profile) string {
	w, h, top, right, bottom, left, hdr, ftr := "11906", "16838", "1418", "1418", "1418", "1418", "907", "1191"
	if profile != nil {
		ps := profile.PageSetup
		if ps.PageWidthTwips != "" {
			w = ps.PageWidthTwips
		}
		if ps.PageHeightTwips != "" {
			h = ps.PageHeightTwips
		}
		if ps.MarginTopTwips != "" {
			top = ps.MarginTopTwips
		}
		if ps.MarginRightTwips != "" {
			right = ps.MarginRightTwips
		}
		if ps.MarginBottomTwips != "" {
			bottom = ps.MarginBottomTwips
		}
		if ps.MarginLeftTwips != "" {
			left = ps.MarginLeftTwips
		}
		if ps.HeaderMarginTwips != "" {
			hdr = ps.HeaderMarginTwips
		}
		if ps.FooterMarginTwips != "" {
			ftr = ps.FooterMarginTwips
		}
	}
	return fmt.Sprintf(`<w:sectPr><w:type w:val="nextPage"/><w:pgSz w:w="%s" w:h="%s"/><w:pgMar w:top="%s" w:right="%s" w:bottom="%s" w:left="%s" w:header="%s" w:footer="%s" w:gutter="0"/></w:sectPr>`,
		w, h, top, right, bottom, left, hdr, ftr)
}

func buildCleanTitleParagraph(text string) string {
	return `<w:p><w:r><w:t xml:space="preserve">` + html.EscapeString(text) + `</w:t></w:r></w:p>`
}

func stripPrefixFromFirstRun(paraXML string, prefixPat *regexp.Regexp) string {
	pPr := paragraphPropertiesPattern.FindString(paraXML)
	var runs []string
	prefixStripped := false
	for _, run := range runPattern.FindAllString(paraXML, -1) {
		if prefixStripped {
			runs = append(runs, run)
			continue
		}
		tLoc := alignSimpleTextTagPattern.FindStringSubmatchIndex(run)
		if tLoc == nil {
			runs = append(runs, run)
			continue
		}
		txt := html.UnescapeString(run[tLoc[2]:tLoc[3]])
		trimmed := prefixPat.ReplaceAllString(txt, "")
		if trimmed != txt {
			prefixStripped = true
			if trimmed == "" {
				continue
			}
			// 清除第一块正文可能自带的标签加粗
			cleanRun := regexp.MustCompile(`<w:b(?:\b[^>]*/|/>)`).ReplaceAllString(run, "")
			tLoc2 := alignSimpleTextTagPattern.FindStringSubmatchIndex(cleanRun)
			cleanRun = cleanRun[:tLoc2[0]] + `<w:t xml:space="preserve">` + html.EscapeString(trimmed) + `</w:t>` + cleanRun[tLoc2[1]:]
			runs = append(runs, cleanRun)
			continue
		}
		runs = append(runs, run)
	}
	return `<w:p>` + pPr + strings.Join(runs, "") + `</w:p>`
}

func buildFormattedKeywordsCNParagraph(paraXML, plainText string, prefixBoldOrHeiti bool) string {
	body := strings.TrimSpace(normLeadingKwCNPat.ReplaceAllString(strings.TrimSpace(plainText), ""))
	rawTerms := regexp.MustCompile(`[；;，,]+`).Split(body, -1)
	var terms []string
	for _, t := range rawTerms {
		t = strings.TrimSpace(strings.TrimRight(t, "。.；;"))
		if t != "" {
			terms = append(terms, t)
		}
	}
	joined := strings.Join(terms, "；")
	pPr := `<w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="0" w:firstLine="0"/><w:jc w:val="left"/></w:pPr>`
	prefixFont := `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="黑体"/>`
	if !prefixBoldOrHeiti {
		prefixFont = `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/>`
	}
	prefixRun := `<w:r><w:rPr>` + prefixFont + `<w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>关键词：</w:t></w:r>`
	bodyRun := `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>` + html.EscapeString(joined) + `</w:t></w:r>`
	return `<w:p>` + pPr + prefixRun + bodyRun + `</w:p>`
}

func buildFormattedKeywordsENParagraph(paraXML, plainText string) string {
	body := strings.TrimSpace(normLeadingKwENPat.ReplaceAllString(strings.TrimSpace(plainText), ""))
	rawTerms := regexp.MustCompile(`[;；]+`).Split(body, -1)
	var terms []string
	for _, t := range rawTerms {
		t = strings.TrimSpace(strings.TrimRight(t, ".;；。"))
		if t != "" {
			terms = append(terms, t)
		}
	}
	joined := strings.Join(terms, "; ")
	pPr := `<w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="0" w:firstLine="0"/><w:jc w:val="left"/></w:pPr>`
	prefixRun := `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:b/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t xml:space="preserve">Keywords: </w:t></w:r>`
	bodyRun := `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>` + html.EscapeString(joined) + `</w:t></w:r>`
	return `<w:p>` + pPr + prefixRun + bodyRun + `</w:p>`
}

var (
	mergeTableBottomBorderPattern = regexp.MustCompile(`<w:bottom\b[^>]*/>`)
	mergeTableTopBorderPattern    = regexp.MustCompile(`<w:top\b[^>]*/>`)
)

func stripRowCellBottomBorders(rowXML string) string {
	return tblCellPattern.ReplaceAllStringFunc(rowXML, func(cell string) string {
		return tblCellBordersPattern.ReplaceAllStringFunc(cell, func(bdrs string) string {
			return mergeTableBottomBorderPattern.ReplaceAllString(bdrs, "")
		})
	})
}

func stripRowCellTopBorders(rowXML string) string {
	return tblCellPattern.ReplaceAllStringFunc(rowXML, func(cell string) string {
		return tblCellBordersPattern.ReplaceAllStringFunc(cell, func(bdrs string) string {
			return mergeTableTopBorderPattern.ReplaceAllString(bdrs, "")
		})
	})
}

func mergeMainAndContinuationTables(mainTbl, subTbl string) string {
	subRows := tblRowPattern.FindAllString(subTbl, -1)
	if len(subRows) <= 1 {
		return mainTbl
	}
	cleanedMain := mainTbl
	if mainRowLocs := tblRowPattern.FindAllStringIndex(cleanedMain, -1); len(mainRowLocs) > 0 {
		last := mainRowLocs[len(mainRowLocs)-1]
		// 合并后原主表末行转为中间数据行，清除其原封底底边框，避免表内残留横线
		cleanedMain = cleanedMain[:last[0]] + stripRowCellBottomBorders(cleanedMain[last[0]:last[1]]) + cleanedMain[last[1]:]
	}
	// 合并后原续表首个数据行紧接主表末行，清除其原表头下顶边框，避免表内残留横线
	dataRows := append([]string(nil), subRows[1:]...)
	dataRows[0] = stripRowCellTopBorders(dataRows[0])
	closeIdx := strings.LastIndex(cleanedMain, "</w:tbl>")
	if closeIdx < 0 {
		return mainTbl
	}
	merged := cleanedMain[:closeIdx] + strings.Join(dataRows, "") + cleanedMain[closeIdx:]
	// 注入首行 tblHeader 与全行 cantSplit
	rowIdx := 0
	return tblRowPattern.ReplaceAllStringFunc(merged, func(r string) string {
		res := ensureRowProperties(r, rowIdx == 0, true)
		rowIdx++
		return res
	})
}

func centerFigureCanvasParagraphOnly(paraXML string, isCoverLogo bool) string {
	// 仅修改最外层 <w:p> 的直接 <w:pPr>，100% 不碰 <mc:AlternateContent>/<w:drawing> 内部
	openEnd := strings.Index(paraXML, ">")
	if openEnd < 0 {
		return paraXML
	}
	rest := paraXML[openEnd+1:]
	spacingXML := `<w:spacing w:beforeLines="0" w:before="0" w:afterLines="0" w:after="0" w:line="240" w:lineRule="auto"/>`
	keepXML := ""
	if !isCoverLogo {
		spacingXML = `<w:spacing w:beforeLines="100" w:afterLines="100" w:line="240" w:lineRule="auto"/>`
		keepXML = `<w:keepLines/>`
	}
	if strings.HasPrefix(rest, "<w:pPr") {
		if endPPr := strings.Index(rest, "</w:pPr>"); endPPr >= 0 {
			inner := rest[strings.Index(rest, ">")+1 : endPPr]
			inner = regexp.MustCompile(`<w:jc\b[^>]*/>`).ReplaceAllString(inner, "")
			inner = regexp.MustCompile(`<w:ind\b[^>]*/>`).ReplaceAllString(inner, "")
			inner = regexp.MustCompile(`<w:spacing\b[^>]*/>`).ReplaceAllString(inner, "")
			inner = regexp.MustCompile(`<w:keepLines\b[^>]*/>`).ReplaceAllString(inner, "")
			newPPr := `<w:pPr>` + keepXML + inner + spacingXML + `<w:ind w:firstLine="0" w:firstLineChars="0" w:left="0" w:leftChars="0"/><w:jc w:val="center"/></w:pPr>`
			return paraXML[:openEnd+1] + newPPr + rest[endPPr+len("</w:pPr>"):]
		}
	}
	return paraXML[:openEnd+1] + `<w:pPr>` + keepXML + spacingXML + `<w:ind w:firstLine="0" w:firstLineChars="0" w:left="0" w:leftChars="0"/><w:jc w:val="center"/></w:pPr>` + rest
}

func normalizeHeadingSurfaceText(paraXML string, level int) string {
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	if plain == "" {
		return paraXML
	}
	target := plain
	// 1. 剥离标题末尾多余冒号（保留段中冒号如 “5.2 多因素分析的关键结论：核心影响因素的筛选与验证”）
	target = strings.TrimRight(target, ":：")
	target = strings.TrimSpace(target)
	// 2. 补齐数字序号与汉字间的单个空格
	if level >= 1 && level <= 4 {
		if m := normChineseChPat.FindStringSubmatch(target); len(m) == 3 {
			numPart := strings.Join(strings.Fields(m[1]), "")
			rest := strings.TrimSpace(m[2])
			if rest != "" {
				target = numPart + " " + rest
			}
		} else if m := normHeadingNumSpacePat.FindStringSubmatch(target); len(m) == 3 {
			target = m[1] + " " + strings.TrimSpace(m[2])
		}
	}
	if target == plain {
		return paraXML
	}
	return replaceParagraphVisibleTextKeepProps(paraXML, target)
}

func normalizeReferenceSpacing(paraXML string) string {
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	m := normRefNumMultiSpacePat.FindStringSubmatch(plain)
	if len(m) != 3 {
		return paraXML
	}
	target := m[1] + " " + strings.TrimSpace(m[2])
	return replaceParagraphVisibleTextKeepProps(paraXML, target)
}

func replaceParagraphVisibleTextKeepProps(paraXML, newText string) string {
	tMatches := alignSimpleTextTagPattern.FindAllStringSubmatchIndex(paraXML, -1)
	if len(tMatches) == 0 {
		return paraXML
	}
	// 将新文本写入第一个非空 <w:t>，清空其余 <w:t>（保留原有 Run、书签等 XML 结构）
	var out strings.Builder
	out.Grow(len(paraXML) + len(newText))
	cursor := 0
	wrote := false
	for _, m := range tMatches {
		out.WriteString(paraXML[cursor:m[0]])
		if !wrote {
			if strings.Contains(newText, "  ") || strings.HasPrefix(newText, " ") || strings.HasSuffix(newText, " ") {
				out.WriteString(`<w:t xml:space="preserve">` + html.EscapeString(newText) + `</w:t>`)
			} else {
				out.WriteString(`<w:t>` + html.EscapeString(newText) + `</w:t>`)
			}
			wrote = true
		} else {
			out.WriteString(`<w:t></w:t>`)
		}
		cursor = m[1]
	}
	out.WriteString(paraXML[cursor:])
	return out.String()
}

func ensureDocXMLStandardNamespaces(docXML string) string {
	openIdx := strings.Index(docXML, "<w:document")
	if openIdx < 0 {
		return docXML
	}
	endIdx := strings.Index(docXML[openIdx:], ">")
	if endIdx < 0 {
		return docXML
	}
	tag := docXML[openIdx : openIdx+endIdx]
	var extra strings.Builder
	for _, ns := range []struct{ key, decl string }{
		{"xmlns:wp=", ` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"`},
		{"xmlns:a=", ` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`},
		{"xmlns:pic=", ` xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"`},
		{"xmlns:v=", ` xmlns:v="urn:schemas-microsoft-com:vml"`},
		{"xmlns:r=", ` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`},
		{"xmlns:w14=", ` xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"`},
		{"xmlns:o=", ` xmlns:o="urn:schemas-microsoft-com:office:office"`},
		{"xmlns:w10=", ` xmlns:w10="urn:schemas-microsoft-com:office:word"`},
	} {
		if !strings.Contains(tag, ns.key) {
			extra.WriteString(ns.decl)
		}
	}
	if extra.Len() == 0 {
		return docXML
	}
	return docXML[:openIdx+endIdx] + extra.String() + docXML[openIdx+endIdx:]
}

func skelTextQuick(fragment string) string {
	var b strings.Builder
	for _, m := range alignSimpleTextTagPattern.FindAllStringSubmatch(fragment, -1) {
		if len(m) == 2 {
			b.WriteString(html.UnescapeString(m[1]))
		}
	}
	return b.String()
}

var coverBannerDisambiguateVariants = []string{
	"本科毕业论文/设计",
	"本科毕业论文 / 设计",
	"本科毕业论文（设计）",
	"本科毕业论文(设计)",
}

// disambiguateCoverBannerParagraph 将封面短标题中的“本科毕业论文/设计”等歧义字样就地收口为“本科毕业论文”，
// 与 resolveStaticTemplateHeaderText 页眉判定保持一致，并完整保留原段落及各 run 的格式属性。
func disambiguateCoverBannerParagraph(paraXML string) (string, string, string, bool) {
	return rewriteSimpleParagraphPreservingBookmarks(paraXML, func(vis string) (string, bool) {
		trimmed := strings.TrimSpace(vis)
		if trimmed == "" || len([]rune(trimmed)) > 36 {
			return vis, false
		}
		for _, v := range coverBannerDisambiguateVariants {
			if strings.Contains(trimmed, v) {
				next := strings.ReplaceAll(trimmed, v, "本科毕业论文")
				if next != trimmed {
					return next, true
				}
			}
		}
		return vis, false
	})
}

// PolishInPlaceParagraphsPreservingCount 在不增减任何顶层段落数量的前提下，就地完成：
// 1. 为尚未分节的封面区域在最后一个非空封面段尾安全补写 nextPage 分节符（使封面严格自成 Section 0 且无页眉页脚）；
// 2. 居中封面校徽段落与顶层自绘流程图画布外层 <w:pPr>；
// 3. 消除封面“本科毕业论文/设计”歧义选择、规范标题序号空格与末尾多余冒号、清理参考文献序号多空格；
// 返回完整受控文本重写列表以通过内容保全验证门禁。
func PolishInPlaceParagraphsPreservingCount(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
) ([]NumberingRewrite, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	skeleton, err := roleclassify.AnalyzeDocumentSkeleton(path, profile)
	if err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	docBytes, ok := pkg.Get(documentTarget)
	if !ok {
		return nil, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := string(docBytes)
	spans, err := roleclassify.ExtractBodyChildSpans(docXML)
	if err != nil {
		return nil, err
	}
	var contentIndices []int
	for si, sp := range spans {
		if sp.LocalName == "p" || sp.LocalName == "tbl" || sp.LocalName == "sdt" {
			contentIndices = append(contentIndices, si)
		}
	}
	if len(contentIndices) != len(skeleton.Nodes) {
		return nil, nil
	}

	// 检测封面区域（cover_region / declaration_region）是否已有分节符，否则定位最后一段非空封面段落
	coverHasSectPr := false
	lastCoverParaIdx := -1
	for i, n := range skeleton.Nodes {
		if n.Role != "cover_region" && n.Role != "declaration_region" {
			break
		}
		if n.HasSectPr {
			coverHasSectPr = true
		}
		if n.NodeType == "paragraph" && (strings.TrimSpace(n.Text) != "" || n.HasMedia) {
			lastCoverParaIdx = i
		}
	}

	var rewrites []NumberingRewrite
	spanReplacements := map[int]string{}
	for i, n := range skeleton.Nodes {
		si := contentIndices[i]
		orig := spans[si].RawXML
		cur := orig

		switch n.Role {
		case "cover_region", "declaration_region":
			if n.NodeType == "paragraph" && n.HasMedia {
				cur = centerFigureCanvasParagraphOnly(cur, true)
			}
			if n.NodeType == "paragraph" && strings.TrimSpace(n.Text) != "" {
				if nextXML, before, after, changed := disambiguateCoverBannerParagraph(cur); changed {
					cur = nextXML
					rewrites = append(rewrites, NumberingRewrite{
						Before: before, After: after, Reason: "cover_banner_disambiguate",
					})
				}
			}
			if !coverHasSectPr && i == lastCoverParaIdx && n.NodeType == "paragraph" {
				cur = attachSectPrIntoParagraph(cur, buildCleanCoverSectPr(profile))
			}

		case "figure_canvas":
			cur = centerFigureCanvasParagraphOnly(cur, false)

		case "heading_1", "heading_2", "heading_3", "heading_4":
			before := strings.TrimSpace(paragraphPlainText(cur))
			cur = normalizeHeadingSurfaceText(cur, n.Level)
			after := strings.TrimSpace(paragraphPlainText(cur))
			if after != before {
				rewrites = append(rewrites, NumberingRewrite{
					Before: before, After: after, Reason: "heading_surface_normalize",
				})
			}

		case "references":
			before := strings.TrimSpace(paragraphPlainText(cur))
			cur = normalizeReferenceSpacing(cur)
			after := strings.TrimSpace(paragraphPlainText(cur))
			if after != before {
				rewrites = append(rewrites, NumberingRewrite{
					Before: before, After: after, Reason: "reference_number_spacing",
				})
			}
		}

		if cur != orig {
			spanReplacements[si] = cur
		}
	}

	if len(spanReplacements) == 0 {
		return nil, nil
	}
	var out strings.Builder
	out.Grow(len(docXML))
	cursor := 0
	for si, sp := range spans {
		if sp.Start > cursor {
			out.WriteString(docXML[cursor:sp.Start])
		}
		if rep, ok := spanReplacements[si]; ok {
			out.WriteString(rep)
		} else {
			out.WriteString(sp.RawXML)
		}
		cursor = sp.End
	}
	if cursor < len(docXML) {
		out.WriteString(docXML[cursor:])
	}
	if err := pkg.Set(documentTarget, []byte(out.String())); err != nil {
		return nil, err
	}
	if err := pkg.Write(path); err != nil {
		return nil, err
	}
	return rewrites, nil
}

// PostValidationLayoutPolishReport 记录后置布局净化的实际改动与被合并续表授权删除的续表标题文本。
type PostValidationLayoutPolishReport struct {
	RemovedBlanks              int
	MergedTables               int
	RemovedContinuationHeaders []string
}

// PolishPostValidationLayoutInPlace 在内容与结构保全校验通过之后执行纯布局级清理（不改变文章语义）：
// 1. 清除正文与前后置区内多余的连续野生空回车（保留携带分节符的 sectPr 到前续非空段，零空白页）；
// 2. 合并手工拆分的“表X + 续表X”跨页表格并重刷三线表/表头重复/<w:cantSplit/>。
func PolishPostValidationLayoutInPlace(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
) (removedBlanks int, mergedTables int, err error) {
	rep, err := PolishPostValidationLayoutInPlaceWithReport(ctx, path, profile)
	return rep.RemovedBlanks, rep.MergedTables, err
}

// PolishPostValidationLayoutInPlaceWithReport 执行后置布局净化并返回被合并续表删除的续表标题清单，
// 供终态内容保全校验对授权删除的续表标题做 1:1 精确扣除。
func PolishPostValidationLayoutInPlaceWithReport(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
) (PostValidationLayoutPolishReport, error) {
	var report PostValidationLayoutPolishReport
	if err := ctx.Err(); err != nil {
		return report, err
	}
	skeleton, err := roleclassify.AnalyzeDocumentSkeleton(path, profile)
	if err != nil {
		return report, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return report, err
	}
	docBytes, ok := pkg.Get(documentTarget)
	if !ok {
		return report, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := string(docBytes)
	spans, err := roleclassify.ExtractBodyChildSpans(docXML)
	if err != nil {
		return report, err
	}
	bodyOpenIdx := strings.Index(docXML, "<w:body")
	bodyOpenEnd := strings.Index(docXML[bodyOpenIdx:], ">")
	bodyCloseIdx := strings.LastIndex(docXML, "</w:body>")
	if bodyOpenIdx < 0 || bodyOpenEnd < 0 || bodyCloseIdx < 0 {
		return report, nil
	}
	docPrefix := docXML[:bodyOpenIdx+bodyOpenEnd+1]
	docSuffix := docXML[bodyCloseIdx:]

	var finalSectPr string
	var contentSpans []roleclassify.BodyChildSpan
	for _, sp := range spans {
		if sp.LocalName == "sectPr" {
			finalSectPr = sp.RawXML
		} else if sp.LocalName == "p" || sp.LocalName == "tbl" || sp.LocalName == "sdt" {
			contentSpans = append(contentSpans, sp)
		}
	}
	if len(contentSpans) != len(skeleton.Nodes) {
		return report, nil
	}

	contByMain := map[int]roleclassify.ContinuationTableGroup{}
	contDrop := map[int]bool{}
	var removedContHeaders []string
	for _, grp := range skeleton.ContinuationTables {
		if grp.ContinueTblIndex < len(contentSpans) && len(tblRowPattern.FindAllString(contentSpans[grp.ContinueTblIndex].RawXML, -1)) > 1 {
			contByMain[grp.MainTableIndex] = grp
			if grp.ContinueCapIndex >= 0 && grp.ContinueCapIndex < len(contentSpans) {
				if capText := strings.TrimSpace(paragraphPlainText(contentSpans[grp.ContinueCapIndex].RawXML)); capText != "" {
					removedContHeaders = append(removedContHeaders, capText)
				}
			}
			contDrop[grp.ContinueCapIndex] = true
			contDrop[grp.ContinueTblIndex] = true
		}
	}

	var outElems []string
	contentIdx := 0
	for _, sp := range spans {
		if sp.LocalName == "sectPr" {
			continue
		}
		if sp.LocalName != "p" && sp.LocalName != "tbl" && sp.LocalName != "sdt" {
			outElems = append(outElems, sp.RawXML)
			continue
		}
		i := contentIdx
		contentIdx++
		n := skeleton.Nodes[i]
		raw := sp.RawXML
		if contDrop[i] {
			continue
		}
		if n.Role == "wild_blank" && !containsProtectedNonTextMarkup(raw) {
			report.RemovedBlanks++
			if sect := docSectPrPattern.FindString(raw); sect != "" {
				attachedToPrev := false
				if len(outElems) > 0 && strings.HasPrefix(outElems[len(outElems)-1], "<w:p") && !strings.Contains(outElems[len(outElems)-1], "<w:sectPr") {
					prevCompact := strings.Join(strings.Fields(paragraphPlainText(outElems[len(outElems)-1])), "")
					if prevCompact != "目录" && prevCompact != "目次" {
						outElems[len(outElems)-1] = attachSectPrIntoParagraph(outElems[len(outElems)-1], sect)
						attachedToPrev = true
					}
				}
				if !attachedToPrev {
					outElems = append(outElems, `<w:p><w:pPr>`+sect+`</w:pPr></w:p>`)
				}
			}
			continue
		}
		if grp, isMain := contByMain[i]; isMain {
			merged := mergeMainAndContinuationTables(raw, contentSpans[grp.ContinueTblIndex].RawXML)
			outElems = append(outElems, merged)
			report.MergedTables++
			continue
		}
		outElems = append(outElems, raw)
	}
	if report.RemovedBlanks == 0 && report.MergedTables == 0 {
		return report, nil
	}

	rebuilt := docPrefix + strings.Join(outElems, "") + finalSectPr + docSuffix
	if err := pkg.Set(documentTarget, []byte(rebuilt)); err != nil {
		return PostValidationLayoutPolishReport{}, err
	}
	if err := pkg.Write(path); err != nil {
		return PostValidationLayoutPolishReport{}, err
	}
	if report.MergedTables > 0 {
		if _, tblErr := ApplyTableFormatting(ctx, path, profile); tblErr != nil {
			report.RemovedContinuationHeaders = removedContHeaders
			return report, tblErr
		}
	}
	_, _ = ooxmlpkg.RepairPropertyOrder(path)
	report.RemovedContinuationHeaders = removedContHeaders
	return report, nil
}

func attachSectPrIntoParagraph(paraXML, sectPr string) string {
	if sectPr == "" || strings.Contains(paraXML, "<w:sectPr") {
		return paraXML
	}
	if pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML); pPrLoc != nil {
		inner := elementInnerBody(paraXML[pPrLoc[0]:pPrLoc[1]], "w:pPr")
		return paraXML[:pPrLoc[0]] + `<w:pPr>` + inner + sectPr + `</w:pPr>` + paraXML[pPrLoc[1]:]
	}
	if openEnd := strings.Index(paraXML, ">"); openEnd >= 0 {
		return paraXML[:openEnd+1] + `<w:pPr>` + sectPr + `</w:pPr>` + paraXML[openEnd+1:]
	}
	return paraXML
}

func containsProtectedNonTextMarkup(raw string) bool {
	for _, marker := range []string{
		"<w:fldChar",
		"<w:fldSimple",
		"<w:instrText",
		"<w:drawing",
		"<w:pict",
		"<m:oMath",
		"<w:object",
		"<w:bookmarkStart",
		"<w:bookmarkEnd",
		"<w:vertAlign",
		"<w:footnoteReference",
		"<w:endnoteReference",
		"<w:commentReference",
		"<w:hyperlink",
	} {
		if strings.Contains(raw, marker) {
			return true
		}
	}
	return false
}
