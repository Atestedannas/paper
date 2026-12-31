package templateapply

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const (
	emuPerTwip                = 635
	defaultPageHeightTwips    = 16838
	defaultTopMarginTwips     = 1440
	defaultBottomMarginTwips  = 1440
	minTargetedColWidthTwips  = 900
	minTargetedScaleRatio     = 0.55
	maxTargetedScaleRatio     = 0.95
	defaultSplitFigureRatio   = 0.82
	maxFigureHeightSafeFactor = 0.72
)

var (
	targetedPageBreakBeforeTag = regexp.MustCompile(`<w:pageBreakBefore(?:\s+[^>]*)?/>|<w:pageBreakBefore\b[^>]*>.*?</w:pageBreakBefore>`)
	targetedPageBreakRunTag    = regexp.MustCompile(`<w:br\b[^>]*\bw:type="page"[^>]*/>`)
	targetedExtentTagPattern   = regexp.MustCompile(`(<(?:wp:extent|a:ext)\b[^>]*\bcx=")(\d+)("\s+cy=")(\d+)(")`)
	targetedBookmarkStartPat   = regexp.MustCompile(`<w:bookmarkStart\b[^>]*\bw:name="([^"]+)"[^>]*/>`)
	targetedRefInstrPattern    = regexp.MustCompile(`(?i)\b(PAGE)?REF\s+([^\s\\]+)`)
	targetedFldCharBeginPat    = regexp.MustCompile(`<w:fldChar\b[^>]*\bw:fldCharType="begin"[^>]*/>`)
	targetedFldCharSepPat      = regexp.MustCompile(`<w:fldChar\b[^>]*\bw:fldCharType="separate"[^>]*/>`)
	targetedFldCharEndPat      = regexp.MustCompile(`<w:fldChar\b[^>]*\bw:fldCharType="end"[^>]*/>`)
	targetedInstrTextPat       = regexp.MustCompile(`(?s)(<w:instrText\b[^>]*>)(.*?)(</w:instrText>)`)
	targetedRunSzPattern       = regexp.MustCompile(`(<w:sz(?:Cs)?\b[^>]*\bw:val=")(\d+)(")`)
	targetedIndTagPattern      = regexp.MustCompile(`<w:ind\b[^>]*/>`)
	targetedRefErrorTokens     = []string{
		"错误! 引用源未找到",
		"错误：引用源未找到",
		"错误: 引用源未找到",
		"错误! 未定义书签",
		"错误！未定义书签",
		"Error! Reference source not found",
		"Error! Bookmark not defined",
	}
)

func compactRepairText(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func clampScaleRatio(r float64) float64 {
	if r <= 0 || math.IsNaN(r) || math.IsInf(r, 0) {
		return defaultSplitFigureRatio
	}
	if r < minTargetedScaleRatio {
		return minTargetedScaleRatio
	}
	if r > maxTargetedScaleRatio {
		return maxTargetedScaleRatio
	}
	return r
}

// RepairIsolatedHeadingPages 定向给孤立标题页的标题段落补齐 keepNext，
// 并清理标题段内尾部硬分页符与紧邻后一段的 pageBreakBefore。
func RepairIsolatedHeadingPages(ctx context.Context, docxPath string, anchorTexts []string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	anchors := make([]string, 0, len(anchorTexts))
	for _, a := range anchorTexts {
		if c := compactRepairText(a); c != "" {
			anchors = append(anchors, strings.ToLower(c))
		}
	}
	if len(anchors) == 0 {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changes := repairIsolatedHeadingPagesInXML(string(content), anchors)
	if changes == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

var targetedLeadingHeadingNumPat = regexp.MustCompile(`^(?:第[一二三四五六七八九十百零\d]+[章节篇]|[一二三四五六七八九十]+[、.．]|[（(][一二三四五六七八九十\d]+[）)]|\d+(?:\.\d+)*[.．、]?)\s*`)

func stripLeadingHeadingNumberForRepair(s string) string {
	return strings.TrimSpace(targetedLeadingHeadingNumPat.ReplaceAllString(strings.TrimSpace(s), ""))
}

func repairIsolatedHeadingPagesInXML(documentXML string, anchorsLower []string) (string, int) {
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) == 0 {
		return documentXML, 0
	}
	elements := make([]string, len(locs))
	plainLowerByIdx := make([]string, len(locs))
	for i, loc := range locs {
		elements[i] = documentXML[loc[0]:loc[1]]
		if strings.HasPrefix(elements[i], "<w:p") {
			p := strings.ToLower(compactRepairText(paragraphPlainText(elements[i])))
			if p != "" && len([]rune(p)) <= 48 {
				plainLowerByIdx[i] = p
			}
		}
	}

	// 按三级优先级匹配锚点：1. 精确相等 -> 2. 去编号相等（≥2字） -> 3. 受控包含（短串≥4字且占长串≥50%）
	matchedIdx := make(map[int]bool)
	for _, rawAnchor := range anchorsLower {
		a := strings.ToLower(compactRepairText(rawAnchor))
		if a == "" {
			continue
		}
		found := false
		for i, p := range plainLowerByIdx {
			if p != "" && p == a {
				matchedIdx[i] = true
				found = true
			}
		}
		if found {
			continue
		}
		aCore := stripLeadingHeadingNumberForRepair(a)
		if len([]rune(aCore)) >= 2 {
			for i, p := range plainLowerByIdx {
				if p == "" {
					continue
				}
				pCore := stripLeadingHeadingNumberForRepair(p)
				if len([]rune(pCore)) >= 2 && pCore == aCore {
					matchedIdx[i] = true
					found = true
				}
			}
		}
		if found {
			continue
		}
		aLen := len([]rune(a))
		if aLen < 4 {
			continue
		}
		for i, p := range plainLowerByIdx {
			if p == "" {
				continue
			}
			pLen := len([]rune(p))
			minLen, maxLen := aLen, pLen
			if pLen < minLen {
				minLen, maxLen = pLen, aLen
			}
			if minLen < 4 || minLen*2 < maxLen {
				continue
			}
			if strings.Contains(p, a) || strings.Contains(a, p) {
				matchedIdx[i] = true
			}
		}
	}

	modified := make([]bool, len(elements))
	changes := 0
	for i, elem := range elements {
		if !matchedIdx[i] {
			continue
		}

		next := elem
		if strings.Contains(next, `w:type="page"`) {
			next = targetedPageBreakRunTag.ReplaceAllString(next, "")
		}
		next, _ = applyLegacyParagraphSpec(next, ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
		if next != elem {
			elements[i] = next
			modified[i] = true
			changes++
		}

		// 移除紧邻下一个非空段落的 pageBreakBefore，避免把标题和正文硬拆到两页
		for j := i + 1; j < len(elements); j++ {
			if !strings.HasPrefix(elements[j], "<w:p") {
				break
			}
			if strings.Contains(elements[j], "pageBreakBefore") {
				cleaned := targetedPageBreakBeforeTag.ReplaceAllString(elements[j], "")
				if cleaned != elements[j] {
					elements[j] = cleaned
					modified[j] = true
					changes++
				}
			}
			if compactRepairText(paragraphPlainText(elements[j])) != "" {
				break
			}
		}
	}

	if changes == 0 {
		return documentXML, 0
	}
	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	for i, loc := range locs {
		out.WriteString(documentXML[cursor:loc[0]])
		out.WriteString(elements[i])
		cursor = loc[1]
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), changes
}


// RepairOverflowOrSplitFigures 定向等比缩放越界或跨页拆断的图片/分组流程图。
func RepairOverflowOrSplitFigures(ctx context.Context, docxPath string, profile *templateprofile.Profile, scaleRatio float64, landmarkStarts []string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changes := repairOverflowOrSplitFiguresInXML(string(content), profile, scaleRatio, landmarkStarts)
	if changes == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

func printableHeightTwips(profile *templateprofile.Profile) int {
	pageH := defaultPageHeightTwips
	top := defaultTopMarginTwips
	bottom := defaultBottomMarginTwips
	if profile != nil {
		if v := parseTemplateProfileTwips(profile.PageSetup.PageHeightTwips); v > 0 {
			pageH = v
		}
		if v := parseTemplateProfileTwips(profile.PageSetup.MarginTopTwips); v > 0 {
			top = v
		}
		if v := parseTemplateProfileTwips(profile.PageSetup.MarginBottomTwips); v > 0 {
			bottom = v
		}
	}
	avail := pageH - top - bottom
	if avail < 4000 {
		return 4000
	}
	return avail
}

func scaleExtentsInFragment(fragment string, factor float64) (string, bool) {
	changed := false
	updated := targetedExtentTagPattern.ReplaceAllStringFunc(fragment, func(match string) string {
		sub := targetedExtentTagPattern.FindStringSubmatch(match)
		if len(sub) != 6 {
			return match
		}
		cx, err1 := strconv.ParseInt(sub[2], 10, 64)
		cy, err2 := strconv.ParseInt(sub[4], 10, 64)
		if err1 != nil || err2 != nil || cx <= 0 || cy <= 0 {
			return match
		}
		newCX := int64(math.Round(float64(cx) * factor))
		newCY := int64(math.Round(float64(cy) * factor))
		if newCX == cx && newCY == cy {
			return match
		}
		if newCX < 10000 {
			newCX = 10000
		}
		if newCY < 10000 {
			newCY = 10000
		}
		changed = true
		return sub[1] + strconv.FormatInt(newCX, 10) + sub[3] + strconv.FormatInt(newCY, 10) + sub[5]
	})
	return updated, changed
}

func repairOverflowOrSplitFiguresInXML(documentXML string, profile *templateprofile.Profile, scaleRatio float64, landmarkStarts []string) (string, int) {
	if !strings.Contains(documentXML, "<wp:extent") && !strings.Contains(documentXML, "<a:ext") {
		return documentXML, 0
	}
	var maxWidthTwips int
	if profile != nil {
		maxWidthTwips = tablePrintableWidthTwips(profile.PageSetup)
	} else {
		maxWidthTwips = tablePrintableWidthTwips(templateprofile.PageSetupRule{})
	}
	maxWidthEMU := int64(maxWidthTwips) * emuPerTwip
	maxHeightEMU := int64(math.Round(float64(printableHeightTwips(profile)) * maxFigureHeightSafeFactor * emuPerTwip))

	safeRatio := clampScaleRatio(scaleRatio)
	landmarks := make([]string, 0, len(landmarkStarts))
	for _, lm := range landmarkStarts {
		if c := compactRepairText(lm); c != "" {
			landmarks = append(landmarks, c)
		}
	}

	changes := 0
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		if !strings.HasPrefix(elem, "<w:p") || (!strings.Contains(elem, "<w:drawing") && !strings.Contains(elem, "<wpg:wgp")) {
			return elem
		}
		factor := 1.0
		// 1. 命中跨页流程图锚点时按安全收缩比例缩小
		if len(landmarks) > 0 {
			compact := compactRepairText(paragraphPlainText(elem))
			for _, lm := range landmarks {
				if strings.Contains(compact, lm) {
					factor = safeRatio
					break
				}
			}
		}
		// 2. 检查 wp:extent 是否超出安全版心宽或高（72% 版心高度）
		for _, sub := range targetedExtentTagPattern.FindAllStringSubmatch(elem, -1) {
			if len(sub) != 6 || !strings.HasPrefix(sub[1], "<wp:extent") {
				continue
			}
			cx, err1 := strconv.ParseInt(sub[2], 10, 64)
			cy, err2 := strconv.ParseInt(sub[4], 10, 64)
			if err1 != nil || err2 != nil || cx <= 0 || cy <= 0 {
				continue
			}
			if cx > maxWidthEMU {
				if r := float64(maxWidthEMU) / float64(cx); r < factor {
					factor = r
				}
			}
			if cy > maxHeightEMU {
				if r := float64(maxHeightEMU) / float64(cy); r < factor {
					factor = r
				}
			}
		}
		if factor >= 0.995 {
			return elem
		}
		scaled, changed := scaleExtentsInFragment(elem, factor)
		if !changed {
			return elem
		}
		changes++
		return scaled
	})
	return updated, changes
}

// RepairCrampedTables 定向修复异常窄列折行的业务表格：
// 清除单元格内残留首行/左右缩进、拉齐过窄列宽至可读下限，并对 >=5 列且偏大字号的表格温和降半档至小五号(18)。
func RepairCrampedTables(ctx context.Context, docxPath string, profile *templateprofile.Profile, anchorTexts []string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changes := repairCrampedTablesInXML(string(content), profile, anchorTexts)
	if changes == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

func tableMatchesAnyAnchor(tableXML string, keywords []string) bool {
	if len(keywords) == 0 {
		return false
	}
	compact := compactRepairText(paragraphPlainText(tableXML))
	for _, kw := range keywords {
		if kw != "" && strings.Contains(compact, kw) {
			return true
		}
	}
	return false
}

func rebalanceCrampedGridWidths(widths []int, maxWidth int) ([]int, bool) {
	n := len(widths)
	if n == 0 || maxWidth <= 0 {
		return widths, false
	}
	sum := 0
	for _, w := range widths {
		sum += w
	}
	if sum <= 0 {
		sum = maxWidth
	}
	targetTotal := sum
	if targetTotal > maxWidth {
		targetTotal = maxWidth
	}
	even := targetTotal / n
	minFloor := minTargetedColWidthTwips
	if even*55/100 < minFloor {
		minFloor = even * 55 / 100
	}
	if minFloor > targetTotal/n {
		minFloor = targetTotal / n
	}

	next := append([]int(nil), widths...)
	needFix := false
	for _, w := range next {
		if w < minFloor {
			needFix = true
			break
		}
	}
	if sum > maxWidth {
		needFix = true
	}
	if !needFix {
		return widths, false
	}

	deficit := 0
	surplusTotal := 0
	for i, w := range next {
		scaled := w * targetTotal / sum
		if scaled < minFloor {
			deficit += minFloor - scaled
			next[i] = minFloor
		} else {
			next[i] = scaled
			surplusTotal += scaled - minFloor
		}
	}
	if deficit > 0 && surplusTotal > 0 {
		for i, w := range next {
			if w > minFloor {
				take := deficit * (w - minFloor) / surplusTotal
				if w-take < minFloor {
					take = w - minFloor
				}
				next[i] = w - take
			}
		}
	}
	return next, true
}

func repairCrampedTablesInXML(documentXML string, profile *templateprofile.Profile, anchorTexts []string) (string, int) {
	var keywords []string
	for _, a := range anchorTexts {
		for _, tok := range strings.Split(a, "|") {
			if c := compactRepairText(tok); len([]rune(c)) >= 2 {
				keywords = append(keywords, c)
			}
		}
	}
	maxWidth := tablePrintableWidthTwips(templateprofile.PageSetupRule{})
	if profile != nil {
		maxWidth = tablePrintableWidthTwips(profile.PageSetup)
	}

	firstBodyOffset := findFirstBodyHeadingOffset(documentXML)
	tblLocs := tblElementPattern.FindAllStringIndex(documentXML, -1)
	changes := 0
	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	for _, loc := range tblLocs {
		start, end := loc[0], loc[1]
		out.WriteString(documentXML[cursor:start])
		tableXML := documentXML[start:end]
		inBody := firstBodyOffset >= 0 && start >= firstBodyOffset
		hasCaptionBefore := prevNonBlankTopParaIsTableCaption(documentXML[:start])
		protected := isProtectedFormulaOrApprovalTable(tableXML) || (!hasCaptionBefore && isProtectedCoverOrFormulaTableAt(tableXML, inBody))
		if protected || isCodeBoxTable(tableXML) {
			out.WriteString(tableXML)
			cursor = end
			continue
		}
		gridLoc := tblGridPattern.FindStringIndex(tableXML)
		if gridLoc == nil {
			out.WriteString(tableXML)
			cursor = end
			continue
		}
		gridXML := tableXML[gridLoc[0]:gridLoc[1]]
		colMatches := tblGridColPattern.FindAllStringSubmatch(gridXML, -1)
		colCount := len(colMatches)
		if colCount < 2 {
			out.WriteString(tableXML)
			cursor = end
			continue
		}
		if len(keywords) > 0 && !tableMatchesAnyAnchor(tableXML, keywords) {
			out.WriteString(tableXML)
			cursor = end
			continue
		}
		if len(keywords) == 0 && colCount < 4 {
			out.WriteString(tableXML)
			cursor = end
			continue
		}

		widths := make([]int, colCount)
		for i, m := range colMatches {
			if wAttr := tblAttrWPattern.FindStringSubmatch(m[1]); len(wAttr) == 2 {
				widths[i], _ = strconv.Atoi(wAttr[1])
			}
		}
		rebalanced, gridChanged := rebalanceCrampedGridWidths(widths, maxWidth)

		next := tableXML
		if gridChanged {
			idx := 0
			newGrid := tblGridColPattern.ReplaceAllStringFunc(gridXML, func(_ string) string {
				if idx >= len(rebalanced) {
					return fmt.Sprintf(`<w:gridCol w:w="%d"/>`, maxWidth/colCount)
				}
				w := rebalanced[idx]
				idx++
				return fmt.Sprintf(`<w:gridCol w:w="%d"/>`, w)
			})
			next = next[:gridLoc[0]] + newGrid + next[gridLoc[1]:]

			// 同步更新非跨列单元格的显式 tcW，避免列宽与单元格宽度冲突
			next = tblRowPattern.ReplaceAllStringFunc(next, func(rowXML string) string {
				cellIdx := 0
				return tblCellPattern.ReplaceAllStringFunc(rowXML, func(cellXML string) string {
					span := 1
					if sm := tblGridSpanPattern.FindStringSubmatch(cellXML); len(sm) == 2 {
						if parsed, err := strconv.Atoi(sm[1]); err == nil && parsed > 1 {
							span = parsed
						}
					}
					wSum := 0
					for k := cellIdx; k < cellIdx+span && k < len(rebalanced); k++ {
						wSum += rebalanced[k]
					}
					cellIdx += span
					if wSum <= 0 {
						return cellXML
					}
					return tblCellWidthPattern.ReplaceAllString(cellXML, fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, wSum))
				})
			})
		}

		// 清除表内单元格段落残留缩进，防止窄列字被缩进挤成竖排
		next = tblCellPattern.ReplaceAllStringFunc(next, func(cellXML string) string {
			cellNext := targetedIndTagPattern.ReplaceAllString(cellXML, `<w:ind w:left="0" w:right="0" w:firstLine="0" w:firstLineChars="0"/>`)
			if colCount >= 5 {
				cellNext = targetedRunSzPattern.ReplaceAllStringFunc(cellNext, func(szTag string) string {
					m := targetedRunSzPattern.FindStringSubmatch(szTag)
					if len(m) != 4 {
						return szTag
					}
					val, err := strconv.Atoi(m[2])
					if err != nil || val <= 18 {
						return szTag
					}
					return m[1] + "18" + m[3]
				})
			}
			return cellNext
		})

		if next != tableXML {
			changes++
		}
		out.WriteString(next)
		cursor = end
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), changes
}


// RepairBrokenReferenceFields 扫描 word/document.xml 中的 REF/PAGEREF 域：
// 若目标书签大小写/前后空白归一化后可唯一匹配现存书签，则自动重绑并置 dirty="true"；
// 若显示结果已残留域报错文案且无法自动重绑，则替换为中性占位 “[引用待核对]”。
func RepairBrokenReferenceFields(ctx context.Context, docxPath string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changes := repairBrokenReferenceFieldsInXML(string(content))
	if changes == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

func repairBrokenReferenceFieldsInXML(documentXML string) (string, int) {
	exactBookmarks := map[string]bool{}
	normBookmarks := map[string][]string{}
	for _, m := range targetedBookmarkStartPat.FindAllStringSubmatch(documentXML, -1) {
		if len(m) != 2 {
			continue
		}
		name := m[1]
		exactBookmarks[name] = true
		norm := strings.ToLower(strings.TrimSpace(name))
		normBookmarks[norm] = append(normBookmarks[norm], name)
	}

	changes := 0
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		if !strings.HasPrefix(elem, "<w:p") || !strings.Contains(elem, "w:fldChar") || !strings.Contains(elem, "w:instrText") {
			return elem
		}
		next := elem
		hasErrorText := false
		for _, errTok := range targetedRefErrorTokens {
			if strings.Contains(next, errTok) {
				hasErrorText = true
				break
			}
		}

		rebound := false
		next = targetedInstrTextPat.ReplaceAllStringFunc(next, func(tag string) string {
			m := targetedInstrTextPat.FindStringSubmatch(tag)
			if len(m) != 4 {
				return tag
			}
			instr := m[2]
			rm := targetedRefInstrPattern.FindStringSubmatch(instr)
			if len(rm) != 3 {
				return tag
			}
			target := rm[2]
			if exactBookmarks[target] {
				return tag
			}
			candidates := normBookmarks[strings.ToLower(strings.TrimSpace(target))]
			if len(candidates) == 1 {
				rebound = true
				return m[1] + strings.Replace(instr, target, candidates[0], 1) + m[3]
			}
			return tag
		})

		if rebound {
			if !strings.Contains(next, `w:dirty="true"`) {
				next = targetedFldCharBeginPat.ReplaceAllStringFunc(next, func(b string) string {
					return strings.Replace(b, `w:fldCharType="begin"`, `w:fldCharType="begin" w:dirty="true"`, 1)
				})
			}
			changes++
			return next
		}

		if hasErrorText && targetedFldCharSepPat.MatchString(next) && targetedFldCharEndPat.MatchString(next) {
			replaced := next
			for _, errTok := range targetedRefErrorTokens {
				replaced = strings.ReplaceAll(replaced, errTok, "[引用待核对]")
			}
			if replaced != next {
				changes++
				return replaced
			}
		}
		return elem
	})
	return updated, changes
}

// RepairOrphanCaptions 定向修复渲染 PDF 检出的图题/表题跨页分离缺陷：
// - 表题：强制补齐 <w:keepNext/> 并清理表题与紧邻表格之间空白段的硬分页；
// - 下方图题：回溯紧邻上方的独立图片段落，强制补齐 <w:keepNext/> 并等比微缩 0.88 以将图片与图题拉回同页。
func RepairOrphanCaptions(ctx context.Context, docxPath string, profile *templateprofile.Profile, captionAnchors []string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	var anchors []string
	for _, a := range captionAnchors {
		if c := compactRepairText(a); c != "" {
			anchors = append(anchors, c)
		}
	}
	if len(anchors) == 0 {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changes := repairOrphanCaptionsInXML(string(content), anchors)
	if changes == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

func repairOrphanCaptionsInXML(documentXML string, anchors []string) (string, int) {
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) < 2 {
		return documentXML, 0
	}
	elems := make([]string, len(locs))
	for i, loc := range locs {
		elems[i] = documentXML[loc[0]:loc[1]]
	}
	modified := false
	changes := 0
	for i, elem := range elems {
		if !strings.HasPrefix(elem, "<w:p") {
			continue
		}
		trimmed := strings.TrimSpace(paragraphPlainText(elem))
		plain := compactRepairText(trimmed)
		if plain == "" {
			continue
		}
		hit := false
		for _, rawAnchor := range anchors {
			a := compactRepairText(rawAnchor)
			if a == "" {
				continue
			}
			if plain == a ||
				(len([]rune(a)) >= 4 && strings.Contains(plain, a)) ||
				(len([]rune(plain)) >= 6 && strings.Contains(a, plain)) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if tblCaptionCheckPattern.MatchString(trimmed) {
			next, ch := ensureParagraphKeepNextXML(elem)
			if ch {
				elems[i] = next
				modified = true
				changes++
			}
			// 清理紧邻后段可能存在的 pageBreakBefore
			for j := i + 1; j < len(elems) && j <= i+2; j++ {
				if strings.HasPrefix(elems[j], "<w:tbl") {
					break
				}
				if strings.Contains(elems[j], "pageBreakBefore") {
					cleaned := targetedPageBreakBeforeTag.ReplaceAllString(elems[j], "")
					if cleaned != elems[j] {
						elems[j] = cleaned
						modified = true
						changes++
					}
				}
			}
		} else if figCaptionCheckPattern.MatchString(trimmed) {
			// 向上回溯紧邻的独立图片段落（支持跨越双语中文图题、英文子图注与最多 6 个元素）
			for j := i - 1; j >= 0 && j >= i-6; j-- {
				cand := elems[j]
				if strings.HasPrefix(cand, "<w:tbl") || strings.Contains(cand, "<w:sectPr") {
					break
				}
				if strings.Contains(cand, "<w:drawing") || strings.Contains(cand, "<w:pict") {
					next := cand
					if scaled, scOK := scaleExtentsInFragment(next, 0.88); scOK {
						next = scaled
					}
					if pinned, pinOK := ensureParagraphKeepNextXML(next); pinOK {
						next = pinned
					}
					if next != cand {
						elems[j] = next
						modified = true
						changes++
					}
					for k := j + 1; k < i; k++ {
						if pinned, pinOK := ensureParagraphKeepNextXML(elems[k]); pinOK {
							elems[k] = pinned
							modified = true
							changes++
						}
					}
					break
				}
				candPlain := compactRepairText(paragraphPlainText(cand))
				candTrimmed := strings.TrimSpace(paragraphPlainText(cand))
				if candPlain == "" || figCaptionCheckPattern.MatchString(candTrimmed) || isSubfigureLabelText(candTrimmed) {
					continue
				}
				break
			}
		}
	}
	if !modified {
		return documentXML, 0
	}
	var out strings.Builder
	out.Grow(len(documentXML) + 64)
	cursor := 0
	for i, loc := range locs {
		out.WriteString(documentXML[cursor:loc[0]])
		out.WriteString(elems[i])
		cursor = loc[1]
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), changes
}

// RepairHeaderFooterIndentationAndSpacing 遍历 word/header*.xml 与 word/footer*.xml，
// 对所有居中对齐段落显式归零缩进（left/right/firstLine/firstLineChars=0）与默认零段距单倍行距，
// 消除继承 Normal 样式首行缩进导致的视觉右偏。
func RepairHeaderFooterIndentationAndSpacing(ctx context.Context, docxPath string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	changes := 0
	for _, name := range pkg.Names() {
		if (!strings.HasPrefix(name, "word/header") && !strings.HasPrefix(name, "word/footer")) || !strings.HasSuffix(name, ".xml") {
			continue
		}
		raw, ok := pkg.Get(name)
		if !ok {
			continue
		}
		orig := string(raw)
		updated := normalizeCenteredRunningParagraphsXML(orig)
		if updated != orig {
			if err := pkg.Set(name, []byte(updated)); err != nil {
				return changes, err
			}
			changes++
		}
	}
	if changes == 0 {
		return 0, nil
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

// RepairCoverOverflowInDOCX 仅作用于第 1 节（封面区）：
// 删除连续超过 1 个的纯空段（严格保留携带 sectPr、绘图、对象或域代码的段落），
// 并将剩余纯空段行距温和压缩至 exact 160 twips，把溢出到第 2 页的封面尾巴安全拉回第 1 页。
func RepairCoverOverflowInDOCX(ctx context.Context, docxPath string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return 0, err
	}
	raw, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	orig := string(raw)
	updated, changes := repairCoverOverflowInXML(orig)
	if changes == 0 || updated == orig {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(docxPath); err != nil {
		return 0, err
	}
	return changes, nil
}

var coverOverflowElemPattern = regexp.MustCompile(`(?s)<w:p\b[^>]*/>|<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)

func repairCoverOverflowInXML(documentXML string) (string, int) {
	locs := coverOverflowElemPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) < 2 {
		return documentXML, 0
	}
	// 仅在文档第 1 节（封面节，首个 <w:sectPr> 之前且存在多节）内操作
	sectEndElem := -1
	for i, loc := range locs {
		if strings.Contains(documentXML[loc[0]:loc[1]], "<w:sectPr") {
			sectEndElem = i
			break
		}
	}
	if sectEndElem <= 0 {
		return documentXML, 0
	}

	changes := 0
	blankStreak := 0
	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	for i := 0; i <= sectEndElem; i++ {
		loc := locs[i]
		out.WriteString(documentXML[cursor:loc[0]])
		elem := documentXML[loc[0]:loc[1]]
		if strings.HasPrefix(elem, "<w:p") &&
			!strings.Contains(elem, "<w:sectPr") &&
			!strings.Contains(elem, "<w:drawing") &&
			!strings.Contains(elem, "<w:pict") &&
			!strings.Contains(elem, "<w:object") &&
			!strings.Contains(elem, "<w:fldChar") &&
			compactRepairText(paragraphPlainText(elem)) == "" {
			blankStreak++
			if blankStreak > 1 {
				changes++
				cursor = loc[1]
				continue
			}
			// 将保留的单空段行距压缩至 160 twips
			spec := ooxmlpatch.ParagraphPropertiesSpec{
				BeforeTwips:    0,
				BeforeTwipsSet: true,
				AfterTwips:     0,
				AfterTwipsSet:  true,
				LineTwips:      160,
				LineRule:       "exact",
			}
			if patched, ok := ooxmlpatch.ApplyParagraphProperties(elem, spec); ok && patched != elem {
				elem = patched
				changes++
			}
		} else {
			blankStreak = 0
		}
		out.WriteString(elem)
		cursor = loc[1]
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), changes
}
