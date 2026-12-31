package templateapply

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	nativeTOCFieldDetectPattern = regexp.MustCompile(`(?i)<w:instrText\b[^>]*>[^<]*\bTOC\b`)
	nativeBookmarkIDPattern     = regexp.MustCompile(`<w:bookmarkStart\b[^>]*\bw:id="(\d+)"`)
	nativeBookmarkNamePattern   = regexp.MustCompile(`<w:bookmarkStart\b[^>]*\bw:name="([^"]+)"`)
	nativeParaIDAttrPattern     = regexp.MustCompile(`\bw14:paraId="([0-9A-Fa-f]{8})"`)
	nativeOutlineLvlTagPattern  = regexp.MustCompile(`<w:outlineLvl\b[^>]*/>`)
	manualTOCDottedLinePattern  = regexp.MustCompile(`(?:……|\.{3,}|…{2,})\s*[IVXLCDM0-9]+\s*$`)
)

// RebuildManualTOCToNativeField 针对上传论文中“仅有手敲点线假目录或仅有‘目录’空标题、缺少原生 Word TOC 域”的场景，
// 自动按模板提取的 toc_1..3 样式生成标准 Word TOC 域 + PAGEREF 链接 + 正文标题唯一书签与大纲级别，
// 并在 word/settings.xml 写入 <w:updateFields w:val="true"/> 双重兜底；
// 若文档原本已具备原生 TOC 域，则仅补齐 settings.xml 的 updateFields，原样保留既有原生 TOC 结构不作破坏。
func RebuildManualTOCToNativeField(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (int, []roleclassify.Assignment, error) {
	if err := ctx.Err(); err != nil {
		return 0, assignments, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, assignments, err
	}
	docBytes, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, assignments, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := string(docBytes)

	// 无论是否重建目录，只要包含域（TOC / PAGE / NUMPAGES / STYLEREF）均确保开启打开时自动更新域兜底
	settingsUpdated := ensurePackageUpdateFieldsOnOpen(pkg)

	if nativeTOCFieldDetectPattern.MatchString(docXML) && !hasBrokenOrStaleTOCSDT(docXML) {
		syncedXML, synced := syncNativeTOCOutlineLevels(docXML, profile, assignments)
		dirtyXML, dirtyChanged := ensureNativeTOCFieldBeginDirty(syncedXML)
		if dirtyChanged {
			syncedXML = dirtyXML
			synced++
		}
		if synced > 0 && syncedXML != docXML {
			if err := pkg.Set(documentTarget, []byte(syncedXML)); err != nil {
				return 0, assignments, err
			}
			if err := pkg.Write(path); err != nil {
				return 0, assignments, err
			}
			return synced, assignments, nil
		}
		if settingsUpdated {
			if err := pkg.Write(path); err != nil {
				return 0, assignments, err
			}
		}
		return 0, assignments, nil
	}

	rebuiltXML, builtEntries, filteredAssignments, changed := RebuildManualTOCToNativeFieldInXML(docXML, profile, assignments)
	if !changed {
		if settingsUpdated {
			if err := pkg.Write(path); err != nil {
				return 0, assignments, err
			}
		}
		return 0, assignments, nil
	}

	// 确保根节点声明了 w14 命名空间（供生成的条目 w14:paraId 合法解析）
	rebuiltXML = ensureDocumentW14Namespace(rebuiltXML)
	if err := pkg.Set(documentTarget, []byte(rebuiltXML)); err != nil {
		return 0, assignments, err
	}
	ensurePackageUpdateFieldsOnOpen(pkg)
	if err := pkg.Write(path); err != nil {
		return 0, assignments, err
	}
	if _, err := ooxmlpkg.RepairPropertyOrder(path); err != nil {
		return builtEntries, filteredAssignments, err
	}
	return builtEntries, filteredAssignments, nil
}

func ensurePackageUpdateFieldsOnOpen(pkg *ooxmlpkg.DocxPackage) bool {
	if settingsRaw, exists := pkg.Get("word/settings.xml"); exists {
		updated, changed := ooxmlpatch.ApplySettingsProperties(string(settingsRaw), ooxmlpatch.SettingsPropertiesSpec{
			UpdateFieldsOnOpen: true,
		})
		if changed && updated != string(settingsRaw) {
			_ = pkg.Set("word/settings.xml", []byte(updated))
			return true
		}
	}
	return false
}

func ensureDocumentW14Namespace(docXML string) string {
	openIdx := strings.Index(docXML, "<w:document")
	if openIdx < 0 {
		return docXML
	}
	endIdx := strings.Index(docXML[openIdx:], ">")
	if endIdx < 0 {
		return docXML
	}
	if strings.Contains(docXML[openIdx:openIdx+endIdx], `xmlns:w14=`) {
		return docXML
	}
	insertPos := openIdx + endIdx
	return docXML[:insertPos] + ` xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"` + docXML[insertPos:]
}

type nativeTOCHeadingItem struct {
	elemIdx  int
	level    int // 1, 2, 3
	title    string
	anchor   string
	initPage string
}

// RebuildManualTOCToNativeFieldInXML 在内存 document.xml 上将手敲假目录转换为原生 Word TOC 域与书签绑定。
func RebuildManualTOCToNativeFieldInXML(
	docXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, int, []roleclassify.Assignment, bool) {
	if strings.TrimSpace(docXML) == "" {
		return docXML, 0, assignments, false
	}
	if nativeTOCFieldDetectPattern.MatchString(docXML) {
		if !hasBrokenOrStaleTOCSDT(docXML) {
			if updatedTOC, tocChanges := applyLongTOCRightReserveIndentInDocumentXML(docXML, profile); tocChanges > 0 {
				return updatedTOC, tocChanges, assignments, true
			}
			return docXML, 0, assignments, false
		}
		docXML = unwrapBrokenTOCSDT(docXML)
	}
	locs := templateProfileDocElementPattern.FindAllStringIndex(docXML, -1)
	if len(locs) < 2 {
		return docXML, 0, assignments, false
	}

	remapped := remapRoleAssignments(docXML, assignments)
	roleByParaID := map[string]string{}
	roleByIndex := map[int]string{}
	for _, a := range remapped {
		if strings.HasPrefix(strings.ToUpper(a.NodeID), "P:") {
			roleByParaID[strings.ToUpper(a.NodeID)] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	// 定位 toc_title 及其后的手敲目录区间
	tocTitleElemIdx := -1
	for i, loc := range locs {
		elem := docXML[loc[0]:loc[1]]
		if !strings.HasPrefix(elem, "<w:p") {
			continue
		}
		role := lookupElemRole(elem, i, roleByParaID, roleByIndex)
		compact := strings.Join(strings.Fields(paragraphPlainText(elem)), "")
		if role == "toc_title" || compact == "目录" || compact == "目次" {
			tocTitleElemIdx = i
			break
		}
	}
	if tocTitleElemIdx < 0 {
		return docXML, 0, assignments, false
	}

	// 寻找目录区结束位置（遇到第一个正文标题或参考文献/致谢/表格，或不再属于 toc_* / 手敲目录行的段落）
	tocEndElemIdx := tocTitleElemIdx + 1
	removedParaIDs := map[string]bool{}
	for j := tocTitleElemIdx + 1; j < len(locs); j++ {
		elem := docXML[locs[j][0]:locs[j][1]]
		if !strings.HasPrefix(elem, "<w:p") {
			break
		}
		role := lookupElemRole(elem, j, roleByParaID, roleByIndex)
		plain := strings.TrimSpace(paragraphPlainText(elem))
		if role == "toc_entry" || strings.HasPrefix(role, "toc_") || plain == "" || manualTOCDottedLinePattern.MatchString(plain) ||
			strings.Contains(elem, "PAGEREF") || strings.Contains(elem, "<w:hyperlink") || strings.Contains(elem, "<w:fldChar") {
			tocEndElemIdx = j + 1
			if pid := ooxmlpkg.ParagraphParaID(elem); pid != "" {
				removedParaIDs["P:"+strings.ToUpper(pid)] = true
			}
			// 若该段本身携带分节符 sectPr，目录区在此自然结束（分节符会被安全保留）
			if strings.Contains(elem, "<w:sectPr") {
				break
			}
			continue
		}
		if role == "heading_1" || role == "body_start" || role == "references_title" || role == "acknowledgements_title" || role == "appendix_title" {
			break
		}
		break
	}

	// 统计现有最大 bookmark id 和已用 paraId，避免任何 ID 冲突
	maxBmID := 100
	usedAnchors := map[string]bool{}
	for _, m := range nativeBookmarkIDPattern.FindAllStringSubmatch(docXML, -1) {
		if v, err := strconv.Atoi(m[1]); err == nil && v > maxBmID {
			maxBmID = v
		}
	}
	for _, m := range nativeBookmarkNamePattern.FindAllStringSubmatch(docXML, -1) {
		usedAnchors[m[1]] = true
	}
	usedParaIDs := map[string]bool{}
	for _, m := range nativeParaIDAttrPattern.FindAllStringSubmatch(docXML, -1) {
		usedParaIDs[strings.ToUpper(m[1])] = true
	}

	// 收集目录之后的全部 1~3 级标题与参考文献/致谢/附录一级标题
	var headings []nativeTOCHeadingItem
	patchedElements := make([]string, len(locs))
	for i, loc := range locs {
		patchedElements[i] = docXML[loc[0]:loc[1]]
	}

	seq := 0
	for i := tocEndElemIdx; i < len(locs); i++ {
		elem := patchedElements[i]
		if !strings.HasPrefix(elem, "<w:p") {
			continue
		}
		role := lookupElemRole(elem, i, roleByParaID, roleByIndex)
		lvl := 0
		switch role {
		case "heading_1", "body_start", "references_title", "acknowledgements_title", "appendix_title":
			lvl = 1
		case "heading_2":
			lvl = 2
		case "heading_3":
			lvl = 3
		}
		if lvl == 0 {
			continue
		}
		title := strings.TrimSpace(html.UnescapeString(paragraphPlainText(elem)))
		if title == "" {
			continue
		}
		seq++
		anchor := ""
		// 仅复用稳定的非临时唯一书签；过滤 Word/WPS 自动生成的 _GoBack / _Hlk* 易失书签
		var stableBookmarks []string
		for _, bm := range nativeBookmarkNamePattern.FindAllStringSubmatch(elem, -1) {
			name := bm[1]
			if name == "" || name == "_GoBack" || strings.HasPrefix(name, "_Hlk") {
				continue
			}
			stableBookmarks = append(stableBookmarks, name)
		}
		if len(stableBookmarks) == 1 && strings.Contains(elem, "<w:bookmarkEnd") {
			anchor = stableBookmarks[0]
		} else {
			maxBmID++
			anchor = fmt.Sprintf("_TocAuto%04d", seq)
			for usedAnchors[anchor] {
				seq++
				anchor = fmt.Sprintf("_TocAuto%04d", seq)
			}
			usedAnchors[anchor] = true
			elem = injectHeadingBookmarkAndOutline(elem, maxBmID, anchor, lvl-1)
		}
		elem = ensureHeadingOutlineLvlOnly(elem, lvl-1)
		patchedElements[i] = elem
		headings = append(headings, nativeTOCHeadingItem{
			elemIdx:  i,
			level:    lvl,
			title:    title,
			anchor:   anchor,
			initPage: "1",
		})
	}

	if len(headings) == 0 {
		return docXML, 0, assignments, false
	}

	// 构造原生 Word TOC 域段落组 + 保留原手敲目录区间内的任何分节符段落
	tabPos := defaultTOCRightTabTwips(profile)
	var tocBlock strings.Builder
	tocBlock.WriteString(`<w:p><w:r><w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \o "1-3" \h \z \u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`)

	nextHexSeed := 0x0A100001
	allocParaID := func() string {
		for {
			cand := fmt.Sprintf("%08X", nextHexSeed)
			nextHexSeed++
			if !usedParaIDs[cand] {
				usedParaIDs[cand] = true
				return cand
			}
		}
	}

	allowLongTOCReserve := !tocProfileDeclaresRightIndent(profile)
	for _, h := range headings {
		pid := allocParaID()
		pPrXML, rPrXML := buildTOCEntryStyleXML(profile, h.level, tabPos)
		if allowLongTOCReserve && shouldApplyLongTOCRightReserve(h.title, pPrXML, rPrXML, tabPos) {
			pPrXML = setTOCPPrRightReserve(pPrXML, longTOCRightReserveTwips)
		}
		tTag := `<w:t>` + html.EscapeString(h.title) + `</w:t>`
		if strings.Contains(h.title, "  ") || strings.HasPrefix(h.title, " ") || strings.HasSuffix(h.title, " ") {
			tTag = `<w:t xml:space="preserve">` + html.EscapeString(h.title) + `</w:t>`
		}
		tocBlock.WriteString(fmt.Sprintf(
			`<w:p w14:paraId="%s">%s<w:hyperlink w:anchor="%s">`+
				`<w:r>%s%s</w:r>`+
				`<w:r>%s<w:tab/></w:r>`+
				`<w:r><w:fldChar w:fldCharType="begin"/></w:r>`+
				`<w:r><w:instrText xml:space="preserve"> PAGEREF %s \h </w:instrText></w:r>`+
				`<w:r><w:fldChar w:fldCharType="separate"/></w:r>`+
				`<w:r>%s<w:t>%s</w:t></w:r>`+
				`<w:r><w:fldChar w:fldCharType="end"/></w:r>`+
				`</w:hyperlink></w:p>`,
			pid, pPrXML, html.EscapeString(h.anchor),
			rPrXML, tTag,
			rPrXML,
			html.EscapeString(h.anchor),
			rPrXML, h.initPage,
		))
	}
	tocBlock.WriteString(`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)

	// 若目 录标题段自身误带了 sectPr，剥离并迁移到整个目录区尾部（绝不能留在目 录标题上导致目录独占一页）
	var detachedTitleSect string
	if sect := extractInlineSectPrFromPara(patchedElements[tocTitleElemIdx]); sect != "" {
		detachedTitleSect = sect
		patchedElements[tocTitleElemIdx] = inlineSectPrExtractPattern.ReplaceAllString(patchedElements[tocTitleElemIdx], "")
	}

	// 保留被替换区间内携带的 sectPr 分节符（即便后续启用按章动态页眉，也必须保留目录→正文闭合分节符，
	// 防止未走按章分节器或 layout_render_gate 单独重建目录时丢失目录→正文分页边界导致第一章紧贴目录）。
	lastPreservedSect := ""
	if detachedTitleSect != "" {
		lastPreservedSect = detachedTitleSect
	}
	for j := tocTitleElemIdx + 1; j < tocEndElemIdx; j++ {
		if sect := extractInlineSectPrFromPara(patchedElements[j]); sect != "" {
			lastPreservedSect = sect
		}
	}
	if lastPreservedSect != "" {
		tocBlock.WriteString(`<w:p><w:pPr>` + lastPreservedSect + `</w:pPr></w:p>`)
	}

	// 重组完整 document.xml
	var out strings.Builder
	out.Grow(len(docXML) + tocBlock.Len())
	cursor := 0
	for i, loc := range locs {
		if loc[0] > cursor {
			out.WriteString(docXML[cursor:loc[0]])
		}
		switch {
		case i == tocTitleElemIdx:
			out.WriteString(patchedElements[i])
			out.WriteString(tocBlock.String())
		case i > tocTitleElemIdx && i < tocEndElemIdx:
			// 跳过旧手敲假目录行
		default:
			out.WriteString(patchedElements[i])
		}
		cursor = loc[1]
	}
	if cursor < len(docXML) {
		out.WriteString(docXML[cursor:])
	}

	// 过滤掉已移除的手敲假目录旧 Assignment，避免后续 ValidateRoleFormatPlan 查找已删除旧 NodeID
	filtered := make([]roleclassify.Assignment, 0, len(assignments))
	for _, a := range assignments {
		if removedParaIDs[strings.ToUpper(a.NodeID)] {
			continue
		}
		filtered = append(filtered, a)
	}
	return out.String(), len(headings), filtered, true
}

var tocSDTBlockPattern = regexp.MustCompile(`(?s)<w:sdt\b[^>]*>.*?</w:sdt>`)
var tocSDTContentInnerPattern = regexp.MustCompile(`(?s)<w:sdtContent\b[^>]*>(.*?)</w:sdtContent>`)

// hasBrokenOrStaleTOCSDT 检测原稿 <w:sdt> 自动目录是否混入了不属于正文章节的摘要/关键词条目或含无空格旧标题。
func hasBrokenOrStaleTOCSDT(docXML string) bool {
	for _, sdt := range tocSDTBlockPattern.FindAllString(docXML, -1) {
		if !nativeTOCFieldDetectPattern.MatchString(sdt) {
			continue
		}
		plain := paragraphPlainText(sdt)
		compact := strings.Join(strings.Fields(plain), "")
		if strings.Contains(compact, "摘要：") || strings.Contains(compact, "关键词：") ||
			strings.Contains(strings.ToLower(compact), "abstract:") || strings.Contains(strings.ToLower(compact), "keywords:") {
			return true
		}
		if regexp.MustCompile(`\d+\.\d+[\p{Han}]`).MatchString(compact) {
			return true
		}
	}
	return false
}

// unwrapBrokenTOCSDT 将包含过时/错页/错条目目录的 <w:sdt> 拆壳，使其后续区间由原生 TOC 重建器干净重生成。
func unwrapBrokenTOCSDT(docXML string) string {
	return tocSDTBlockPattern.ReplaceAllStringFunc(docXML, func(sdt string) string {
		if !nativeTOCFieldDetectPattern.MatchString(sdt) {
			return sdt
		}
		m := tocSDTContentInnerPattern.FindStringSubmatch(sdt)
		if len(m) != 2 {
			return sdt
		}
		return m[1]
	})
}

func lookupElemRole(elem string, elemIdx int, byParaID map[string]string, byIdx map[int]string) string {
	if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
		if r := byParaID["P:"+strings.ToUpper(id)]; r != "" {
			return r
		}
	}
	return byIdx[elemIdx]
}

var inlineSectPrExtractPattern = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>|<w:sectPr\b[^>]*/>`)

func extractInlineSectPrFromPara(paraXML string) string {
	return inlineSectPrExtractPattern.FindString(paraXML)
}

func injectHeadingBookmarkAndOutline(paraXML string, bmID int, anchor string, outlineLvl int) string {
	openEnd := strings.Index(paraXML, ">")
	closeStart := strings.LastIndex(paraXML, "</w:p>")
	if openEnd < 0 || closeStart <= openEnd {
		return paraXML
	}
	bmStart := fmt.Sprintf(`<w:bookmarkStart w:id="%d" w:name="%s"/>`, bmID, html.EscapeString(anchor))
	bmEnd := fmt.Sprintf(`<w:bookmarkEnd w:id="%d"/>`, bmID)
	inner := paraXML[openEnd+1 : closeStart]
	if pPrLoc := paragraphPropertiesPattern.FindStringIndex(inner); pPrLoc != nil && pPrLoc[0] == 0 {
		rebuilt := paraXML[:openEnd+1] + inner[:pPrLoc[1]] + bmStart + inner[pPrLoc[1]:] + bmEnd + paraXML[closeStart:]
		return ensureHeadingOutlineLvlOnly(rebuilt, outlineLvl)
	}
	rebuilt := paraXML[:openEnd+1] + bmStart + inner + bmEnd + paraXML[closeStart:]
	return ensureHeadingOutlineLvlOnly(rebuilt, outlineLvl)
}

func ensureHeadingOutlineLvlOnly(paraXML string, outlineLvl int) string {
	if outlineLvl < 0 || outlineLvl > 8 {
		return paraXML
	}
	tag := fmt.Sprintf(`<w:outlineLvl w:val="%d"/>`, outlineLvl)
	if pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML); pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		body := nativeOutlineLvlTagPattern.ReplaceAllString(elementInnerBody(pPr, "w:pPr"), "")
		// 若有 sectPr，outlineLvl 置于 sectPr 之前以符合 CT_PPr 顺序
		if sectIdx := strings.Index(body, "<w:sectPr"); sectIdx >= 0 {
			body = body[:sectIdx] + tag + body[sectIdx:]
		} else {
			body += tag
		}
		return paraXML[:pPrLoc[0]] + `<w:pPr>` + body + `</w:pPr>` + paraXML[pPrLoc[1]:]
	}
	openEnd := strings.Index(paraXML, ">")
	if openEnd < 0 {
		return paraXML
	}
	return paraXML[:openEnd+1] + `<w:pPr>` + tag + `</w:pPr>` + paraXML[openEnd+1:]
}

func defaultTOCRightTabTwips(profile *templateprofile.Profile) int {
	if profile == nil {
		return 8306
	}
	w := tablePrintableWidthTwips(profile.PageSetup)
	if w > 0 {
		return w
	}
	return 8306
}

func buildTOCEntryStyleXML(profile *templateprofile.Profile, level int, tabPos int) (string, string) {
	eastAsia := "宋体"
	ascii := "Times New Roman"
	csFont := "Times New Roman"
	sz := "24" // 小四 12pt
	szCs := ""
	hasExplicitSzCs := false
	line := "400"
	lineRule := "exact"
	jc := "both"
	bold := false
	var (
		leftChars         int
		hasLeftChars      bool
		leftTwips         string
		hasLeftTwips      bool
		rightChars        string
		hasRightChars     bool
		rightTwips        string
		hasRightTwips     bool
		firstLineChars    string
		hasFirstLineChars bool
		firstLineTwips    string
		hasFirstLineTwips bool
		widowControlSet   bool
		widowControl      bool
		keepLinesSet      bool
		keepLines         bool
		beforeTwips       string
		afterTwips        string
		beforeLines       string
		afterLines        string
	)

	if profile != nil {
		hasExplicitCS := false
		applyTOCStyleRule := func(raw templateprofile.StyleRule, allowIndent bool) {
			rule, _ := templateprofile.ExecutableStyle(raw)
			if rule.FontEastAsia != "" {
				eastAsia = rule.FontEastAsia
			}
			if rule.FontASCII != "" {
				ascii = rule.FontASCII
				if !hasExplicitCS {
					csFont = rule.FontASCII
				}
			}
			if rule.FontCS != "" {
				csFont = rule.FontCS
				hasExplicitCS = true
			}
			if rule.FontSizeHalfPt != "" {
				sz = rule.FontSizeHalfPt
			}
			if rule.ComplexSizeHalfPt != "" {
				szCs = rule.ComplexSizeHalfPt
				hasExplicitSzCs = true
			}
			if rule.Line != "" {
				line = rule.Line
				if rule.LineRule != "" {
					lineRule = rule.LineRule
				} else {
					lineRule = "auto"
				}
			}
			if rule.Alignment != "" && rule.Alignment != "distribute" && rule.Alignment != "center" {
				jc = rule.Alignment
			}
			if rule.BoldSet {
				bold = rule.Bold
			}
			if rule.WidowControlSet {
				widowControlSet = true
				widowControl = rule.WidowControl
			}
			if rule.KeepLinesSet {
				keepLinesSet = true
				keepLines = rule.KeepLines
			}
			if rule.BeforeTwips != "" {
				beforeTwips = rule.BeforeTwips
			}
			if rule.AfterTwips != "" {
				afterTwips = rule.AfterTwips
			}
			if rule.BeforeLines != "" {
				beforeLines = rule.BeforeLines
			}
			if rule.AfterLines != "" {
				afterLines = rule.AfterLines
			}
			if allowIndent {
				if rule.LeftChars != "" {
					if v, err := strconv.Atoi(rule.LeftChars); err == nil && v >= 0 {
						leftChars = v
						hasLeftChars = true
						if rule.LeftTwips != "" {
							leftTwips = rule.LeftTwips
							hasLeftTwips = true
						} else {
							leftTwips = ""
							hasLeftTwips = false
						}
					}
				} else if rule.LeftTwips != "" {
					leftTwips = rule.LeftTwips
					hasLeftTwips = true
					leftChars = 0
					hasLeftChars = false
				}
				if rule.RightChars != "" {
					rightChars = rule.RightChars
					hasRightChars = true
					if rule.RightTwips != "" {
						rightTwips = rule.RightTwips
						hasRightTwips = true
					} else {
						rightTwips = ""
						hasRightTwips = false
					}
				} else if rule.RightTwips != "" {
					rightTwips = rule.RightTwips
					hasRightTwips = true
					rightChars = ""
					hasRightChars = false
				}
				if rule.FirstLineChars != "" {
					firstLineChars = rule.FirstLineChars
					hasFirstLineChars = true
					if rule.FirstLineTwips != "" {
						firstLineTwips = rule.FirstLineTwips
						hasFirstLineTwips = true
					} else {
						firstLineTwips = ""
						hasFirstLineTwips = false
					}
				} else if rule.FirstLineTwips != "" {
					firstLineTwips = rule.FirstLineTwips
					hasFirstLineTwips = true
					firstLineChars = ""
					hasFirstLineChars = false
				}
			}
		}

		// 基础层（字体/字号/行距/对齐/加粗）：从低到高叠加，避免单键只定义字体时落回硬编码默认值 24/400。
		// 注意：来自 body 兜底时绝不允许带入正文的 FirstLineChars="200"。
		for _, baseKey := range []string{"body", "toc_entry", "toc_entry_1", "toc_1"} {
			if rule, ok := profile.Styles[baseKey]; ok {
				applyTOCStyleRule(rule, level == 1 && baseKey != "body")
			}
		}

		// 同级精确层：依次叠加 toc_{level} 与 toc_entry_{level}（level==1 时叠加 toc_entry）。
		exactKeys := []string{fmt.Sprintf("toc_%d", level), fmt.Sprintf("toc_entry_%d", level)}
		if level == 1 {
			exactKeys = append(exactKeys, "toc_entry")
		}
		for _, key := range exactKeys {
			if rule, ok := profile.Styles[key]; ok {
				applyTOCStyleRule(rule, true)
			}
		}
	}

	indXML := ""
	if hasLeftChars || hasLeftTwips || hasRightChars || hasRightTwips || hasFirstLineChars || hasFirstLineTwips {
		var attrs strings.Builder
		if hasLeftChars {
			if leftChars > 0 {
				tw := fmt.Sprintf("%d", leftChars*12/5)
				if hasLeftTwips {
					tw = leftTwips
				}
				fmt.Fprintf(&attrs, ` w:leftChars="%d" w:left="%s"`, leftChars, html.EscapeString(tw))
			} else {
				tw := "0"
				if hasLeftTwips {
					tw = leftTwips
				}
				fmt.Fprintf(&attrs, ` w:leftChars="0" w:left="%s"`, html.EscapeString(tw))
			}
		} else if hasLeftTwips {
			fmt.Fprintf(&attrs, ` w:left="%s"`, html.EscapeString(leftTwips))
		}
		if hasRightChars {
			fmt.Fprintf(&attrs, ` w:rightChars="%s"`, html.EscapeString(rightChars))
			if hasRightTwips {
				fmt.Fprintf(&attrs, ` w:right="%s"`, html.EscapeString(rightTwips))
			}
		} else if hasRightTwips {
			fmt.Fprintf(&attrs, ` w:right="%s"`, html.EscapeString(rightTwips))
		}
		if hasFirstLineChars {
			fmt.Fprintf(&attrs, ` w:firstLineChars="%s"`, html.EscapeString(firstLineChars))
			if hasFirstLineTwips {
				fmt.Fprintf(&attrs, ` w:firstLine="%s"`, html.EscapeString(firstLineTwips))
			}
		} else if hasFirstLineTwips {
			fmt.Fprintf(&attrs, ` w:firstLine="%s"`, html.EscapeString(firstLineTwips))
		}
		indXML = `<w:ind` + attrs.String() + `/>`
	} else if level == 2 {
		indXML = `<w:ind w:leftChars="200" w:left="480"/>`
	} else if level >= 3 {
		indXML = `<w:ind w:leftChars="400" w:left="960"/>`
	}
	var pPrBody strings.Builder
	if keepLinesSet {
		if keepLines {
			pPrBody.WriteString(`<w:keepLines/>`)
		} else {
			pPrBody.WriteString(`<w:keepLines w:val="0"/>`)
		}
	}
	if widowControlSet {
		if widowControl {
			pPrBody.WriteString(`<w:widowControl/>`)
		} else {
			pPrBody.WriteString(`<w:widowControl w:val="0"/>`)
		}
	}
	fmt.Fprintf(&pPrBody, `<w:tabs><w:tab w:val="right" w:leader="dot" w:pos="%d"/></w:tabs>`, tabPos)
	pPrBody.WriteString(`<w:spacing`)
	if beforeTwips != "" {
		fmt.Fprintf(&pPrBody, ` w:before="%s"`, html.EscapeString(beforeTwips))
	}
	if beforeLines != "" {
		fmt.Fprintf(&pPrBody, ` w:beforeLines="%s"`, html.EscapeString(beforeLines))
	}
	if afterTwips != "" {
		fmt.Fprintf(&pPrBody, ` w:after="%s"`, html.EscapeString(afterTwips))
	}
	if afterLines != "" {
		fmt.Fprintf(&pPrBody, ` w:afterLines="%s"`, html.EscapeString(afterLines))
	}
	fmt.Fprintf(&pPrBody, ` w:line="%s" w:lineRule="%s"/>`, html.EscapeString(line), html.EscapeString(lineRule))
	pPrBody.WriteString(indXML)
	fmt.Fprintf(&pPrBody, `<w:jc w:val="%s"/>`, html.EscapeString(jc))
	pPrXML := `<w:pPr>` + pPrBody.String() + `</w:pPr>`

	finalSzCs := sz
	if hasExplicitSzCs {
		finalSzCs = szCs
	}
	bXML := ""
	if bold {
		bXML = `<w:b/>`
	}
	rPrXML := fmt.Sprintf(
		`<w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="%s" w:cs="%s"/>%s<w:sz w:val="%s"/><w:szCs w:val="%s"/></w:rPr>`,
		html.EscapeString(ascii), html.EscapeString(ascii), html.EscapeString(eastAsia), html.EscapeString(csFont), bXML, html.EscapeString(sz), html.EscapeString(finalSzCs),
	)
	return pPrXML, rPrXML
}

// syncNativeTOCOutlineLevels 在文档已存在原生 TOC 域且未损坏的路径上同步校正大纲级别：
// 1. 为 1..4 级标题及需要收录的无编号一级标题（参考文献/致谢/附录）补齐精确 <w:outlineLvl w:val="0..3"/>；
// 2. 为正文/题注/参考文献条目等非标题段清除误标的大纲级别（写入 w:val="9"），避免 Word/LibreOffice 更新目录后吸入杂项；
// 3. 完全幂等：二次运行变更数为 0。
func syncNativeTOCOutlineLevels(docXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, int) {
	if strings.TrimSpace(docXML) == "" || len(assignments) == 0 {
		return docXML, 0
	}
	locs := templateProfileDocElementPattern.FindAllStringIndex(docXML, -1)
	if len(locs) == 0 {
		return docXML, 0
	}
	remapped := remapRoleAssignments(docXML, assignments)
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
	maxLevel := 3
	if profile != nil && len(profile.RulePack.HeadingLevels) >= 4 {
		maxLevel = 4
	}
	changed := 0
	var out strings.Builder
	out.Grow(len(docXML) + 64)
	cursor := 0
	for idx, loc := range locs {
		elem := docXML[loc[0]:loc[1]]
		if !strings.HasPrefix(elem, "<w:p") || strings.Contains(elem, "<w:fldChar") || strings.Contains(elem, "<w:instrText") {
			continue
		}
		role := ""
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			role = roleByParaID["P:"+strings.ToUpper(id)]
		}
		if role == "" {
			role = roleByIndex[idx]
		}
		if role == "" {
			continue
		}
		next := elem
		if lvl, ok := desiredOutlineLevelForRole(role); ok && lvl < maxLevel {
			wantTag := fmt.Sprintf(`<w:outlineLvl w:val="%d"/>`, lvl)
			if !strings.Contains(elem, wantTag) {
				next, _ = applyLegacyParagraphSpec(elem, ooxmlpatch.ParagraphPropertiesSpec{OutlineLevel: lvl, OutlineLevelSet: true})
			}
		} else if isNonHeadingBodyLikeRole(role) && paragraphHasHeadingOutlineLeak(elem) {
			next, _ = applyLegacyParagraphSpec(elem, ooxmlpatch.ParagraphPropertiesSpec{OutlineLevel: 9, OutlineLevelSet: true})
		}
		if next != elem {
			out.WriteString(docXML[cursor:loc[0]])
			out.WriteString(next)
			cursor = loc[1]
			changed++
		}
	}
	if changed == 0 {
		return docXML, 0
	}
	out.WriteString(docXML[cursor:])
	return out.String(), changed
}

var nativeTOCDirtyBeginPattern = regexp.MustCompile(`(?is)(<w:fldChar\b[^>]*w:fldCharType="begin")([^>]*/>)(\s*</w:r>\s*<w:r\b[^>]*>(?:<w:rPr>.*?</w:rPr>)?<w:instrText\b[^>]*>[^<]*\bTOC\b)`)

// ensureNativeTOCFieldBeginDirty 确保文档中既有原生 TOC 域的 begin 节点带有 w:dirty="true"，
// 保障 Word / WPS 打开时自动更新目录页码而非停留于原稿陈旧缓存。
func ensureNativeTOCFieldBeginDirty(docXML string) (string, bool) {
	if !nativeTOCFieldDetectPattern.MatchString(docXML) {
		return docXML, false
	}
	changed := false
	updated := nativeTOCDirtyBeginPattern.ReplaceAllStringFunc(docXML, func(match string) string {
		sub := nativeTOCDirtyBeginPattern.FindStringSubmatch(match)
		if len(sub) != 4 {
			return match
		}
		if strings.Contains(sub[1], "w:dirty=") || strings.Contains(sub[2], "w:dirty=") {
			return match
		}
		changed = true
		return sub[1] + ` w:dirty="true"` + sub[2] + sub[3]
	})
	return updated, changed
}
