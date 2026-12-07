package templateapply

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// NumberingRewrite 记录按模板规则执行的标题/题注编号规范化、双字标题间隔或正文交叉引用同步明细。
type NumberingRewrite struct {
	Before string `json:"before"`
	After  string `json:"after"`
	Reason string `json:"reason"`
}

var (
	alignChapterHeadingPattern = regexp.MustCompile(`^(?:第\s*([0-9]+|[一二三四五六七八九十百]+)\s*章|([0-9]+)(?:[、.．]|\s+))\s*(\S.*)$`)
	alignCaptionLinePattern    = regexp.MustCompile(`^\s*(图|表)\s*(\d+)\s*[-.．—–]\s*(\d+)(?:\s*(.*))?$`)
	alignInlineRefPattern      = regexp.MustCompile(`(图|表)\s*(\d+)\s*([-.．—–])\s*(\d+)(?:\s+([\p{Han}]))?`)
	alignSimpleTextTagPattern  = regexp.MustCompile(`(?s)<w:t(?:\s+[^>]*)?>(.*?)</w:t>`)
)

// ApplyTemplateNumberingAndCaptionAlignment 严格依据从上传模板 .docx 动态提取出的规则（零硬编码）执行：
// 1. 双字居中大标题间隔对齐（如模板要求 TwoCharTitleSpaced=true 时：“摘要” -> “摘  要”）；
// 2. 一级标题编号格式对齐（如模板要求 decimal_space 时：“第一章 绪论” -> “1 绪论”；或反之）；
// 3. 图表题注编号分隔符对齐（如模板要求 "." 时：“图3-1 架构图” -> “图3.1 架构图”）并同步更新全文正文引用；
// 返回完整受控重写账本供内容保全验证门禁精确核验放行。
func ApplyTemplateNumberingAndCaptionAlignment(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) ([]NumberingRewrite, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return nil, fmt.Errorf("missing %s", documentTarget)
	}
	updated, rewrites := AlignNumberingAndCaptionsInDocumentXML(string(content), profile, assignments)
	if len(rewrites) == 0 || updated == string(content) {
		return nil, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return nil, err
	}
	if err := pkg.Write(path); err != nil {
		return nil, err
	}
	return rewrites, nil
}

// AlignNumberingAndCaptionsInDocumentXML 在内存 XML 上按模板要求对齐双字标题、章节编号、题注分隔符与正文交叉引用。
func AlignNumberingAndCaptionsInDocumentXML(
	documentXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, []NumberingRewrite) {
	if profile == nil || strings.TrimSpace(documentXML) == "" {
		return documentXML, nil
	}
	wantSep := strings.TrimSpace(profile.RulePack.CaptionSeparator)
	wantH1 := strings.TrimSpace(profile.RulePack.Heading1StylePattern)
	wantTwoCharSpaced := profile.RulePack.TwoCharTitleSpaced

	if wantSep != "." && wantSep != "-" {
		wantSep = ""
	}
	if wantSep == "" && wantH1 == "" && !wantTwoCharSpaced {
		return documentXML, nil
	}

	remapped := remapRoleAssignments(documentXML, assignments)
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

	var rewrites []NumberingRewrite
	rewrittenCaptionTargets := map[string]string{} // e.g. "图|3|1" -> "图3.1"

	// 第一遍：对齐双字居中标题、一级章节标题与图表题注
	elemIdx := -1
	stage1XML := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		role := ""
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			role = roleByParaID["P:"+strings.ToUpper(id)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}

		// 1. 双字居中大标题间隔字符对齐（默认 2 空格，或遵循模板如字间空 6 格）
		if wantTwoCharSpaced && (role == "abstract_cn" || role == "abstract_title" || role == "toc_title" || role == "acknowledgements_title") {
			gapCount := profile.RulePack.TwoCharTitleSpaces
			if gapCount <= 0 {
				gapCount = 2
			}
			gap := strings.Repeat(" ", gapCount)
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, func(vis string) (string, bool) {
				switch strings.Join(strings.Fields(vis), "") {
				case "摘要":
					want := "摘" + gap + "要"
					if strings.TrimSpace(vis) != want {
						return want, true
					}
				case "目录":
					want := "目" + gap + "录"
					if strings.TrimSpace(vis) != want {
						return want, true
					}
				case "目次":
					want := "目" + gap + "次"
					if strings.TrimSpace(vis) != want {
						return want, true
					}
				case "致谢":
					want := "致" + gap + "谢"
					if strings.TrimSpace(vis) != want {
						return want, true
					}
				case "谢辞":
					want := "谢" + gap + "辞"
					if strings.TrimSpace(vis) != want {
						return want, true
					}
				}
				return vis, false
			}); ok {
				rewrites = append(rewrites, NumberingRewrite{
					Before: before, After: after, Reason: "template_two_char_title_spacing",
				})
				return next
			}
		}

		// 2. 一级章节标题编号样式对齐
		if wantH1 != "" && (role == "heading_1" || role == "body_start") {
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, func(vis string) (string, bool) {
				return transformHeading1ByTemplatePattern(vis, wantH1)
			}); ok {
				rewrites = append(rewrites, NumberingRewrite{
					Before: before, After: after, Reason: "template_heading1_numbering:" + wantH1,
				})
				return next
			}
		}

		// 3. 图表题注分隔符对齐
		if wantSep != "" && (role == "table_caption" || role == "figure_caption" || looksLikeStandaloneManualCaption(elem, role)) {
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, func(vis string) (string, bool) {
				m := alignCaptionLinePattern.FindStringSubmatch(strings.TrimSpace(vis))
				if len(m) != 5 {
					return vis, false
				}
				kind, chap, seq, rest := m[1], m[2], m[3], strings.TrimSpace(m[4])
				targetLabel := kind + chap + wantSep + seq
				targetLine := targetLabel
				if rest != "" {
					targetLine = targetLabel + " " + rest
				}
				rewrittenCaptionTargets[kind+"|"+chap+"|"+seq] = targetLabel
				if strings.TrimSpace(vis) == targetLine {
					return vis, false
				}
				return targetLine, true
			}); ok {
				rewrites = append(rewrites, NumberingRewrite{
					Before: before, After: after, Reason: "template_caption_separator:" + wantSep,
				})
				return next
			}
		}
		return elem
	})

	if wantSep == "" || len(rewrittenCaptionTargets) == 0 {
		return stage1XML, rewrites
	}

	// 第二遍：将正文中对上述已存在图表题注的交叉引用（如“见图3-1”、“如表 2-1 所示”）无损同步为模板格式（“见图3.1”、“如表2.1所示”）
	elemIdx = -1
	stage2XML := templateProfileDocElementPattern.ReplaceAllStringFunc(stage1XML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		if strings.Contains(elem, "<w:fldChar") || strings.Contains(elem, "<w:instrText") {
			return elem
		}
		role := ""
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			role = roleByParaID["P:"+strings.ToUpper(id)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}
		if role == "table_caption" || role == "figure_caption" || strings.HasPrefix(role, "toc_") {
			return elem
		}
		beforeVisible := strings.TrimSpace(paragraphPlainText(elem))
		if beforeVisible == "" || !alignInlineRefPattern.MatchString(beforeVisible) {
			return elem
		}
		paraChanged := false
		nextElem := alignSimpleTextTagPattern.ReplaceAllStringFunc(elem, func(tTag string) string {
			sub := alignSimpleTextTagPattern.FindStringSubmatch(tTag)
			if len(sub) != 2 {
				return tTag
			}
			decoded := html.UnescapeString(sub[1])
			replaced := alignInlineRefPattern.ReplaceAllStringFunc(decoded, func(refMatch string) string {
				parts := alignInlineRefPattern.FindStringSubmatch(refMatch)
				if len(parts) != 6 {
					return refMatch
				}
				key := parts[1] + "|" + parts[2] + "|" + parts[4]
				if targetLabel, exists := rewrittenCaptionTargets[key]; exists {
					outLabel := targetLabel + parts[5]
					if refMatch != outLabel {
						paraChanged = true
						return outLabel
					}
				}
				return refMatch
			})
			if replaced == decoded {
				return tTag
			}
			escaped := html.EscapeString(replaced)
			if strings.HasPrefix(replaced, " ") || strings.HasSuffix(replaced, " ") {
				return `<w:t xml:space="preserve">` + escaped + `</w:t>`
			}
			return `<w:t>` + escaped + `</w:t>`
		})
		if paraChanged {
			afterVisible := strings.TrimSpace(paragraphPlainText(nextElem))
			if beforeVisible != afterVisible {
				rewrites = append(rewrites, NumberingRewrite{
					Before: beforeVisible, After: afterVisible, Reason: "template_caption_crossref_sync:" + wantSep,
				})
				return nextElem
			}
		}
		// 兜底处理跨 <w:t> 切分的引用（例如 "见表 " + "4-1" 位于两个 run 中），按字符映射原地写回对应 <w:t> 避免合并 run 丢失上标/下标
		if updatedPara, replacedWhole, changed := replaceCrossRunInlineCaptionRefs(elem, rewrittenCaptionTargets); changed {
			rewrites = append(rewrites, NumberingRewrite{
				Before: beforeVisible, After: replacedWhole, Reason: "template_caption_crossref_sync:" + wantSep,
			})
			return updatedPara
		}
		return elem
	})

	return stage2XML, rewrites
}

func replaceCrossRunInlineCaptionRefs(paraXML string, rewrittenTargets map[string]string) (string, string, bool) {
	if len(rewrittenTargets) == 0 || strings.Contains(paraXML, "<w:drawing") || strings.Contains(paraXML, "<w:pict") || strings.Contains(paraXML, "<m:oMath") {
		return paraXML, "", false
	}
	matches := alignSimpleTextTagPattern.FindAllStringSubmatchIndex(paraXML, -1)
	if len(matches) < 2 {
		return paraXML, "", false
	}
	segs := make([]string, len(matches))
	var concat strings.Builder
	for i, loc := range matches {
		decoded := html.UnescapeString(paraXML[loc[2]:loc[3]])
		segs[i] = decoded
		concat.WriteString(decoded)
	}
	concatStr := concat.String()
	type spanRepl struct {
		start int
		end   int
		val   string
	}
	var reps []spanRepl
	for _, m := range alignInlineRefPattern.FindAllStringSubmatchIndex(concatStr, -1) {
		if len(m) != 12 {
			continue
		}
		key := concatStr[m[2]:m[3]] + "|" + concatStr[m[4]:m[5]] + "|" + concatStr[m[8]:m[9]]
		targetLabel, exists := rewrittenTargets[key]
		if !exists {
			continue
		}
		suffix := ""
		if m[10] >= 0 && m[11] >= m[10] {
			suffix = concatStr[m[10]:m[11]]
		}
		outLabel := targetLabel + suffix
		if concatStr[m[0]:m[1]] != outLabel {
			reps = append(reps, spanRepl{start: m[0], end: m[1], val: outLabel})
		}
	}
	if len(reps) == 0 {
		return paraXML, "", false
	}

	outSegs := make([]strings.Builder, len(segs))
	repIdx, p := 0, 0
	for k, seg := range segs {
		for i := 0; i < len(seg); {
			for repIdx < len(reps) && reps[repIdx].end <= p {
				repIdx++
			}
			if repIdx < len(reps) && p >= reps[repIdx].start && p < reps[repIdx].end {
				if p == reps[repIdx].start {
					outSegs[k].WriteString(reps[repIdx].val)
				}
				skip := reps[repIdx].end - p
				if rem := len(seg) - i; skip > rem {
					skip = rem
				}
				i += skip
				p += skip
				continue
			}
			nextStop := len(seg)
			if repIdx < len(reps) && reps[repIdx].start > p && reps[repIdx].start-p < nextStop-i {
				nextStop = i + (reps[repIdx].start - p)
			}
			outSegs[k].WriteString(seg[i:nextStop])
			p += nextStop - i
			i = nextStop
		}
	}

	var rebuilt strings.Builder
	rebuilt.Grow(len(paraXML) + 16)
	cursor := 0
	for i, loc := range matches {
		rebuilt.WriteString(paraXML[cursor:loc[0]])
		segVal := outSegs[i].String()
		escaped := html.EscapeString(segVal)
		if strings.HasPrefix(segVal, " ") || strings.HasSuffix(segVal, " ") {
			rebuilt.WriteString(`<w:t xml:space="preserve">` + escaped + `</w:t>`)
		} else {
			rebuilt.WriteString(`<w:t>` + escaped + `</w:t>`)
		}
		cursor = loc[1]
	}
	rebuilt.WriteString(paraXML[cursor:])
	updatedPara := rebuilt.String()
	return updatedPara, strings.TrimSpace(paragraphPlainText(updatedPara)), true
}

func looksLikeStandaloneManualCaption(paraXML, role string) bool {
	if role != "" && role != "body" && role != "unknown" {
		return false
	}
	vis := strings.TrimSpace(paragraphPlainText(paraXML))
	if len([]rune(vis)) > 48 || strings.HasSuffix(vis, "。") || strings.HasSuffix(vis, "；") {
		return false
	}
	return alignCaptionLinePattern.MatchString(vis)
}

func transformHeading1ByTemplatePattern(visible, wantPattern string) (string, bool) {
	trimmed := strings.TrimSpace(visible)
	m := alignChapterHeadingPattern.FindStringSubmatch(trimmed)
	if len(m) != 4 {
		return visible, false
	}
	rawNum := m[1]
	if rawNum == "" {
		rawNum = m[2]
	}
	title := strings.TrimSpace(m[3])
	if title == "" {
		return visible, false
	}
	chapInt := parseChineseOrArabicChapterInt(rawNum)
	if chapInt <= 0 {
		return visible, false
	}

	var target string
	switch wantPattern {
	case "decimal_space":
		target = fmt.Sprintf("%d %s", chapInt, title)
	case "chapter_arabic":
		target = fmt.Sprintf("第%d章 %s", chapInt, title)
	case "chapter_chinese":
		cn := intToChineseChapterNumber(chapInt)
		if cn == "" {
			return visible, false
		}
		target = fmt.Sprintf("第%s章 %s", cn, title)
	default:
		return visible, false
	}
	if trimmed == target {
		return visible, false
	}
	return target, true
}

func parseChineseOrArabicChapterInt(tok string) int {
	tok = strings.TrimSpace(tok)
	if n, err := strconv.Atoi(tok); err == nil && n > 0 {
		return n
	}
	cnMap := map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	runes := []rune(tok)
	if len(runes) == 1 {
		if runes[0] == '十' {
			return 10
		}
		return cnMap[runes[0]]
	}
	if len(runes) == 2 && runes[0] == '十' {
		return 10 + cnMap[runes[1]]
	}
	if len(runes) == 2 && runes[1] == '十' {
		return cnMap[runes[0]] * 10
	}
	if len(runes) == 3 && runes[1] == '十' {
		return cnMap[runes[0]]*10 + cnMap[runes[2]]
	}
	return 0
}

func intToChineseChapterNumber(n int) string {
	digits := []string{"", "一", "二", "三", "四", "五", "六", "七", "八", "九"}
	switch {
	case n >= 1 && n <= 9:
		return digits[n]
	case n == 10:
		return "十"
	case n > 10 && n < 20:
		return "十" + digits[n%10]
	case n >= 20 && n < 100:
		if n%10 == 0 {
			return digits[n/10] + "十"
		}
		return digits[n/10] + "十" + digits[n%10]
	default:
		return ""
	}
}

// rewriteSimpleParagraphPreservingBookmarks 在不含复杂域/公式/图片/脚注的普通标题或题注段落上，
// 100% 保留段落开闭标签（含 w14:paraId）、<w:pPr>、全部 <w:bookmarkStart>/<w:bookmarkEnd> 与首个文本 Run 的 <w:rPr>，
// 安全地将可见文本更新为 transform 返回的新文本。
func rewriteSimpleParagraphPreservingBookmarks(paraXML string, transform func(visible string) (string, bool)) (string, string, string, bool) {
	for _, blocked := range []string{"<w:fldChar", "<w:instrText", "<w:fldSimple", "<m:oMath", "<w:drawing", "<w:pict", "<w:footnoteReference", "<w:endnoteReference", "<w:numPr"} {
		if strings.Contains(paraXML, blocked) {
			return paraXML, "", "", false
		}
	}
	beforeVis := strings.TrimSpace(paragraphPlainText(paraXML))
	if beforeVis == "" {
		return paraXML, "", "", false
	}
	afterVis, changed := transform(beforeVis)
	if !changed || strings.TrimSpace(afterVis) == "" || strings.TrimSpace(afterVis) == beforeVis {
		return paraXML, "", "", false
	}

	// 验证段落结构合法且提取 pPr、书签标签与首个有效 rPr
	decoder := xml.NewDecoder(strings.NewReader(paraXML))
	var (
		depth       int
		openPTagEnd = -1
		pPrRaw      string
		firstRPrRaw string
		bookmarks   []string
	)
	pOpenIdx := strings.Index(paraXML, ">")
	if pOpenIdx < 0 || !strings.HasSuffix(strings.TrimSpace(paraXML), "</w:p>") {
		return paraXML, "", "", false
	}
	openPTagEnd = pOpenIdx + 1

	var elemStart int
	var elemDepth int
	var elemLocal string
	for {
		offsetBefore := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return paraXML, "", "", false
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 && (el.Name.Local == "pPr" || el.Name.Local == "bookmarkStart" || el.Name.Local == "bookmarkEnd") {
				elemStart = offsetBefore
				elemDepth = depth
				elemLocal = el.Name.Local
			} else if depth == 3 && el.Name.Local == "rPr" && firstRPrRaw == "" {
				elemStart = offsetBefore
				elemDepth = depth
				elemLocal = "rPr"
			}
		case xml.EndElement:
			if elemLocal != "" && depth == elemDepth && el.Name.Local == elemLocal {
				offsetAfter := int(decoder.InputOffset())
				frag := paraXML[elemStart:offsetAfter]
				switch elemLocal {
				case "pPr":
					pPrRaw = frag
				case "rPr":
					if firstRPrRaw == "" {
						firstRPrRaw = frag
					}
				case "bookmarkStart", "bookmarkEnd":
					bookmarks = append(bookmarks, frag)
				}
				elemLocal = ""
			}
			depth--
		}
	}

	var startBookmarks, endBookmarks strings.Builder
	for _, bm := range bookmarks {
		if strings.Contains(bm, "bookmarkStart") {
			startBookmarks.WriteString(bm)
		} else {
			endBookmarks.WriteString(bm)
		}
	}

	escaped := html.EscapeString(afterVis)
	tTag := `<w:t>` + escaped + `</w:t>`
	if strings.Contains(afterVis, "  ") || strings.HasPrefix(afterVis, " ") || strings.HasSuffix(afterVis, " ") {
		tTag = `<w:t xml:space="preserve">` + escaped + `</w:t>`
	}

	rebuilt := paraXML[:openPTagEnd] +
		pPrRaw +
		startBookmarks.String() +
		`<w:r>` + firstRPrRaw + tTag + `</w:r>` +
		endBookmarks.String() +
		`</w:p>`
	return rebuilt, beforeVis, strings.TrimSpace(afterVis), true
}
