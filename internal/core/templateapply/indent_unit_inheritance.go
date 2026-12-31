package templateapply

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	inheritStyleBlockPattern    = regexp.MustCompile(`(?s)<w:style\b[^>]*?(?:/>|>.*?</w:style>)`)
	inheritStyleIDAttrPattern   = regexp.MustCompile(`\bw:styleId="([^"]+)"`)
	inheritStyleTypeAttrPattern = regexp.MustCompile(`\bw:type="([^"]+)"`)
	inheritStyleDefAttrPattern  = regexp.MustCompile(`\bw:default="(?:1|true|on)"`)
	inheritBasedOnPattern       = regexp.MustCompile(`<w:basedOn\b[^>]*\bw:val="([^"]+)"[^>]*/>`)
	inheritPStylePattern        = regexp.MustCompile(`<w:pStyle\b[^>]*\bw:val="([^"]+)"[^>]*/?>`)
	inheritNumIDPattern         = regexp.MustCompile(`<w:numId\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	inheritIlvlPattern          = regexp.MustCompile(`<w:ilvl\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	inheritPPrBlockPattern      = regexp.MustCompile(`(?s)<w:pPr\b[^>]*>.*?</w:pPr>|<w:pPr\b[^>]*/>`)
	inheritRPrBlockPattern      = regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>|<w:rPr\b[^>]*/>`)
	inheritDocDefaultsPattern   = regexp.MustCompile(`(?s)<w:docDefaults\b[^>]*>.*?</w:docDefaults>`)
	inheritAbstractNumPattern   = regexp.MustCompile(`(?s)<w:abstractNum\b[^>]*\bw:abstractNumId="(\d+)"[^>]*>.*?</w:abstractNum>`)
	inheritNumInstancePattern   = regexp.MustCompile(`(?s)<w:num\b[^>]*\bw:numId="(\d+)"[^>]*>.*?</w:num>`)
	inheritAbsRefPattern        = regexp.MustCompile(`<w:abstractNumId\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	inheritLvlPattern           = regexp.MustCompile(`(?s)<w:lvl\b[^>]*\bw:ilvl="(\d+)"[^>]*>.*?</w:lvl>`)
)

// styleNumberingIndex 封装 word/styles.xml 的样式块与 basedOn 继承链，用于统一解析段落直接或样式继承的列表编号。
type styleNumberingIndex struct {
	styleBlocks      map[string]string
	basedOn          map[string]string
	defaultParaStyle string
}

func parseStyleNumberingIndex(stylesXML string) styleNumberingIndex {
	idx := styleNumberingIndex{
		styleBlocks: map[string]string{},
		basedOn:     map[string]string{},
	}
	if strings.TrimSpace(stylesXML) == "" {
		return idx
	}
	for _, blk := range inheritStyleBlockPattern.FindAllString(stylesXML, -1) {
		idM := inheritStyleIDAttrPattern.FindStringSubmatch(blk)
		if len(idM) != 2 {
			continue
		}
		id := idM[1]
		idx.styleBlocks[id] = blk
		if bm := inheritBasedOnPattern.FindStringSubmatch(blk); len(bm) == 2 {
			idx.basedOn[id] = bm[1]
		}
		if idx.defaultParaStyle == "" && strings.Contains(blk, `w:type="paragraph"`) && inheritStyleDefAttrPattern.MatchString(blk) {
			idx.defaultParaStyle = id
		}
	}
	return idx
}

// resolveParaNumRef 严格按 OOXML 语义解析段落生效的 (numId, ilvl)：
// 1. 优先读段落直接 <w:pPr>/<w:numPr>；若显式声明 numId="0"，直接返回 ("0", "")，不再回退样式继承；
// 2. 否则提取 pStyle（或默认段落样式）沿 basedOn 链向上查找首个声明了 <w:numPr>/<w:numId> 的样式块。
func (idx styleNumberingIndex) resolveParaNumRef(paraXML string) (string, string) {
	pPr := directParaPPr(paraXML)
	if pPr != "" {
		if numPr := rolePlanNumPrBlockPattern.FindString(pPr); numPr != "" {
			if numID, ilvl := extractParaNumRef(numPr); numID != "" {
				if numID == "0" {
					return "0", ""
				}
				return numID, ilvl
			}
		}
	}
	if len(idx.styleBlocks) == 0 {
		return "", ""
	}
	sid := idx.defaultParaStyle
	if pPr != "" {
		if pm := inheritPStylePattern.FindStringSubmatch(pPr); len(pm) == 2 {
			sid = pm[1]
		}
	}
	seen := map[string]bool{}
	for cur := sid; cur != "" && !seen[cur]; cur = idx.basedOn[cur] {
		seen[cur] = true
		stBlk, ok := idx.styleBlocks[cur]
		if !ok {
			continue
		}
		stPPr := inheritPPrBlockPattern.FindString(stBlk)
		if stPPr == "" {
			continue
		}
		if numPr := rolePlanNumPrBlockPattern.FindString(stPPr); numPr != "" {
			if numID, ilvl := extractParaNumRef(numPr); numID != "" {
				if numID == "0" {
					return "0", ""
				}
				return numID, ilvl
			}
		}
	}
	return "", ""
}

func (idx styleNumberingIndex) hasActiveListNumbering(paraXML string) bool {
	numID, _ := idx.resolveParaNumRef(paraXML)
	numID = strings.TrimSpace(numID)
	return numID != "" && numID != "0"
}

// normalizeInheritedIndentUnitsInPackage 消除学生原稿 word/styles.xml 或 word/numbering.xml 中
// 继承的 *Chars 缩进属性对模板物理 Twips 缩进规则的覆盖，保证 ValidateRoleFormatPlan 与 CheckRoleFormatPlan 一致通过。
func normalizeInheritedIndentUnitsInPackage(
	pkg *ooxmlpkg.DocxPackage,
	documentXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
	mutate bool,
) (string, int) {
	if pkg == nil || profile == nil || len(assignments) == 0 {
		return documentXML, 0
	}
	stylesBytes, hasStyles := pkg.Get("word/styles.xml")
	stylesXML := string(stylesBytes)
	numberingBytes, hasNumbering := pkg.Get("word/numbering.xml")
	numberingXML := string(numberingBytes)

	remapped := remapRoleAssignments(documentXML, assignments)
	plan := BuildRoleFormatPlan(profile, remapped)
	byID := make(map[string]FormatPlanItem, len(remapped))
	byIndex := make(map[int]FormatPlanItem, len(remapped))
	for i, a := range remapped {
		if i >= len(plan) {
			break
		}
		byID[strings.ToUpper(a.NodeID)] = plan[i]
		if a.Trusted || plan[i].PreserveRunSemantics {
			byIndex[a.Index] = plan[i]
		}
	}

	styleNumIdx := parseStyleNumberingIndex(stylesXML)
	styleBlocks := styleNumIdx.styleBlocks
	basedOn := styleNumIdx.basedOn
	defaultParaStyle := styleNumIdx.defaultParaStyle

	elements := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	paraStripAttrs := map[int]map[string]bool{}
	paraStyleID := map[int]string{}
	paraNumRef := map[int][2]string{}
	styleMustKeepAttr := map[string]map[string]bool{}
	numMustKeepAttr := map[string]map[string]bool{}

	markKeepStyleChain := func(sid string, strip map[string]bool) {
		seen := map[string]bool{}
		for cur := sid; cur != "" && !seen[cur]; cur = basedOn[cur] {
			seen[cur] = true
			if styleMustKeepAttr[cur] == nil {
				styleMustKeepAttr[cur] = map[string]bool{}
			}
			for _, attr := range []string{"w:leftChars", "w:rightChars", "w:hangingChars", "w:firstLineChars"} {
				if !strip[attr] {
					styleMustKeepAttr[cur][attr] = true
				}
			}
		}
	}

	for idx, loc := range elements {
		elem := documentXML[loc[0]:loc[1]]
		if !strings.HasPrefix(elem, "<w:p") {
			continue
		}
		sid := defaultParaStyle
		if pm := inheritPStylePattern.FindStringSubmatch(directParaPPr(elem)); len(pm) == 2 {
			sid = pm[1]
		}
		paraStyleID[idx] = sid

		numID, ilvl := styleNumIdx.resolveParaNumRef(elem)
		if numID != "" && numID != "0" {
			if ilvl == "" {
				ilvl = "0"
			}
			paraNumRef[idx] = [2]string{numID, ilvl}
		}

		item, ok := byIndex[idx]
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			if stable, found := byID["P:"+strings.ToUpper(id)]; found {
				item, ok = stable, true
			}
		}
		var strip map[string]bool
		if ok && item.Apply && item.RuleKey != "" {
			if rule, found := rolePlanStyleRule(profile, item.Role, item.RuleKey); found {
				if item.ParagraphOnly {
					rule = templateprofile.FormulaParagraphStyle(rule)
				}
				if item.PreserveRunSemantics {
					rule = mixedBodyRuleForReason(rule, item.ReviewReason)
				}
				if isListIndentProtectedRole(item.Role) && styleNumIdx.hasActiveListNumbering(elem) {
					rule = stripIndentFieldsForListParagraph(rule)
				}
				rule, _ = templateprofile.ExecutableStyle(rule)
				strip = conflictingCharsAttrsForRule(rule)
			}
		}
		if len(strip) > 0 {
			paraStripAttrs[idx] = strip
		}
		markKeepStyleChain(sid, strip)
		if ref, hasNum := paraNumRef[idx]; hasNum {
			key := ref[0] + ":" + ref[1]
			if numMustKeepAttr[key] == nil {
				numMustKeepAttr[key] = map[string]bool{}
			}
			for _, attr := range []string{"w:leftChars", "w:rightChars", "w:hangingChars", "w:firstLineChars"} {
				if !strip[attr] {
					numMustKeepAttr[key][attr] = true
				}
			}
		}
	}

	if len(paraStripAttrs) == 0 {
		return documentXML, 0
	}

	changes := 0

	// 1. 直接剥离非共享样式自身 pPr/ind 上的冲突 *Chars 属性
	styleDirty := false
	styleStripPlan := map[string]map[string]bool{}
	for idx, strip := range paraStripAttrs {
		sid := paraStyleID[idx]
		seen := map[string]bool{}
		for cur := sid; cur != "" && !seen[cur]; cur = basedOn[cur] {
			seen[cur] = true
			for attr := range strip {
				if !styleMustKeepAttr[cur][attr] {
					if styleStripPlan[cur] == nil {
						styleStripPlan[cur] = map[string]bool{}
					}
					styleStripPlan[cur][attr] = true
				}
			}
		}
	}

	if hasStyles && len(styleStripPlan) > 0 {
		newStylesXML := inheritStyleBlockPattern.ReplaceAllStringFunc(stylesXML, func(blk string) string {
			idM := inheritStyleIDAttrPattern.FindStringSubmatch(blk)
			if len(idM) != 2 {
				return blk
			}
			strip := styleStripPlan[idM[1]]
			if len(strip) == 0 {
				return blk
			}
			updated := stripCharsAttrsFromStyleBlock(blk, strip)
			if updated != blk {
				styleDirty = true
				changes++
				styleBlocks[idM[1]] = updated
			}
			return updated
		})
		if styleDirty {
			stylesXML = newStylesXML
		}
	}

	// 2. 若仍受共享祖先样式（如 Normal）或 docDefaults 上无法直接修改的 *Chars 约束，则为相关段落派生独立样式
	docDefStrip := collectDocDefaultsCharsAttrs(stylesXML)
	derivedCache := map[string]string{}
	var newDerivedBlocks []string
	usedStyleIDs := map[string]bool{}
	for id := range styleBlocks {
		usedStyleIDs[id] = true
	}

	type paraReplace struct {
		start int
		end   int
		text  string
	}
	var docReplacements []paraReplace

	// 按下标顺序处理段落，确保派生样式顺序稳定
	var sortedIdx []int
	for idx := range paraStripAttrs {
		sortedIdx = append(sortedIdx, idx)
	}
	sort.Ints(sortedIdx)

	for _, idx := range sortedIdx {
		strip := paraStripAttrs[idx]
		sid := paraStyleID[idx]
		conflictAttrs := findInheritedCharsConflict(sid, styleBlocks, basedOn, docDefStrip, strip)
		if len(conflictAttrs) == 0 {
			continue
		}
		sort.Strings(conflictAttrs)
		cacheKey := sid + "|" + strings.Join(conflictAttrs, ",")
		derivedID, ok := derivedCache[cacheKey]
		if !ok && hasStyles {
			baseName := sid
			if baseName == "" {
				baseName = "Normal"
			}
			cand := baseName + "_Twips"
			for n := 2; usedStyleIDs[cand]; n++ {
				cand = fmt.Sprintf("%s_Twips_%d", baseName, n)
			}
			usedStyleIDs[cand] = true
			derivedID = cand
			derivedCache[cacheKey] = derivedID
			derivedBlk := buildDerivedFlatStyleBlock(derivedID, sid, styleBlocks, basedOn, stylesXML, strip)
			newDerivedBlocks = append(newDerivedBlocks, derivedBlk)
		}
		if derivedID != "" {
			loc := elements[idx]
			origPara := documentXML[loc[0]:loc[1]]
			patchedPara := setParagraphStyleID(origPara, derivedID)
			if patchedPara != origPara {
				docReplacements = append(docReplacements, paraReplace{start: loc[0], end: loc[1], text: patchedPara})
				changes++
			}
		}
	}

	if len(newDerivedBlocks) > 0 && hasStyles {
		if closeIdx := strings.LastIndex(stylesXML, "</w:styles>"); closeIdx >= 0 {
			stylesXML = stylesXML[:closeIdx] + strings.Join(newDerivedBlocks, "") + stylesXML[closeIdx:]
			styleDirty = true
			changes++
		}
	}

	if len(docReplacements) > 0 {
		for i := len(docReplacements) - 1; i >= 0; i-- {
			r := docReplacements[i]
			documentXML = documentXML[:r.start] + r.text + documentXML[r.end:]
		}
	}

	// 3. 清理 numbering.xml 中非共享 lvl 携带的冲突 *Chars
	numberingDirty := false
	if hasNumbering && len(paraNumRef) > 0 {
		numToAbs := map[string]string{}
		for _, m := range inheritNumInstancePattern.FindAllStringSubmatch(numberingXML, -1) {
			if am := inheritAbsRefPattern.FindStringSubmatch(m[0]); len(am) == 2 {
				numToAbs[m[1]] = am[1]
			}
		}
		absStripByKey := map[string]map[string]bool{}
		for idx, strip := range paraStripAttrs {
			ref, ok := paraNumRef[idx]
			if !ok {
				continue
			}
			key := ref[0] + ":" + ref[1]
			absID := numToAbs[ref[0]]
			if absID == "" {
				continue
			}
			absKey := absID + ":" + ref[1]
			for attr := range strip {
				if !numMustKeepAttr[key][attr] {
					if absStripByKey[absKey] == nil {
						absStripByKey[absKey] = map[string]bool{}
					}
					absStripByKey[absKey][attr] = true
				}
			}
		}
		if len(absStripByKey) > 0 {
			newNumberingXML := inheritAbstractNumPattern.ReplaceAllStringFunc(numberingXML, func(absBlk string) string {
				am := inheritAbstractNumPattern.FindStringSubmatch(absBlk)
				if len(am) != 2 {
					return absBlk
				}
				absID := am[1]
				return inheritLvlPattern.ReplaceAllStringFunc(absBlk, func(lvlBlk string) string {
					lm := inheritLvlPattern.FindStringSubmatch(lvlBlk)
					if len(lm) != 2 {
						return lvlBlk
					}
					strip := absStripByKey[absID+":"+lm[1]]
					if len(strip) == 0 {
						return lvlBlk
					}
					updated := stripCharsAttrsFromContainerPPr(lvlBlk, strip)
					if updated != lvlBlk {
						numberingDirty = true
						changes++
					}
					return updated
				})
			})
			if numberingDirty {
				numberingXML = newNumberingXML
			}
		}
	}

	if mutate {
		if styleDirty {
			_ = pkg.Set("word/styles.xml", []byte(stylesXML))
		}
		if numberingDirty {
			_ = pkg.Set("word/numbering.xml", []byte(numberingXML))
		}
	}
	return documentXML, changes
}

func conflictingCharsAttrsForRule(rule templateprofile.StyleRule) map[string]bool {
	out := map[string]bool{}
	if rule.LeftTwips != "" && rule.LeftChars == "" {
		out["w:leftChars"] = true
	}
	if rule.RightTwips != "" && rule.RightChars == "" {
		out["w:rightChars"] = true
	}
	if rule.HangingTwips != "" && rule.HangingChars == "" {
		out["w:hangingChars"] = true
		out["w:firstLineChars"] = true
	}
	if rule.FirstLineTwips != "" && rule.FirstLineChars == "" && rule.HangingChars == "" && rule.HangingTwips == "" {
		out["w:firstLineChars"] = true
		out["w:hangingChars"] = true
	}
	return out
}

func directParaPPr(paraXML string) string {
	start, end, ok := ooxmlpkg.LegacyParagraphTargetRange(paraXML)
	if ok {
		paraXML = paraXML[start:end]
	}
	loc := inheritPPrBlockPattern.FindStringIndex(paraXML)
	if loc == nil {
		return ""
	}
	return paraXML[loc[0]:loc[1]]
}

func extractParaNumRef(xmlBlock string) (string, string) {
	nm := inheritNumIDPattern.FindStringSubmatch(xmlBlock)
	if len(nm) != 2 {
		return "", ""
	}
	im := inheritIlvlPattern.FindStringSubmatch(xmlBlock)
	ilvl := "0"
	if len(im) == 2 {
		ilvl = im[1]
	}
	return nm[1], ilvl
}

func stripCharsAttrsFromStyleBlock(styleBlk string, strip map[string]bool) string {
	return stripCharsAttrsFromContainerPPr(styleBlk, strip)
}

func stripCharsAttrsFromContainerPPr(xmlBlk string, strip map[string]bool) string {
	return inheritPPrBlockPattern.ReplaceAllStringFunc(xmlBlk, func(pPr string) string {
		return indentPattern.ReplaceAllStringFunc(pPr, func(ind string) string {
			next := ind
			for attr := range strip {
				pat := regexp.MustCompile(`\s+` + regexp.QuoteMeta(attr) + `="[^"]*"`)
				next = pat.ReplaceAllString(next, "")
			}
			// 若只剩下空 <w:ind/>，移除之
			trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(next, "<w:ind"), "/>"))
			if trimmed == "" {
				return ""
			}
			return next
		})
	})
}

func collectDocDefaultsCharsAttrs(stylesXML string) map[string]bool {
	out := map[string]bool{}
	docDef := inheritDocDefaultsPattern.FindString(stylesXML)
	if docDef == "" {
		return out
	}
	for _, attr := range []string{"w:leftChars", "w:rightChars", "w:hangingChars", "w:firstLineChars"} {
		if strings.Contains(docDef, attr+`=`) {
			out[attr] = true
		}
	}
	return out
}

func findInheritedCharsConflict(
	sid string,
	styleBlocks map[string]string,
	basedOn map[string]string,
	docDefChars map[string]bool,
	strip map[string]bool,
) []string {
	found := map[string]bool{}
	for attr := range strip {
		if docDefChars[attr] {
			found[attr] = true
		}
	}
	seen := map[string]bool{}
	for cur := sid; cur != "" && !seen[cur]; cur = basedOn[cur] {
		seen[cur] = true
		blk := styleBlocks[cur]
		if blk == "" {
			continue
		}
		pPr := inheritPPrBlockPattern.FindString(blk)
		ind := indentPattern.FindString(pPr)
		if ind == "" {
			continue
		}
		for attr := range strip {
			if strings.Contains(ind, attr+`=`) {
				found[attr] = true
			}
		}
	}
	out := make([]string, 0, len(found))
	for attr := range found {
		out = append(out, attr)
	}
	return out
}

func buildDerivedFlatStyleBlock(
	derivedID string,
	leafID string,
	styleBlocks map[string]string,
	basedOn map[string]string,
	stylesXML string,
	strip map[string]bool,
) string {
	// 收集基于 leafID 的整条继承链（从根到叶子）
	var chain []string
	seen := map[string]bool{}
	for cur := leafID; cur != "" && !seen[cur]; cur = basedOn[cur] {
		seen[cur] = true
		chain = append(chain, cur)
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}

	var pPrInner, rPrInner strings.Builder
	docDef := inheritDocDefaultsPattern.FindString(stylesXML)
	if docDef != "" {
		if dp := inheritPPrBlockPattern.FindString(docDef); dp != "" {
			pPrInner.WriteString(innerElementContent(stripCharsAttrsFromContainerPPr(dp, strip)))
		}
		if dr := inheritRPrBlockPattern.FindString(docDef); dr != "" {
			rPrInner.WriteString(innerElementContent(dr))
		}
	}
	for _, cid := range chain {
		blk := styleBlocks[cid]
		if blk == "" {
			continue
		}
		for _, pPr := range inheritPPrBlockPattern.FindAllString(blk, -1) {
			pPrInner.WriteString(innerElementContent(stripCharsAttrsFromContainerPPr(pPr, strip)))
		}
		// 跳过 pPr 内嵌的 rPr，只提取 style 级 rPr
		blkNoPPr := inheritPPrBlockPattern.ReplaceAllString(blk, "")
		for _, rPr := range inheritRPrBlockPattern.FindAllString(blkNoPPr, -1) {
			rPrInner.WriteString(innerElementContent(rPr))
		}
	}
	// 移除可能引入冲突的默认 w:*Chars 继承（当完全展平且无 basedOn 时，Word 还会继承 docDefaults！
	// 因此对于在 docDefaults 中存在的冲突属性，我们在派生样式 <w:ind> 里不做保留或用 direct twips 覆盖即可）
	pPrXML := ""
	if s := strings.TrimSpace(pPrInner.String()); s != "" {
		rawPPr := "<w:pPr>" + s + "</w:pPr>"
		if ordered, _, err := ooxmlpkg.RepairPropertyBlock([]byte(rawPPr), "pPr"); err == nil {
			pPrXML = string(ordered)
		} else {
			pPrXML = rawPPr
		}
	}
	rPrXML := ""
	if s := strings.TrimSpace(rPrInner.String()); s != "" {
		rawRPr := "<w:rPr>" + s + "</w:rPr>"
		if ordered, _, err := ooxmlpkg.RepairPropertyBlock([]byte(rawRPr), "rPr"); err == nil {
			rPrXML = string(ordered)
		} else {
			rPrXML = rawRPr
		}
	}
	return fmt.Sprintf(`<w:style w:type="paragraph" w:styleId="%s"><w:name w:val="%s"/>%s%s</w:style>`,
		html.EscapeString(derivedID), html.EscapeString(derivedID), pPrXML, rPrXML)
}

func innerElementContent(elem string) string {
	open := strings.Index(elem, ">")
	close := strings.LastIndex(elem, "</")
	if open < 0 || close <= open || strings.HasSuffix(elem[:open+1], "/>") {
		return ""
	}
	return elem[open+1 : close]
}

func setParagraphStyleID(paraXML, styleID string) string {
	start, end, ok := ooxmlpkg.LegacyParagraphTargetRange(paraXML)
	if !ok {
		start, end = 0, len(paraXML)
	}
	seg := paraXML[start:end]
	pStyleTag := fmt.Sprintf(`<w:pStyle w:val="%s"/>`, html.EscapeString(styleID))
	if pPrLoc := inheritPPrBlockPattern.FindStringIndex(seg); pPrLoc != nil {
		pPr := seg[pPrLoc[0]:pPrLoc[1]]
		if strings.HasSuffix(pPr, "/>") {
			pPr = "<w:pPr>" + pStyleTag + "</w:pPr>"
		} else if inheritPStylePattern.MatchString(pPr) {
			pPr = inheritPStylePattern.ReplaceAllString(pPr, pStyleTag)
		} else {
			pPr = strings.Replace(pPr, "<w:pPr>", "<w:pPr>"+pStyleTag, 1)
		}
		if ordered, _, err := ooxmlpkg.RepairPropertyBlock([]byte(pPr), "pPr"); err == nil {
			pPr = string(ordered)
		}
		seg = seg[:pPrLoc[0]] + pPr + seg[pPrLoc[1]:]
		return paraXML[:start] + seg + paraXML[end:]
	}
	open := strings.Index(seg, ">")
	if open < 0 {
		return paraXML
	}
	seg = seg[:open+1] + "<w:pPr>" + pStyleTag + "</w:pPr>" + seg[open+1:]
	return paraXML[:start] + seg + paraXML[end:]
}
