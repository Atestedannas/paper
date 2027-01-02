package templateapply

import (
	"context"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	physPgSzTagPattern          = regexp.MustCompile(`<w:pgSz\b[^>]*/>`)
	physPgMarTagPattern         = regexp.MustCompile(`<w:pgMar\b[^>]*/>`)
	physEvenOddHeadersPattern   = regexp.MustCompile(`(?s)<w:evenAndOddHeaders\b[^>]*/>|<w:evenAndOddHeaders\b[^>]*>.*?</w:evenAndOddHeaders>`)
	physDocDefaultsBlockPattern = regexp.MustCompile(`(?s)<w:docDefaults\b[^>]*>.*?</w:docDefaults>`)
	physRPrDefaultBlockPattern  = regexp.MustCompile(`(?s)<w:rPrDefault\b[^>]*>.*?</w:rPrDefault>`)
	physRFontsTagPattern        = regexp.MustCompile(`<w:rFonts\b([^>]*)/>`)
	physXMLAttrPattern          = regexp.MustCompile(`\s+([A-Za-z0-9_:.]+)="([^"]*)"`)
)

var physPlaceholderFonts = map[string]bool{
	"":              true,
	"calibri":       true,
	"calibri light": true,
	"cambria":       true,
	"等线":            true,
	"dengxian":      true,
}

// NormalizeDocumentPhysicalLayer 统一治理 Word/WPS 底层物理排版层：
// 1. 全节 pgSz / pgMar 兜底同步，避免新建分节退回默认 3.18cm 宽边距；
// 2. 模板采用 exact 固定行距时对正文类段落写入 <w:snapToGrid w:val="0"/> 防止文档网格拉松行距；
// 3. 依据模板奇偶页策略同步 word/settings.xml 中的 <w:evenAndOddHeaders/> 与 <w:updateFields w:val="true"/>；
// 4. 安全清洗 word/styles.xml docDefaults/rPrDefault 中的默认占位字体（Calibri/等线/*Theme），不触碰 pPrDefault。
func NormalizeDocumentPhysicalLayer(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	changes := 0

	currentDocXML := ""
	if docBytes, ok := pkg.Get(documentTarget); ok {
		docXML := string(docBytes)
		updated := docXML
		if synced, c := ensureSectionsHaveTemplatePageSetup(updated, profile.PageSetup); c > 0 {
			updated = synced
			changes += c
		}
		if snapped, c := applyBodySnapToGridOffInDocumentXML(updated, profile, assignments); c > 0 {
			updated = snapped
			changes += c
		}
		if normFonts, c := normalizeCompoundFontNamesInXML(updated); c > 0 {
			updated = normFonts
			changes += c
		}
		if normFlow, c := normalizeFlowchartTextboxesInDocumentXML(updated); c > 0 {
			updated = normFlow
			changes += c
		}
		var affectedTOCStyles []string
		var affectedTOCTabPos map[string]int
		if normTabs, tc := collapseDuplicateTabsInNativeTOCParagraphs(updated); tc > 0 {
			updated = normTabs
			changes += tc
		}
		if normTOC, c, tocStyles, tocTabPos := applyLongTOCRightReserveIndentWithStyles(updated, profile); c > 0 {
			updated = normTOC
			affectedTOCStyles = tocStyles
			affectedTOCTabPos = tocTabPos
			changes += c
		}
		currentDocXML = updated
		if updated != docXML {
			if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
				return 0, err
			}
		}
		if len(affectedTOCStyles) > 0 && !tocProfileDeclaresRightIndent(profile) {
			if stylesBytes, hasStyles := pkg.Get("word/styles.xml"); hasStyles {
				stylesXML := string(stylesBytes)
				if nextStyles, sc := syncLongTOCRightReserveToStylesXML(stylesXML, affectedTOCStyles, longTOCRightReserveTwips, defaultTOCRightTabTwips(profile), affectedTOCTabPos); sc > 0 && nextStyles != stylesXML {
					if err := pkg.Set("word/styles.xml", []byte(nextStyles)); err != nil {
						return 0, err
					}
					changes += sc
				}
			}
		}
		if strings.Contains(currentDocXML, "PAGEREF") || strings.Contains(currentDocXML, "TOC ") {
			if stylesBytes, hasStyles := pkg.Get("word/styles.xml"); hasStyles {
				stylesXML := string(stylesBytes)
				if nextStyles, sc := syncTemplateTOCStylesToStylesXML(stylesXML, profile); sc > 0 && nextStyles != stylesXML {
					if err := pkg.Set("word/styles.xml", []byte(nextStyles)); err != nil {
						return 0, err
					}
					changes += sc
				}
			}
		}
	}

	if settingsBytes, ok := pkg.Get("word/settings.xml"); ok {
		settingsXML := string(settingsBytes)
		if synced, changed := syncSettingsXMLForDocumentAndTemplate(settingsXML, currentDocXML, profile); changed {
			if err := pkg.Set("word/settings.xml", []byte(synced)); err != nil {
				return 0, err
			}
			changes++
		}
	}

	if stylesBytes, ok := pkg.Get("word/styles.xml"); ok {
		stylesXML := string(stylesBytes)
		nextStyles := stylesXML
		if cleaned, changed := sanitizeDocDefaultsFontsInStylesXML(nextStyles, profile); changed {
			nextStyles = cleaned
			changes++
		}
		if normFonts, c := normalizeCompoundFontNamesInXML(nextStyles); c > 0 {
			nextStyles = normFonts
			changes += c
		}
		if nextStyles != stylesXML {
			if err := pkg.Set("word/styles.xml", []byte(nextStyles)); err != nil {
				return 0, err
			}
		}
	}

	// 仅清洗可渲染且允许修改的部件（header/footer/footnotes）中的 WPS 复合分号字体名；
	// 显式跳过 word/comments*.xml、word/endnotes.xml 等受保护部件，避免触发 repaircontract 关系 SHA256 漂移。
	for _, name := range pkg.Names() {
		if name == documentTarget || name == "word/styles.xml" {
			continue
		}
		isMutableRenderedPart := (strings.HasPrefix(name, "word/header") ||
			strings.HasPrefix(name, "word/footer") ||
			name == "word/footnotes.xml") && strings.HasSuffix(name, ".xml")
		if !isMutableRenderedPart {
			continue
		}
		partBytes, ok := pkg.Get(name)
		if !ok || len(partBytes) == 0 {
			continue
		}
		partStr := string(partBytes)
		if !strings.Contains(partStr, ";") && !strings.Contains(strings.ToLower(partStr), `"time"`) {
			continue
		}
		if normFonts, c := normalizeCompoundFontNamesInXML(partStr); c > 0 && normFonts != partStr {
			if err := pkg.Set(name, []byte(normFonts)); err != nil {
				return 0, err
			}
			changes += c
		}
	}

	if changes == 0 {
		return 0, nil
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return changes, nil
}

// ensureSectionsHaveTemplatePageSetup 确保文档中每一个 <w:sectPr> 都补齐模板定义的纸张尺寸与页边距，
// 避免自动分节或末尾闭合节缺失 <w:pgMar> 后退回 Word 默认 3.18cm 宽边距。
func ensureSectionsHaveTemplatePageSetup(documentXML string, pageSetup templateprofile.PageSetupRule) (string, int) {
	wantSz := buildPageSize(pageSetup)
	wantMar := buildPageMargins(pageSetup)
	if wantSz == "" && wantMar == "" {
		return documentXML, 0
	}
	changes := 0
	updated := docSectPrPattern.ReplaceAllStringFunc(documentXML, func(sectPr string) string {
		if strings.HasSuffix(sectPr, "/>") {
			inner := wantSz + wantMar
			if inner == "" {
				return sectPr
			}
			open := strings.TrimSuffix(sectPr, "/>") + ">"
			changes++
			return open + inner + "</w:sectPr>"
		}
		next := sectPr
		if wantSz != "" {
			if existing := physPgSzTagPattern.FindString(next); existing != "" {
				merged := mergeDeclaredXMLAttrs(existing, wantSz, "w:pgSz")
				if merged != existing {
					next = strings.Replace(next, existing, merged, 1)
				}
			} else {
				insertAt := strings.Index(next, "<w:pgMar")
				if insertAt < 0 {
					insertAt = strings.LastIndex(next, "</w:sectPr>")
				}
				if insertAt >= 0 {
					next = next[:insertAt] + wantSz + next[insertAt:]
				}
			}
		}
		if wantMar != "" {
			if existing := physPgMarTagPattern.FindString(next); existing != "" {
				merged := mergeDeclaredXMLAttrs(existing, wantMar, "w:pgMar")
				if merged != existing {
					next = strings.Replace(next, existing, merged, 1)
				}
			} else {
				insertAt := -1
				if szLoc := physPgSzTagPattern.FindStringIndex(next); szLoc != nil {
					insertAt = szLoc[1]
				} else {
					insertAt = strings.LastIndex(next, "</w:sectPr>")
				}
				if insertAt >= 0 {
					next = next[:insertAt] + wantMar + next[insertAt:]
				}
			}
		}
		if existing := physPgMarTagPattern.FindString(next); existing != "" {
			clamped := clampUnsafeFooterMarginClearance(existing)
			if clamped != existing {
				next = strings.Replace(next, existing, clamped, 1)
			}
		}
		if next != sectPr {
			changes++
		}
		return next
	})
	return updated, changes
}

// clampUnsafeFooterMarginClearance 防止模板脏节将 w:footer 设得过于贴近 w:bottom（如重庆工程部分节 bottom=1418, footer=1191），
// 仅当 bottom >= 1300 且 footer >= 1080（>1.9cm）且净空 (bottom - footer) < 360 twips (18pt) 时，将 w:footer 下调至 max(567, bottom-420)，
// 避免误伤明确声明底距 2.0cm / 页脚 1.75cm (1134/992) 等紧凑模板。
func clampUnsafeFooterMarginClearance(pgMarTag string) string {
	bottomVal, hasBottom := parseXMLIntAttr(pgMarTag, "w:bottom")
	footerVal, hasFooter := parseXMLIntAttr(pgMarTag, "w:footer")
	if !hasBottom || !hasFooter || bottomVal < 1300 || footerVal < 1080 {
		return pgMarTag
	}
	if bottomVal-footerVal >= 360 {
		return pgMarTag
	}
	safeFooter := bottomVal - 420
	if safeFooter < 567 {
		safeFooter = 567
	}
	if safeFooter >= footerVal {
		return pgMarTag
	}
	return setOrInsertXMLAttr(pgMarTag, "w:footer", strconv.Itoa(safeFooter))
}

func parseXMLIntAttr(tag, attrName string) (int, bool) {
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(tag, -1) {
		if len(m) == 3 && m[1] == attrName {
			v, err := strconv.Atoi(strings.TrimSpace(m[2]))
			if err == nil {
				return v, true
			}
			return 0, false
		}
	}
	return 0, false
}

func setOrInsertXMLAttr(tag, attrName, newVal string) string {
	re := regexp.MustCompile(`(\s+` + regexp.QuoteMeta(attrName) + `=")[^"]*(")`)
	if re.MatchString(tag) {
		return re.ReplaceAllString(tag, `${1}`+newVal+`${2}`)
	}
	if strings.HasSuffix(tag, "/>") {
		return strings.TrimSuffix(tag, "/>") + fmt.Sprintf(` %s="%s"/>`, attrName, newVal)
	}
	return tag
}

var (
	physTOCRightTabPattern       = regexp.MustCompile(`<w:tab\b[^>]*\bw:val="right"[^>]*>`)
	physTOCTabPosAttrPattern     = regexp.MustCompile(`\bw:pos="(\d+)"`)
	physTOCLeftTabNoLeaderPat    = regexp.MustCompile(`<w:tab\b[^>]*\bw:val="left"[^>]*/>`)
	physTOCTabsBlockPattern      = regexp.MustCompile(`(?s)<w:tabs\b[^>]*>.*?</w:tabs>`)
	physTOCPureTabRunPattern     = regexp.MustCompile(`(?s)(<w:r(?:\s[^>]*)?>(?:<w:rPr\b[^>]*>.*?</w:rPr>)?<w:tab/></w:r>)`)
	physTOCStyleItalicTagPattern = regexp.MustCompile(`<w:i(?:Cs)?(?:\s+w:val="(?:1|true)")?\s*/>`)
	physTOCIndTagPattern         = regexp.MustCompile(`<w:ind\b[^>]*/>`)
	physTOCSzTagPattern          = regexp.MustCompile(`<w:sz\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	physTOCTrailingNumRe         = regexp.MustCompile(`\s*[IVXLC\d]+$`)
	physTOCBookmarkStartRe       = regexp.MustCompile(`<w:bookmarkStart\b[^>]*\bw:name="([^"]+)"`)
	physTOCPagerefAnchorRe       = regexp.MustCompile(`PAGEREF\s+([^\s\\<]+)`)
	physTOCHyperlinkAttrRe       = regexp.MustCompile(`<w:hyperlink\b[^>]*\bw:anchor="([^"]+)"`)
)

// collapseDuplicateTabsInNativeTOCParagraphs 将原生 TOC 段落（含 PAGEREF）中紧邻的连续纯 <w:tab/> run 折叠为单个，
// 防止标题与引导点之间出现多余空白段（如英文目录 Abstract + 双 Tab），绝不修改任何 <w:t> 文字。
func collapseDuplicateTabsInNativeTOCParagraphs(documentXML string) (string, int) {
	if strings.TrimSpace(documentXML) == "" || !strings.Contains(documentXML, "PAGEREF") || !strings.Contains(documentXML, "<w:tab/>") {
		return documentXML, 0
	}
	changes := 0
	updated := tblParagraphPattern.ReplaceAllStringFunc(documentXML, func(pXML string) string {
		if !strings.Contains(pXML, "PAGEREF") || !strings.Contains(pXML, "<w:tab/>") {
			return pXML
		}
		cur := pXML
		for {
			locs := physTOCPureTabRunPattern.FindAllStringIndex(cur, -1)
			merged := false
			var b strings.Builder
			cursor := 0
			for i := 0; i < len(locs); i++ {
				if i+1 < len(locs) && locs[i][1] == locs[i+1][0] {
					b.WriteString(cur[cursor:locs[i][1]])
					// 跳过紧邻的重复纯 tab run
					cursor = locs[i+1][1]
					changes++
					merged = true
					for i+2 < len(locs) && locs[i+1][1] == locs[i+2][0] {
						i++
						cursor = locs[i+1][1]
						changes++
					}
					i++
				}
			}
			if !merged {
				break
			}
			b.WriteString(cur[cursor:])
			cur = b.String()
		}
		return cur
	})
	return updated, changes
}

const longTOCRightReserveTwips = 900

func tocProfileDeclaresRightIndent(profile *templateprofile.Profile) bool {
	if profile == nil {
		return false
	}
	for _, key := range []string{"toc_entry", "toc_1", "toc_2", "toc_3", "toc_entry_1", "toc_entry_2", "toc_entry_3"} {
		rule, ok := profile.Styles[key]
		if !ok {
			continue
		}
		rt := strings.TrimSpace(rule.RightTwips)
		rc := strings.TrimSpace(rule.RightChars)
		if v, err := strconv.Atoi(rt); err == nil && v > 0 {
			return true
		}
		if v, err := strconv.Atoi(rc); err == nil && v > 0 {
			return true
		}
		if rt != "" && strings.HasPrefix(strings.TrimSpace(rule.PropertyEvidence["RightTwips"].Source), "explicit_requirement:") {
			return true
		}
		if rc != "" && strings.HasPrefix(strings.TrimSpace(rule.PropertyEvidence["RightChars"].Source), "explicit_requirement:") {
			return true
		}
	}
	return false
}

func shouldApplyLongTOCRightReserve(title, pPr, rPr string, defaultTabPos int) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return false
	}
	tabPos := defaultTabPos
	if rightTab := physTOCRightTabPattern.FindString(pPr); rightTab != "" {
		if m := physTOCTabPosAttrPattern.FindStringSubmatch(rightTab); len(m) == 2 {
			if v, err := strconv.Atoi(m[1]); err == nil && v > 0 {
				tabPos = v
			}
		}
	}
	leftTwips := 0
	if indTag := physTOCIndTagPattern.FindString(pPr); indTag != "" {
		if rVal, hasR := parseXMLIntAttr(indTag, "w:right"); hasR && rVal >= longTOCRightReserveTwips {
			return false
		}
		if lVal, hasL := parseXMLIntAttr(indTag, "w:left"); hasL && lVal > 0 {
			leftTwips = lVal
		}
	}
	available := tabPos - leftTwips
	if available < 2400 {
		return false
	}
	szHalfPt := 24
	if sm := physTOCSzTagPattern.FindStringSubmatch(rPr); len(sm) == 2 {
		if v, err := strconv.Atoi(sm[1]); err == nil && v >= 14 && v <= 40 {
			szHalfPt = v
		}
	}
	estTwips := estimateTOCTitleWidthTwips(trimmed, szHalfPt)
	return estTwips >= available*78/100 && estTwips <= available*138/100
}

// applyLongTOCRightReserveIndentInDocumentXML 对宽度落入“满行孤立引导点 + 页码”危险区的长目录条目
// 补充温和的右侧折行留白 w:right="900"（保留 right-aligned dot tab stop 在版心最右缘），
// 使末尾词自然折到第 2 行后再接引导点与页码。短/中条目与模板已显式声明右缩进的样式一律跳过。
func applyLongTOCRightReserveIndentInDocumentXML(documentXML string, profile *templateprofile.Profile) (string, int) {
	updated, changes, _, _ := applyLongTOCRightReserveIndentWithStyles(documentXML, profile)
	return updated, changes
}

// applyLongTOCRightReserveIndentWithStyles 在改写命中的 TOC 段落同时，收集这些段落引用的 pStyle ID 与实际右制表位，
// 供 NormalizeDocumentPhysicalLayer 将 w:right 与 right dot tab stop 同步写入 word/styles.xml，
// 防止 LibreOffice/unoconvert --update-index 刷新原生 TOC 域时丢弃直接 pPr 并按样式表重排。
func applyLongTOCRightReserveIndentWithStyles(documentXML string, profile *templateprofile.Profile) (string, int, []string, map[string]int) {
	if strings.TrimSpace(documentXML) == "" || !strings.Contains(documentXML, "PAGEREF") {
		return documentXML, 0, nil, nil
	}
	if tocProfileDeclaresRightIndent(profile) {
		return documentXML, 0, nil, nil
	}
	defaultTabPos := defaultTOCRightTabTwips(profile)
	// 先全篇扫描建立书签→正文标题映射，避免目录缓存被截短时（如南开 1.1 仅缓存中文短题而锚点指向双语全称）漏写右侧留白。
	bookmarkHeadingText := map[string]string{}
	for _, pXML := range tblParagraphPattern.FindAllString(documentXML, -1) {
		if strings.Contains(pXML, "PAGEREF") || !strings.Contains(pXML, "<w:bookmarkStart") {
			continue
		}
		pt := strings.TrimSpace(html.UnescapeString(paragraphPlainText(pXML)))
		if pt == "" {
			continue
		}
		for _, m := range physTOCBookmarkStartRe.FindAllStringSubmatch(pXML, -1) {
			if len(m) != 2 {
				continue
			}
			name := strings.TrimSpace(m[1])
			if name == "" || strings.EqualFold(name, "_GoBack") {
				continue
			}
			if _, exists := bookmarkHeadingText[name]; !exists {
				bookmarkHeadingText[name] = pt
			}
		}
	}
	changes := 0
	var affectedStyles []string
	seenStyles := map[string]bool{}
	styleTabPos := map[string]int{}
	updated := tblParagraphPattern.ReplaceAllStringFunc(documentXML, func(pXML string) string {
		if !strings.Contains(pXML, "PAGEREF") || !strings.Contains(pXML, "<w:tab") {
			return pXML
		}
		pPrLoc := paragraphPropertiesPattern.FindStringIndex(pXML)
		if pPrLoc == nil {
			return pXML
		}
		pPr := pXML[pPrLoc[0]:pPrLoc[1]]
		if physTOCRightTabPattern.FindString(pPr) == "" {
			return pXML
		}
		titleText := strings.TrimSpace(html.UnescapeString(paragraphPlainText(pXML)))
		titleText = strings.TrimSpace(physTOCTrailingNumRe.ReplaceAllString(titleText, ""))
		candidateTitle := titleText
		anchor := ""
		if m := physTOCPagerefAnchorRe.FindStringSubmatch(pXML); len(m) == 2 {
			anchor = strings.TrimSpace(m[1])
		} else if m := physTOCHyperlinkAttrRe.FindStringSubmatch(pXML); len(m) == 2 {
			anchor = strings.TrimSpace(m[1])
		}
		if anchor != "" {
			if targetText := bookmarkHeadingText[anchor]; targetText != "" &&
				estimateTOCTitleWidthTwips(targetText, 24) > estimateTOCTitleWidthTwips(candidateTitle, 24) {
				candidateTitle = targetText
			}
		}
		if !shouldApplyLongTOCRightReserve(candidateTitle, pPr, pXML, defaultTabPos) {
			return pXML
		}
		if sm := pPrStyleValPat.FindStringSubmatch(pPr); len(sm) == 2 {
			sid := strings.TrimSpace(sm[1])
			if sid != "" {
				if !seenStyles[sid] {
					seenStyles[sid] = true
					affectedStyles = append(affectedStyles, sid)
				}
				if _, exists := styleTabPos[sid]; !exists {
					if rightTab := physTOCRightTabPattern.FindString(pPr); rightTab != "" {
						if tm := physTOCTabPosAttrPattern.FindStringSubmatch(rightTab); len(tm) == 2 {
							if v, err := strconv.Atoi(tm[1]); err == nil && v > 0 {
								styleTabPos[sid] = v
							}
						}
					}
				}
			}
		}
		nextPPr := setTOCPPrRightReserve(pPr, longTOCRightReserveTwips)
		if nextPPr == pPr {
			return pXML
		}
		changes++
		return pXML[:pPrLoc[0]] + nextPPr + pXML[pPrLoc[1]:]
	})
	return updated, changes, affectedStyles, styleTabPos
}

// syncLongTOCRightReserveToStylesXML 将 w:right 折行留白与右对齐点线制表位同步写入受影响的 TOC 样式定义。
func syncLongTOCRightReserveToStylesXML(stylesXML string, styleIDs []string, reserveTwips, fallbackTabPos int, perStyleTabPos map[string]int) (string, int) {
	if strings.TrimSpace(stylesXML) == "" || len(styleIDs) == 0 || reserveTwips <= 0 {
		return stylesXML, 0
	}
	wantIDs := make(map[string]bool, len(styleIDs))
	for _, id := range styleIDs {
		if id = strings.TrimSpace(id); id != "" {
			wantIDs[id] = true
		}
	}
	if len(wantIDs) == 0 {
		return stylesXML, 0
	}
	if fallbackTabPos <= 0 {
		fallbackTabPos = 8296
	}
	changes := 0
	updated := styleDefBlockPat.ReplaceAllStringFunc(stylesXML, func(block string) string {
		openEnd := strings.Index(block, ">")
		if openEnd < 0 {
			return block
		}
		attrs := block[:openEnd]
		if !strings.Contains(attrs, `w:type="paragraph"`) {
			return block
		}
		m := styleDefIDAttrPat.FindStringSubmatch(attrs)
		if len(m) != 2 {
			return block
		}
		styleID := strings.TrimSpace(m[1])
		if !wantIDs[styleID] {
			return block
		}
		rightTabPos := fallbackTabPos
		if p, ok := perStyleTabPos[styleID]; ok && p > 0 {
			rightTabPos = p
		}
		pPrLoc := paragraphPropertiesPattern.FindStringIndex(block)
		if pPrLoc != nil {
			pPr := block[pPrLoc[0]:pPrLoc[1]]
			if indTag := physTOCIndTagPattern.FindString(pPr); indTag != "" {
				if rVal, hasR := parseXMLIntAttr(indTag, "w:right"); hasR && rVal > 0 {
					return block
				}
			}
			nextPPr := pPr
			if strings.HasSuffix(nextPPr, "/>") {
				nextPPr = "<w:pPr></w:pPr>"
			}
			if physTOCRightTabPattern.FindString(nextPPr) == "" {
				tabXML := fmt.Sprintf(`<w:tab w:val="right" w:leader="dot" w:pos="%d"/>`, rightTabPos)
				if tabsIdx := strings.Index(nextPPr, "</w:tabs>"); tabsIdx >= 0 {
					nextPPr = nextPPr[:tabsIdx] + tabXML + nextPPr[tabsIdx:]
				} else {
					tabsXML := `<w:tabs>` + tabXML + `</w:tabs>`
					insertPos := -1
					for _, marker := range []string{"<w:spacing", "<w:ind", "<w:jc", "<w:rPr"} {
						if idx := strings.Index(nextPPr, marker); idx >= 0 && (insertPos < 0 || idx < insertPos) {
							insertPos = idx
						}
					}
					if insertPos < 0 {
						insertPos = strings.LastIndex(nextPPr, "</w:pPr>")
					}
					if insertPos >= 0 {
						nextPPr = nextPPr[:insertPos] + tabsXML + nextPPr[insertPos:]
					}
				}
			}
			nextPPr = setTOCPPrRightReserve(nextPPr, reserveTwips)
			if nextPPr == pPr {
				return block
			}
			changes++
			return block[:pPrLoc[0]] + nextPPr + block[pPrLoc[1]:]
		}
		newPPr := fmt.Sprintf(`<w:pPr><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="%d"/></w:tabs><w:ind w:right="%d"/></w:pPr>`, rightTabPos, reserveTwips)
		insertAt := strings.Index(block, "<w:rPr")
		if insertAt < 0 {
			insertAt = strings.LastIndex(block, "</w:style>")
		}
		if insertAt < 0 {
			return block
		}
		changes++
		return block[:insertAt] + newPPr + block[insertAt:]
	})
	return updated, changes
}

// syncTemplateTOCStylesToStylesXML 治理 word/styles.xml 中的 TOC1..TOC3 段落样式定义：
// 1. 若 <w:tabs> 同时存在 right dot 制表位与无 leader 的 left 制表位，移除多余前置 left 制表位（避免短标题如“参考文献”丢点线）；
// 2. 若缺失 right dot 制表位，按版心宽补齐（绝不覆盖已有正值 w:right 留白）；
// 3. 若对应模板层级未要求斜体，清理样式 <w:rPr> 中的脏 <w:i/>/<w:iCs/>；
// 4. 若模板提取出正值层级左缩进（w:left/w:leftChars），同步写入样式以抵抗 LibreOffice 刷新域重置。
func syncTemplateTOCStylesToStylesXML(stylesXML string, profile *templateprofile.Profile) (string, int) {
	if strings.TrimSpace(stylesXML) == "" || profile == nil {
		return stylesXML, 0
	}
	resolveLevelIndent := func(keys ...string) (leftTwips, leftChars string) {
		for _, k := range keys {
			rule, ok := profile.Styles[k]
			if !ok {
				continue
			}
			lt := strings.TrimSpace(rule.LeftTwips)
			lc := strings.TrimSpace(rule.LeftChars)
			if v, err := strconv.Atoi(lt); err == nil && v > 0 {
				leftTwips = lt
			}
			if v, err := strconv.Atoi(lc); err == nil && v > 0 {
				leftChars = lc
			}
			if leftTwips != "" || leftChars != "" {
				return leftTwips, leftChars
			}
		}
		return "", ""
	}
	levelKeys := map[int][]string{
		1: {"toc_1", "toc_entry", "toc_entry_1"},
		2: {"toc_2", "toc_entry_2"},
		3: {"toc_3", "toc_entry_3"},
	}
	levelWantsItalic := func(level int) bool {
		for _, k := range levelKeys[level] {
			if rule, ok := profile.Styles[k]; ok && rule.Italic {
				return true
			}
		}
		return false
	}
	levelIndents := map[int][2]string{}
	if lt, lc := resolveLevelIndent("toc_1", "toc_entry_1"); lt != "" || lc != "" {
		levelIndents[1] = [2]string{lt, lc}
	}
	if lt, lc := resolveLevelIndent("toc_2", "toc_entry_2"); lt != "" || lc != "" {
		levelIndents[2] = [2]string{lt, lc}
	}
	if lt, lc := resolveLevelIndent("toc_3", "toc_entry_3"); lt != "" || lc != "" {
		levelIndents[3] = [2]string{lt, lc}
	}
	defaultRightTabPos := defaultTOCRightTabTwips(profile)
	if defaultRightTabPos <= 0 {
		defaultRightTabPos = 8296
	}
	changes := 0
	updated := styleDefBlockPat.ReplaceAllStringFunc(stylesXML, func(block string) string {
		openEnd := strings.Index(block, ">")
		if openEnd < 0 {
			return block
		}
		attrs := block[:openEnd]
		if !strings.Contains(attrs, `w:type="paragraph"`) {
			return block
		}
		styleID := ""
		if m := styleDefIDAttrPat.FindStringSubmatch(attrs); len(m) == 2 {
			styleID = strings.TrimSpace(m[1])
		}
		styleName := ""
		if m := styleDefNameValPat.FindStringSubmatch(block); len(m) == 2 {
			styleName = strings.TrimSpace(m[1])
		}
		level := 0
		switch strings.ToLower(styleName) {
		case "toc 1", "toc1":
			level = 1
		case "toc 2", "toc2":
			level = 2
		case "toc 3", "toc3":
			level = 3
		default:
			switch strings.ToUpper(styleID) {
			case "TOC1":
				level = 1
			case "TOC2":
				level = 2
			case "TOC3":
				level = 3
			}
		}
		if level == 0 {
			return block
		}
		nextBlock := block
		// A. 清除 TOC1..TOC3 脏斜体（仅当对应模板规则未要求斜体时）
		if !levelWantsItalic(level) {
			if rPrLoc := dirtyRPrBlockPattern.FindStringIndex(nextBlock); rPrLoc != nil {
				// 确保命中样式自身的 <w:rPr>，而非 pPr 内的 <w:rPr>
				pPrLoc := paragraphPropertiesPattern.FindStringIndex(nextBlock)
				searchFrom := 0
				if pPrLoc != nil {
					searchFrom = pPrLoc[1]
				}
				if relLoc := dirtyRPrBlockPattern.FindStringIndex(nextBlock[searchFrom:]); relLoc != nil {
					absStart := searchFrom + relLoc[0]
					absEnd := searchFrom + relLoc[1]
					oldRPr := nextBlock[absStart:absEnd]
					newRPr := physTOCStyleItalicTagPattern.ReplaceAllString(oldRPr, "")
					if newRPr != oldRPr {
						nextBlock = nextBlock[:absStart] + newRPr + nextBlock[absEnd:]
					}
				}
			}
		}
		// B. 制表位与缩进治理（在 <w:pPr> 内）
		indPair, wantIndent := levelIndents[level]
		leftTwips, leftChars := indPair[0], indPair[1]
		applyIndAttrs := func(indTag string) string {
			next := indTag
			if leftTwips != "" {
				next = setOrInsertXMLAttr(next, "w:left", leftTwips)
			}
			if leftChars != "" {
				next = setOrInsertXMLAttr(next, "w:leftChars", leftChars)
			}
			next = setOrInsertXMLAttr(next, "w:firstLine", "0")
			next = setOrInsertXMLAttr(next, "w:firstLineChars", "0")
			return next
		}
		pPrLoc := paragraphPropertiesPattern.FindStringIndex(nextBlock)
		if pPrLoc != nil {
			pPr := nextBlock[pPrLoc[0]:pPrLoc[1]]
			nextPPr := pPr
			if strings.HasSuffix(nextPPr, "/>") {
				nextPPr = "<w:pPr></w:pPr>"
			}
			// B1. 若已有 right dot tab，移除同 <w:tabs> 中无 w:leader 的前置 left tab
			if physTOCRightTabPattern.FindString(nextPPr) != "" {
				nextPPr = physTOCTabsBlockPattern.ReplaceAllStringFunc(nextPPr, func(tabs string) string {
					if physTOCRightTabPattern.FindString(tabs) == "" {
						return tabs
					}
					return physTOCLeftTabNoLeaderPat.ReplaceAllStringFunc(tabs, func(tabTag string) string {
						if strings.Contains(tabTag, "w:leader=") {
							return tabTag
						}
						return ""
					})
				})
			} else {
				// B2. 缺失 right dot tab 时补齐
				tabXML := fmt.Sprintf(`<w:tab w:val="right" w:leader="dot" w:pos="%d"/>`, defaultRightTabPos)
				if tabsIdx := strings.Index(nextPPr, "</w:tabs>"); tabsIdx >= 0 {
					nextPPr = nextPPr[:tabsIdx] + tabXML + nextPPr[tabsIdx:]
				} else {
					tabsXML := `<w:tabs>` + tabXML + `</w:tabs>`
					insertPos := -1
					for _, marker := range []string{"<w:spacing", "<w:ind", "<w:jc", "<w:rPr"} {
						if idx := strings.Index(nextPPr, marker); idx >= 0 && (insertPos < 0 || idx < insertPos) {
							insertPos = idx
						}
					}
					if insertPos < 0 {
						insertPos = strings.LastIndex(nextPPr, "</w:pPr>")
					}
					if insertPos >= 0 {
						nextPPr = nextPPr[:insertPos] + tabsXML + nextPPr[insertPos:]
					}
				}
			}
			// B3. 若模板提取了层级左缩进，同步写入 <w:ind>
			if wantIndent {
				if indLoc := physTOCIndTagPattern.FindStringIndex(nextPPr); indLoc != nil {
					oldInd := nextPPr[indLoc[0]:indLoc[1]]
					newInd := applyIndAttrs(oldInd)
					if newInd != oldInd {
						nextPPr = nextPPr[:indLoc[0]] + newInd + nextPPr[indLoc[1]:]
					}
				} else {
					newInd := applyIndAttrs(`<w:ind/>`)
					insertPos := -1
					for _, marker := range []string{"<w:jc", "<w:rPr", "<w:sectPr", "<w:pPrChange"} {
						if idx := strings.Index(nextPPr, marker); idx >= 0 && (insertPos < 0 || idx < insertPos) {
							insertPos = idx
						}
					}
					if insertPos < 0 {
						insertPos = strings.LastIndex(nextPPr, "</w:pPr>")
					}
					if insertPos >= 0 {
						nextPPr = nextPPr[:insertPos] + newInd + nextPPr[insertPos:]
					}
				}
			}
			if nextPPr != pPr {
				nextBlock = nextBlock[:pPrLoc[0]] + nextPPr + nextBlock[pPrLoc[1]:]
			}
		} else {
			tabsXML := fmt.Sprintf(`<w:tabs><w:tab w:val="right" w:leader="dot" w:pos="%d"/></w:tabs>`, defaultRightTabPos)
			indXML := ""
			if wantIndent {
				indXML = applyIndAttrs(`<w:ind/>`)
			}
			newPPr := `<w:pPr>` + tabsXML + indXML + `</w:pPr>`
			insertAt := strings.Index(nextBlock, "<w:rPr")
			if insertAt < 0 {
				insertAt = strings.LastIndex(nextBlock, "</w:style>")
			}
			if insertAt >= 0 {
				nextBlock = nextBlock[:insertAt] + newPPr + nextBlock[insertAt:]
			}
		}
		if nextBlock == block {
			return block
		}
		changes++
		return nextBlock
	})
	return updated, changes
}

func estimateTOCTitleWidthTwips(text string, szHalfPt int) int {
	szPt := float64(szHalfPt) / 2.0
	var width float64
	for _, r := range text {
		switch {
		case r > 0x2E7F: // CJK 与全角字符/括号
			width += szPt * 20.0
		case r == ' ':
			width += szPt * 4.8
		case r >= 'A' && r <= 'Z':
			width += szPt * 11.2
		default:
			width += szPt * 8.8
		}
	}
	return int(math.Round(width))
}

func setTOCPPrRightReserve(pPr string, reserveTwips int) string {
	valStr := strconv.Itoa(reserveTwips)
	if indLoc := physTOCIndTagPattern.FindStringIndex(pPr); indLoc != nil {
		indTag := pPr[indLoc[0]:indLoc[1]]
		newInd := setOrInsertXMLAttr(indTag, "w:right", valStr)
		return pPr[:indLoc[0]] + newInd + pPr[indLoc[1]:]
	}
	indXML := fmt.Sprintf(`<w:ind w:right="%s"/>`, valStr)
	insertPos := -1
	for _, marker := range []string{"<w:jc", "<w:rPr", "<w:sectPr", "<w:pPrChange"} {
		if idx := strings.Index(pPr, marker); idx >= 0 && (insertPos < 0 || idx < insertPos) {
			insertPos = idx
		}
	}
	if insertPos < 0 {
		insertPos = strings.LastIndex(pPr, "</w:pPr>")
	}
	if insertPos < 0 {
		return pPr
	}
	return pPr[:insertPos] + indXML + pPr[insertPos:]
}

// mergeDeclaredXMLAttrs 用 wantTag 中显式声明的属性更新 existingTag，保留 existingTag 中未被声明的其它属性（如 w:gutter / w:orient）。
func mergeDeclaredXMLAttrs(existingTag, wantTag, tagName string) string {
	wantAttrs := map[string]string{}
	var wantOrder []string
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(wantTag, -1) {
		if len(m) == 3 {
			wantAttrs[m[1]] = m[2]
			wantOrder = append(wantOrder, m[1])
		}
	}
	if len(wantAttrs) == 0 {
		return existingTag
	}
	seen := map[string]bool{}
	var out strings.Builder
	out.WriteString("<" + tagName)
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(existingTag, -1) {
		if len(m) != 3 {
			continue
		}
		k, v := m[1], m[2]
		if newV, ok := wantAttrs[k]; ok {
			v = newV
			seen[k] = true
		}
		fmt.Fprintf(&out, ` %s="%s"`, k, v)
	}
	for _, k := range wantOrder {
		if !seen[k] {
			fmt.Fprintf(&out, ` %s="%s"`, k, wantAttrs[k])
		}
	}
	out.WriteString("/>")
	return out.String()
}

// applyBodySnapToGridOffInDocumentXML 仅在模板正文明确使用 exact 固定行距时，
// 对正文类段落写入 <w:snapToGrid w:val="0"/>，避免 Word 文档网格强行拉松行高。
func applyBodySnapToGridOffInDocumentXML(
	documentXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, int) {
	if profile == nil || len(assignments) == 0 {
		return documentXML, 0
	}
	bodyRule, ok := resolveTemplateProfileStyle(profile.Styles, "body")
	if !ok || !strings.EqualFold(strings.TrimSpace(bodyRule.LineRule), "exact") {
		return documentXML, 0
	}

	remapped := remapRoleAssignments(documentXML, assignments)
	roleByParaID := make(map[string]string, len(remapped))
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if !a.Trusted && a.Confidence < 0.8 {
			continue
		}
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
		if !strings.HasPrefix(elem, "<w:p") || strings.Contains(elem, "<w:sectPr") || strings.Contains(elem, "<w:fldChar") {
			return elem
		}
		if isProtectedCodeParagraphXML(elem) {
			return elem
		}
		role := roleByIndex[elemIdx]
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			if r, found := roleByParaID["P:"+strings.ToUpper(id)]; found {
				role = r
			}
		}
		switch role {
		case "body", "abstract_body", "abstract_en_body", "acknowledgements":
		default:
			return elem
		}
		if strings.Contains(elem, `<w:snapToGrid w:val="0"/>`) || strings.Contains(elem, `<w:snapToGrid w:val="false"/>`) {
			return elem
		}
		next, _ := applyLegacyParagraphSpec(elem, ooxmlpatch.ParagraphPropertiesSpec{SnapToGridOff: true})
		if next != elem {
			changes++
		}
		return next
	})
	return updated, changes
}

func templateRequiresOddEvenHeaders(profile *templateprofile.Profile) bool {
	if profile == nil {
		return false
	}
	policy := strings.ToLower(strings.TrimSpace(profile.RulePack.HeaderPolicy))
	return policy == "odd_even" || profile.HeaderEven.Exists || strings.TrimSpace(profile.RulePack.EvenHeaderText) != ""
}

var physEvenHeaderFooterRefPattern = regexp.MustCompile(`<w:(?:header|footer)Reference\b[^>]*\bw:type="even"`)

func documentHasEvenHeaderOrFooterReference(documentXML string) bool {
	return physEvenHeaderFooterRefPattern.MatchString(documentXML)
}

// syncSettingsXMLForDocumentAndTemplate 结合当前 document.xml 实际存在的偶数页引用与模板规则同步
// word/settings.xml：仅当模板要求奇偶页且文档确实绑定了 w:type="even" 页眉/页脚时才启用
// <w:evenAndOddHeaders/>，否则清除该开关，避免单面模式下 50% 偶数页变成无页眉无页脚裸页。
func syncSettingsXMLForDocumentAndTemplate(settingsXML, documentXML string, profile *templateprofile.Profile) (string, bool) {
	if strings.TrimSpace(settingsXML) == "" || profile == nil {
		return settingsXML, false
	}
	wantOddEven := templateRequiresOddEvenHeaders(profile) && documentHasEvenHeaderOrFooterReference(documentXML)
	next := settingsXML
	if wantOddEven {
		if updated, ok := ooxmlpatch.ApplySettingsProperties(next, ooxmlpatch.SettingsPropertiesSpec{
			EvenAndOddHeaders:  true,
			UpdateFieldsOnOpen: true,
		}); ok {
			next = updated
		}
	} else {
		next = physEvenOddHeadersPattern.ReplaceAllString(next, "")
		if updated, ok := ooxmlpatch.ApplySettingsProperties(next, ooxmlpatch.SettingsPropertiesSpec{
			UpdateFieldsOnOpen: true,
		}); ok {
			next = updated
		}
	}
	return next, next != settingsXML
}

// syncSettingsXMLForTemplate 同步 word/settings.xml 中的奇偶页页眉开关与打开自动刷新域设置。
func syncSettingsXMLForTemplate(settingsXML string, profile *templateprofile.Profile) (string, bool) {
	if strings.TrimSpace(settingsXML) == "" || profile == nil {
		return settingsXML, false
	}
	wantOddEven := templateRequiresOddEvenHeaders(profile)
	next := settingsXML
	if wantOddEven {
		if updated, ok := ooxmlpatch.ApplySettingsProperties(next, ooxmlpatch.SettingsPropertiesSpec{
			EvenAndOddHeaders:  true,
			UpdateFieldsOnOpen: true,
		}); ok {
			next = updated
		}
	} else {
		next = physEvenOddHeadersPattern.ReplaceAllString(next, "")
		if updated, ok := ooxmlpatch.ApplySettingsProperties(next, ooxmlpatch.SettingsPropertiesSpec{
			UpdateFieldsOnOpen: true,
		}); ok {
			next = updated
		}
	}
	return next, next != settingsXML
}

var physCanonicalFontNames = map[string]string{
	"宋体":              "宋体",
	"黑体":              "黑体",
	"楷体":              "楷体",
	"仿宋":              "仿宋",
	"仿宋_gb2312":       "仿宋_GB2312",
	"楷体_gb2312":       "楷体_GB2312",
	"微软雅黑":            "微软雅黑",
	"华文中宋":            "华文中宋",
	"方正小标宋简体":         "方正小标宋简体",
	"等线":              "等线",
	"times new roman": "Times New Roman",
	"arial":           "Arial",
	"calibri":         "Calibri",
	"cambria":         "Cambria",
	"courier new":     "Courier New",
	"georgia":         "Georgia",
	"symbol":          "Symbol",
	"simsun":          "SimSun",
	"simhei":          "SimHei",
	"kaiti":           "KaiTi",
	"fangsong":        "FangSong",
	"nsimsun":         "NSimSun",
	"dengxian":        "DengXian",
}

// normalizeCompoundFontName 归一化 WPS 复合分号字体名（如 "宋体;SimSun"、"黑体;SimHei"、
// "time;Times New Roman"）与常见截断笔误（"time" → "Times New Roman"），防止 LibreOffice
// 与 fontconfig 无法匹配字体而回退到超大行高默认字体。
func normalizeCompoundFontName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	if strings.EqualFold(trimmed, "time") {
		return "Times New Roman"
	}
	if !strings.Contains(trimmed, ";") {
		return raw
	}
	parts := strings.Split(trimmed, ";")
	fallback := ""
	for _, p := range parts {
		cand := strings.TrimSpace(p)
		if cand == "" {
			continue
		}
		if canon, ok := physCanonicalFontNames[strings.ToLower(cand)]; ok {
			return canon
		}
		if fallback == "" && !strings.EqualFold(cand, "time") {
			fallback = cand
		}
	}
	if fallback != "" {
		return fallback
	}
	return "Times New Roman"
}

var physFontAttrReplacePattern = regexp.MustCompile(`(\bw:(?:ascii|hAnsi|eastAsia|cs)=")([^"]*)(")`)

// normalizeCompoundFontNamesInXML 扫描 XML 中所有 <w:rFonts .../>（含 <w:txbxContent> 图形文本框）
// 并将复合分号字体名与 "time" 截断笔误归一化为单一标准字体名。
func normalizeCompoundFontNamesInXML(xmlStr string) (string, int) {
	if !strings.Contains(xmlStr, "<w:rFonts") {
		return xmlStr, 0
	}
	changes := 0
	updated := physRFontsTagPattern.ReplaceAllStringFunc(xmlStr, func(tag string) string {
		if !strings.Contains(tag, ";") && !strings.Contains(strings.ToLower(tag), `"time"`) {
			return tag
		}
		return physFontAttrReplacePattern.ReplaceAllStringFunc(tag, func(attr string) string {
			m := physFontAttrReplacePattern.FindStringSubmatch(attr)
			if len(m) != 4 {
				return attr
			}
			norm := normalizeCompoundFontName(m[2])
			if norm == m[2] {
				return attr
			}
			changes++
			return m[1] + norm + m[3]
		})
	})
	return updated, changes
}

var (
	physWspBlockPattern        = regexp.MustCompile(`(?s)<wps:wsp\b.*?</wps:wsp>`)
	physAExtPattern            = regexp.MustCompile(`<a:ext\s+cx="(\d+)"\s+cy="(\d+)"`)
	physWpsBodyPrPattern       = regexp.MustCompile(`(?s)<wps:bodyPr\b[^>]*>.*?</wps:bodyPr>|<wps:bodyPr\b[^>]*/>`)
	physTxbxContentPattern     = regexp.MustCompile(`(?s)(<w:txbxContent\b[^>]*>)(.*?)(</w:txbxContent>)`)
	physTxbxParaPattern        = regexp.MustCompile(`(?s)<w:p\b[^>]*/>|<w:p(?:\s[^>]*)?>.*?</w:p>`)
	physRunSzValPattern        = regexp.MustCompile(`<w:sz\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	physRunSzTagReplacePattern = regexp.MustCompile(`<w:sz\b[^>]*\bw:val="\d+"[^>]*/>`)
	physRunSzCsReplacePattern  = regexp.MustCompile(`<w:szCs\b[^>]*\bw:val="\d+"[^>]*/>`)
	physVTextboxOpenPattern    = regexp.MustCompile(`<v:textbox\b([^>]*)>`)
)

const physNormalizedWpsBodyPr = `<wps:bodyPr lIns="25400" tIns="12700" rIns="25400" bIns="12700" wrap="square" anchor="ctr"><a:normAutofit/></wps:bodyPr>`

func visualCharWidth(text string) float64 {
	var total float64
	for _, r := range text {
		if r == '\r' || r == '\n' {
			continue
		}
		if r <= 0x7f {
			total += 0.58
			continue
		}
		if unicode.IsSpace(r) {
			total += 0.35
			continue
		}
		total += 1.02
	}
	return total
}

func estimateFlowchartLines(visChars []float64, pt, availW float64) int {
	if pt <= 0 || availW <= 0 {
		return len(visChars)
	}
	total := 0
	effectiveSingleW := availW * 0.94
	// 多行中文折行存在标点避头尾换行损耗，需采用更保守的有效行宽避免末字溢出压线
	effectiveMultiW := availW * 0.86
	for _, vc := range visChars {
		if vc <= 0 {
			total++
			continue
		}
		need := vc * pt
		if need <= effectiveSingleW {
			total++
			continue
		}
		lines := int(math.Ceil(need / effectiveMultiW))
		if lines < 2 {
			lines = 2
		}
		total += lines
	}
	return total
}

func pickFlowchartFontPt(visChars []float64, curPt, availW, availH float64) (float64, int) {
	if curPt <= 0 {
		curPt = 10.5
	}
	bestPt := curPt
	bestLines := estimateFlowchartLines(visChars, curPt, availW)
	for pt := curPt; pt >= 6.5; pt -= 0.5 {
		lines := estimateFlowchartLines(visChars, pt, availW)
		linePt := pt * 1.16
		bestPt = pt
		bestLines = lines
		if float64(lines)*linePt <= availH*0.92 {
			return pt, lines
		}
	}
	return bestPt, bestLines
}

// normalizeFlowchartTextboxesInDocumentXML 对流程图/绘图组合框中的 <wps:wsp> 文本框执行
// 几何保真防裁切归一化：紧收内边距至 2pt/1pt、垂直居中、开启 normAutofit、按真实几何容量
// 计算紧缩精确行距并在原字号确实溢出时最小必要下调字号；零文字改动、零坐标改动、零节点增删。
func normalizeFlowchartTextboxesInDocumentXML(docXML string) (string, int) {
	if !strings.Contains(docXML, "<wps:wsp") && !strings.Contains(docXML, "<v:textbox") {
		return docXML, 0
	}
	changes := 0
	updated := physWspBlockPattern.ReplaceAllStringFunc(docXML, func(wsp string) string {
		if !strings.Contains(wsp, "<wps:txbx") || !strings.Contains(wsp, "</w:txbxContent>") {
			return wsp
		}
		extM := physAExtPattern.FindStringSubmatch(wsp)
		if len(extM) != 3 {
			return wsp
		}
		cx, err1 := strconv.ParseInt(extM[1], 10, 64)
		cy, err2 := strconv.ParseInt(extM[2], 10, 64)
		if err1 != nil || err2 != nil || cx <= 0 || cy <= 0 {
			return wsp
		}
		cxPt := float64(cx) / 12700.0
		cyPt := float64(cy) / 12700.0
		// 仅处理典型流程图方框范围，避开整页正文大文本框与极小图标装饰框
		if cxPt < 40 || cxPt > 420 || cyPt < 14 || cyPt > 260 {
			return wsp
		}

		availW := cxPt - 4.0
		availH := cyPt - 2.0
		nextWsp := wsp
		wspChanged := false

		if bodyM := physWpsBodyPrPattern.FindString(nextWsp); bodyM != "" && bodyM != physNormalizedWpsBodyPr {
			nextWsp = physWpsBodyPrPattern.ReplaceAllStringFunc(nextWsp, func(old string) string {
				if old != physNormalizedWpsBodyPr {
					return physNormalizedWpsBodyPr
				}
				return old
			})
			wspChanged = true
		}

		nextWsp = physTxbxContentPattern.ReplaceAllStringFunc(nextWsp, func(block string) string {
			m := physTxbxContentPattern.FindStringSubmatch(block)
			if len(m) != 4 {
				return block
			}
			inner := m[2]
			paras := physTxbxParaPattern.FindAllString(inner, -1)
			if len(paras) == 0 {
				return block
			}

			var nonEmptyVis []float64
			maxHalfPt := 0
			for _, p := range paras {
				plain := strings.TrimSpace(paragraphPlainText(p))
				if plain == "" {
					continue
				}
				nonEmptyVis = append(nonEmptyVis, visualCharWidth(plain))
				for _, sm := range physRunSzValPattern.FindAllStringSubmatch(p, -1) {
					if v, e := strconv.Atoi(sm[1]); e == nil && v > maxHalfPt {
						maxHalfPt = v
					}
				}
			}
			if len(nonEmptyVis) == 0 {
				return block
			}
			curPt := 10.5
			if maxHalfPt > 0 {
				curPt = float64(maxHalfPt) / 2.0
			}
			targetPt, totalLines := pickFlowchartFontPt(nonEmptyVis, curPt, availW, availH)
			shrink := targetPt < curPt-0.01
			targetHalfPt := int(math.Round(targetPt * 2.0))
			targetLineTwips := int(math.Round(targetPt * 1.16 * 20.0))
			if targetLineTwips < 140 {
				targetLineTwips = 140
			}
			align := "left"
			if len(nonEmptyVis) == 1 && totalLines == 1 {
				align = "center"
			}

			innerNext := physTxbxParaPattern.ReplaceAllStringFunc(inner, func(p string) string {
				plain := strings.TrimSpace(paragraphPlainText(p))
				hasMediaOrMath := strings.Contains(p, "<w:drawing") || strings.Contains(p, "<w:pict") || strings.Contains(p, "<w:object") || strings.Contains(p, "<m:oMath")
				if plain == "" && !hasMediaOrMath {
					// 保留空段落节点（零删除），仅压紧高度消除多余空白占位
					patched, _ := applyLegacyParagraphSpec(p, ooxmlpatch.ParagraphPropertiesSpec{
						BeforeTwips:    0,
						BeforeTwipsSet: true,
						AfterTwips:     0,
						AfterTwipsSet:  true,
						LineTwips:      20,
						LineRule:       "exact",
					})
					patched = physRunSzTagReplacePattern.ReplaceAllString(patched, `<w:sz w:val="2"/>`)
					patched = physRunSzCsReplacePattern.ReplaceAllString(patched, `<w:szCs w:val="2"/>`)
					return patched
				}
				patched, _ := applyLegacyParagraphSpec(p, ooxmlpatch.ParagraphPropertiesSpec{
					Alignment:         align,
					BeforeTwips:       0,
					BeforeTwipsSet:    true,
					AfterTwips:        0,
					AfterTwipsSet:     true,
					LineTwips:         targetLineTwips,
					LineRule:          "exact",
					FirstLineTwips:    0,
					FirstLineTwipsSet: true,
					FirstLineChars:    0,
					FirstLineCharsSet: true,
					LeftTwips:         0,
					LeftTwipsSet:      true,
					RightTwips:        0,
					RightTwipsSet:     true,
				})
				if shrink {
					szTag := fmt.Sprintf(`<w:sz w:val="%d"/>`, targetHalfPt)
					szCsTag := fmt.Sprintf(`<w:szCs w:val="%d"/>`, targetHalfPt)
					patched = physRunSzTagReplacePattern.ReplaceAllString(patched, szTag)
					patched = physRunSzCsReplacePattern.ReplaceAllString(patched, szCsTag)
				}
				return patched
			})
			if innerNext != inner {
				wspChanged = true
				return m[1] + innerNext + m[3]
			}
			return block
		})

		if wspChanged {
			changes++
		}
		return nextWsp
	})

	// 同步为 <mc:Fallback> 中的 <v:textbox> 补充紧收内边距（仅在未显式声明 inset 时）
	updated = physVTextboxOpenPattern.ReplaceAllStringFunc(updated, func(tag string) string {
		if strings.Contains(tag, "inset=") {
			return tag
		}
		changes++
		return strings.TrimSuffix(tag, ">") + ` inset="2pt,1pt,2pt,1pt">`
	})
	return updated, changes
}

// sanitizeDocDefaultsFontsInStylesXML 仅清洗 word/styles.xml 中 docDefaults/rPrDefault 的占位字体与主题槽，
// 绝对不修改 pPrDefault 或任何命名样式，防止影响段落缩进继承链。
func sanitizeDocDefaultsFontsInStylesXML(stylesXML string, profile *templateprofile.Profile) (string, bool) {
	if strings.TrimSpace(stylesXML) == "" || profile == nil {
		return stylesXML, false
	}
	bodyRule, ok := resolveTemplateProfileStyle(profile.Styles, "body")
	if !ok {
		return stylesXML, false
	}
	wantEA := strings.TrimSpace(bodyRule.FontEastAsia)
	wantASCII := strings.TrimSpace(bodyRule.FontASCII)
	wantHAnsi := strings.TrimSpace(bodyRule.FontHAnsi)
	if wantEA == "" && wantASCII == "" && wantHAnsi == "" {
		return stylesXML, false
	}

	ddLoc := physDocDefaultsBlockPattern.FindStringIndex(stylesXML)
	if ddLoc == nil {
		return stylesXML, false
	}
	ddBlock := stylesXML[ddLoc[0]:ddLoc[1]]
	rdLoc := physRPrDefaultBlockPattern.FindStringIndex(ddBlock)
	if rdLoc == nil {
		return stylesXML, false
	}
	rdBlock := ddBlock[rdLoc[0]:rdLoc[1]]
	rfLoc := physRFontsTagPattern.FindStringIndex(rdBlock)
	if rfLoc == nil {
		return stylesXML, false
	}
	rfTag := rdBlock[rfLoc[0]:rfLoc[1]]

	attrs := map[string]string{}
	var order []string
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(rfTag, -1) {
		if len(m) == 3 {
			attrs[m[1]] = m[2]
			order = append(order, m[1])
		}
	}
	changed := false
	updateSlot := func(slot, themeSlot, want string) {
		if want == "" {
			return
		}
		cur := attrs[slot]
		_, hasTheme := attrs[themeSlot]
		if physPlaceholderFonts[strings.ToLower(strings.TrimSpace(cur))] || hasTheme {
			if cur != want || hasTheme {
				if _, exists := attrs[slot]; !exists {
					order = append(order, slot)
				}
				attrs[slot] = want
				delete(attrs, themeSlot)
				changed = true
			}
		}
	}
	updateSlot("w:eastAsia", "w:eastAsiaTheme", wantEA)
	updateSlot("w:ascii", "w:asciiTheme", wantASCII)
	updateSlot("w:hAnsi", "w:hAnsiTheme", wantHAnsi)
	if !changed {
		return stylesXML, false
	}

	var out strings.Builder
	out.WriteString("<w:rFonts")
	for _, k := range order {
		if v, ok := attrs[k]; ok {
			fmt.Fprintf(&out, ` %s="%s"`, k, v)
		}
	}
	out.WriteString("/>")
	newRD := rdBlock[:rfLoc[0]] + out.String() + rdBlock[rfLoc[1]:]
	newDD := ddBlock[:rdLoc[0]] + newRD + ddBlock[rdLoc[1]:]
	return stylesXML[:ddLoc[0]] + newDD + stylesXML[ddLoc[1]:], true
}
