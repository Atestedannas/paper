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
	"unicode"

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
	alignCaptionLinePattern    = regexp.MustCompile(`^\s*(续)?(图|表)\s*(\d+)\s*[-.．—–]\s*(\d+)(?:\s*(.*))?$`)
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
				if len(m) != 6 {
					return vis, false
				}
				contPrefix, kind, chap, seq, rest := m[1], m[2], m[3], m[4], strings.TrimSpace(m[5])
				baseLabel := kind + chap + wantSep + seq
				targetLabel := contPrefix + baseLabel
				targetLine := targetLabel
				if rest != "" {
					targetLine = targetLabel + " " + rest
				}
				rewrittenCaptionTargets[kind+"|"+chap+"|"+seq] = baseLabel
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

type paraTextSlice struct {
	tagStart  int
	tagEnd    int
	text      string
	runeStart int
	runeEnd   int
	rPrCanon  string
	bmEpoch   int
}

type runeEdit struct {
	oldStart int
	oldEnd   int
	newRunes []rune
}

// rewriteSimpleParagraphPreservingBookmarks 在不含复杂域/公式/图片/脚注/超链接/修订/批注/内容控件的段落上，
// 通过就地 <w:t> 最小编辑块替换更新可见文本：
// - 100% 原字节保留所有未改动 Run 及其局部 <w:rPr>（斜体刊名、加粗关键词前缀等）；
// - 100% 原地保留全部 <w:bookmarkStart>/<w:bookmarkEnd> 位置；
// - 若某个编辑块横跨不同 <w:rPr> 或书签边界，fail-closed 跳过整段修改，绝不压平混排样式或破坏书签范围。
func rewriteSimpleParagraphPreservingBookmarks(paraXML string, transform func(visible string) (string, bool)) (string, string, string, bool) {
	for _, blocked := range []string{
		"<w:fldChar",
		"<w:instrText",
		"<w:fldSimple",
		"<m:oMath",
		"<w:drawing",
		"<w:pict",
		"<w:footnoteReference",
		"<w:endnoteReference",
		"<w:numPr",
		"<w:hyperlink",
		"<w:ins ",
		"<w:ins>",
		"<w:del ",
		"<w:del>",
		"<w:commentRange",
		"<w:commentReference",
		"<w:sdt",
	} {
		if strings.Contains(paraXML, blocked) {
			return paraXML, "", "", false
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(paraXML), "</w:p>") {
		return paraXML, "", "", false
	}

	decoder := xml.NewDecoder(strings.NewReader(paraXML))
	var (
		depth    int
		bmEpoch  int
		inRun    bool
		runDepth int
		runRPr   string
		slices   []paraTextSlice

		capturingRPr  bool
		rPrStart      int
		rPrDepth      int
		inT           bool
		tStart        int
		tDepth        int
		tBuf          strings.Builder
		totalRunes    int
		rawTextJoined strings.Builder
	)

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
			if depth == 2 {
				switch el.Name.Local {
				case "r":
					inRun = true
					runDepth = depth
					runRPr = ""
				case "bookmarkStart", "bookmarkEnd":
					bmEpoch++
				}
			} else if inRun && depth == runDepth+1 {
				switch el.Name.Local {
				case "rPr":
					capturingRPr = true
					rPrStart = offsetBefore
					rPrDepth = depth
				case "t":
					inT = true
					tStart = offsetBefore
					tDepth = depth
					tBuf.Reset()
				case "lastRenderedPageBreak":
					// 允许 Word 分页提示标记
				default:
					// 跳过含 Run 内制表符/软换行/回车/符号等非文本子元素的段落，避免丢失语义
					return paraXML, "", "", false
				}
			}
		case xml.CharData:
			if inT {
				tBuf.Write(el)
			}
		case xml.EndElement:
			offsetAfter := int(decoder.InputOffset())
			if capturingRPr && depth == rPrDepth && el.Name.Local == "rPr" {
				runRPr = strings.Join(strings.Fields(paraXML[rPrStart:offsetAfter]), " ")
				capturingRPr = false
			}
			if inT && depth == tDepth && el.Name.Local == "t" {
				txt := tBuf.String()
				rLen := len([]rune(txt))
				slices = append(slices, paraTextSlice{
					tagStart:  tStart,
					tagEnd:    offsetAfter,
					text:      txt,
					runeStart: totalRunes,
					runeEnd:   totalRunes + rLen,
					rPrCanon:  runRPr,
					bmEpoch:   bmEpoch,
				})
				totalRunes += rLen
				rawTextJoined.WriteString(txt)
				inT = false
			}
			if inRun && depth == runDepth && el.Name.Local == "r" {
				inRun = false
			}
			depth--
		}
	}

	if len(slices) == 0 {
		return paraXML, "", "", false
	}
	beforeRaw := rawTextJoined.String()
	beforeVis := strings.TrimSpace(beforeRaw)
	if beforeVis == "" {
		return paraXML, "", "", false
	}
	afterVis, changed := transform(beforeVis)
	afterVis = strings.TrimSpace(afterVis)
	if !changed || afterVis == "" || afterVis == beforeVis {
		return paraXML, "", "", false
	}

	beforeRunes := []rune(beforeRaw)
	// 计算 beforeRaw 中去除前后空白的区间，保留段落外围可能存在的前导/尾随空白
	trimStart := 0
	for trimStart < len(beforeRunes) && unicode.IsSpace(beforeRunes[trimStart]) {
		trimStart++
	}
	trimEnd := len(beforeRunes)
	for trimEnd > trimStart && unicode.IsSpace(beforeRunes[trimEnd-1]) {
		trimEnd--
	}
	afterRunes := make([]rune, 0, trimStart+len([]rune(afterVis))+(len(beforeRunes)-trimEnd))
	afterRunes = append(afterRunes, beforeRunes[:trimStart]...)
	afterRunes = append(afterRunes, []rune(afterVis)...)
	afterRunes = append(afterRunes, beforeRunes[trimEnd:]...)

	edits := computeRuneEdits(beforeRunes, afterRunes)
	if len(edits) == 0 {
		return paraXML, "", "", false
	}

	// 将每条 edit 映射到具体 <w:t> slice；若跨不同 rPr 或书签边界，fail-closed 放弃重写。
	sliceEdits := make([][]runeEdit, len(slices))
	for _, ed := range edits {
		var hitIdx []int
		if ed.oldStart == ed.oldEnd {
			// 纯插入：优先落入包含该偏移的 slice，或贴合前一个 slice 末尾
			pos := ed.oldStart
			target := -1
			for i, s := range slices {
				if pos >= s.runeStart && pos <= s.runeEnd {
					target = i
					// 若正好落在边界，优先与前一 slice 同样式或非空 slice
					if pos == s.runeStart && i > 0 && slices[i-1].runeEnd == pos {
						target = i - 1
					}
					break
				}
			}
			if target < 0 {
				target = len(slices) - 1
			}
			hitIdx = []int{target}
		} else {
			for i, s := range slices {
				if s.runeEnd > ed.oldStart && s.runeStart < ed.oldEnd {
					hitIdx = append(hitIdx, i)
				}
			}
		}
		if len(hitIdx) == 0 {
			return paraXML, "", "", false
		}
		first := slices[hitIdx[0]]
		crossBoundary := false
		for _, idx := range hitIdx[1:] {
			if slices[idx].rPrCanon != first.rPrCanon || slices[idx].bmEpoch != first.bmEpoch {
				crossBoundary = true
				break
			}
		}
		if crossBoundary {
			// 编辑块横跨不同 Run 样式或书签边界时，尝试按未改动字符收紧为同样式子编辑；
			// 若仍涉及跨样式修改实质文本（非空白），则保持 fail-closed 保护局部样式与书签边界。
			trimmedEdits, ok := narrowCrossBoundaryEdit(slices, hitIdx, beforeRunes, ed)
			if !ok {
				return paraXML, "", "", false
			}
			for _, te := range trimmedEdits {
				s := slices[te.sliceIdx]
				sliceEdits[te.sliceIdx] = append(sliceEdits[te.sliceIdx], runeEdit{
					oldStart: te.localStart,
					oldEnd:   te.localEnd,
					newRunes: te.newRunes,
				})
				_ = s
			}
			continue
		}
		for k, idx := range hitIdx {
			s := slices[idx]
			localStart := ed.oldStart - s.runeStart
			if localStart < 0 {
				localStart = 0
			}
			localEnd := ed.oldEnd - s.runeStart
			sLen := s.runeEnd - s.runeStart
			if localEnd > sLen {
				localEnd = sLen
			}
			var repl []rune
			if k == 0 {
				repl = ed.newRunes
			}
			sliceEdits[idx] = append(sliceEdits[idx], runeEdit{
				oldStart: localStart,
				oldEnd:   localEnd,
				newRunes: repl,
			})
		}
	}

	// 按字节偏移逆序就地替换发生变化的 <w:t> 标签
	var out strings.Builder
	type xmlReplacement struct {
		start int
		end   int
		xml   string
	}
	var reps []xmlReplacement
	for i, s := range slices {
		if len(sliceEdits[i]) == 0 {
			continue
		}
		nextText := applyRuneEdits([]rune(s.text), sliceEdits[i])
		if nextText == s.text {
			continue
		}
		reps = append(reps, xmlReplacement{
			start: s.tagStart,
			end:   s.tagEnd,
			xml:   formatWTElement(nextText),
		})
	}
	if len(reps) == 0 {
		return paraXML, "", "", false
	}
	out.Grow(len(paraXML) + 32)
	cursor := 0
	for _, r := range reps {
		out.WriteString(paraXML[cursor:r.start])
		out.WriteString(r.xml)
		cursor = r.end
	}
	out.WriteString(paraXML[cursor:])
	return out.String(), beforeVis, afterVis, true
}

type sliceLocalEdit struct {
	sliceIdx   int
	localStart int
	localEnd   int
	newRunes   []rune
}

// narrowCrossBoundaryEdit 将横跨不同 Run 样式或书签边界的编辑块按未改动字符拆分为同样式子编辑：
// - 若每个涉及改动/插入的字符都仅落在单个样式/书签边界内（例如仅删改标签 run 之后的常规 run 多余空格），
//   则返回切分后的局部编辑；
// - 若存在任何实质非空白替换跨样式边界，或涉及书签边界跨删，则 fail-closed 返回 false。
func narrowCrossBoundaryEdit(slices []paraTextSlice, hitIdx []int, beforeRunes []rune, ed runeEdit) ([]sliceLocalEdit, bool) {
	if len(hitIdx) < 2 {
		return nil, false
	}
	// 仅支持两段相邻样式/书签边界间的纯插入/纯删除（如去除标签后多余空格，或在常规 run 前补空格）
	if len(ed.newRunes) > 0 && ed.oldStart < ed.oldEnd {
		// 替换场景：先尝试剥离仅触及前/后 slice 边界的公共前缀/后缀
		firstSlice := slices[hitIdx[0]]
		lastSlice := slices[hitIdx[len(hitIdx)-1]]
		if len(hitIdx) == 2 && firstSlice.rPrCanon != lastSlice.rPrCanon && firstSlice.bmEpoch == lastSlice.bmEpoch {
			oldSeg := beforeRunes[ed.oldStart:ed.oldEnd]
			// 仅当落在前一 slice 的部分全为空白或与 newRunes 前缀一致时，安全归入后一 slice
			splitOffset := firstSlice.runeEnd - ed.oldStart
			if splitOffset > 0 && splitOffset < len(oldSeg) {
				headOld := oldSeg[:splitOffset]
				tailOld := oldSeg[splitOffset:]
				if len(ed.newRunes) >= len(headOld) && string(headOld) == string(ed.newRunes[:len(headOld)]) {
					return []sliceLocalEdit{{
						sliceIdx:   hitIdx[1],
						localStart: 0,
						localEnd:   len(tailOld),
						newRunes:   ed.newRunes[len(headOld):],
					}}, true
				}
				tailLen := len(tailOld)
				if len(ed.newRunes) >= tailLen && string(tailOld) == string(ed.newRunes[len(ed.newRunes)-tailLen:]) {
					return []sliceLocalEdit{{
						sliceIdx:   hitIdx[0],
						localStart: ed.oldStart - firstSlice.runeStart,
						localEnd:   firstSlice.runeEnd - firstSlice.runeStart,
						newRunes:   ed.newRunes[:len(ed.newRunes)-tailLen],
					}}, true
				}
				// 仅删除前导/尾随空白且保留实质字符在同一 run 内
				if strings.TrimSpace(string(headOld)) == "" && strings.TrimSpace(string(tailOld)) == "" && strings.TrimSpace(string(ed.newRunes)) == "" {
					// 全部都是空白标准化（例如 "：  " -> "："）：清空前一 slice 的多余空白，把目标空白放入后一 slice
					return []sliceLocalEdit{
						{sliceIdx: hitIdx[0], localStart: ed.oldStart - firstSlice.runeStart, localEnd: firstSlice.runeEnd - firstSlice.runeStart, newRunes: nil},
						{sliceIdx: hitIdx[1], localStart: 0, localEnd: len(tailOld), newRunes: ed.newRunes},
					}, true
				}
			}
		}
		return nil, false
	}
	// 纯删除场景：仅当被删字符全部为空白（且同书签 epoch）时允许按 slice 分别清空空白
	if len(ed.newRunes) == 0 && ed.oldStart < ed.oldEnd {
		if strings.TrimSpace(string(beforeRunes[ed.oldStart:ed.oldEnd])) != "" {
			return nil, false
		}
		baseEpoch := slices[hitIdx[0]].bmEpoch
		out := make([]sliceLocalEdit, 0, len(hitIdx))
		for _, idx := range hitIdx {
			s := slices[idx]
			if s.bmEpoch != baseEpoch {
				return nil, false
			}
			ls := ed.oldStart - s.runeStart
			if ls < 0 {
				ls = 0
			}
			le := ed.oldEnd - s.runeStart
			sLen := s.runeEnd - s.runeStart
			if le > sLen {
				le = sLen
			}
			if le > ls {
				out = append(out, sliceLocalEdit{sliceIdx: idx, localStart: ls, localEnd: le, newRunes: nil})
			}
		}
		return out, len(out) > 0
	}
	return nil, false
}

func formatWTElement(text string) string {
	escaped := html.EscapeString(text)
	if text == "" {
		return `<w:t></w:t>`
	}
	if strings.Contains(text, "  ") || strings.HasPrefix(text, " ") || strings.HasSuffix(text, " ") ||
		strings.Contains(text, "\t") || strings.HasPrefix(text, "\u3000") || strings.HasSuffix(text, "\u3000") {
		return `<w:t xml:space="preserve">` + escaped + `</w:t>`
	}
	return `<w:t>` + escaped + `</w:t>`
}

func applyRuneEdits(src []rune, edits []runeEdit) string {
	var out []rune
	cursor := 0
	for _, ed := range edits {
		if ed.oldStart < cursor {
			continue
		}
		out = append(out, src[cursor:ed.oldStart]...)
		out = append(out, ed.newRunes...)
		cursor = ed.oldEnd
	}
	out = append(out, src[cursor:]...)
	return string(out)
}

func computeRuneEdits(before, after []rune) []runeEdit {
	lcp := 0
	for lcp < len(before) && lcp < len(after) && before[lcp] == after[lcp] {
		lcp++
	}
	lcs := 0
	for lcs < len(before)-lcp && lcs < len(after)-lcp && before[len(before)-1-lcs] == after[len(after)-1-lcs] {
		lcs++
	}
	if lcp == len(before) && lcp == len(after) {
		return nil
	}
	midA := before[lcp : len(before)-lcs]
	midB := after[lcp : len(after)-lcs]
	m, n := len(midA), len(midB)
	if m == 0 || n == 0 || m*n > 250000 {
		return []runeEdit{{
			oldStart: lcp,
			oldEnd:   len(before) - lcs,
			newRunes: append([]rune(nil), midB...),
		}}
	}

	// 标准 LCS DP 计算字符级公共锚点，将相邻变动合并为最小连续 runeEdit。
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if midA[i] == midB[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var edits []runeEdit
	i, j := 0, 0
	for i < m || j < n {
		if i < m && j < n && midA[i] == midB[j] {
			i++
			j++
			continue
		}
		startI, startJ := i, j
		for i < m || j < n {
			if i < m && j < n && midA[i] == midB[j] {
				break
			}
			if i < m && (j == n || dp[i+1][j] >= dp[i][j+1]) {
				i++
			} else if j < n {
				j++
			}
		}
		edits = append(edits, runeEdit{
			oldStart: lcp + startI,
			oldEnd:   lcp + i,
			newRunes: append([]rune(nil), midB[startJ:j]...),
		})
	}
	return edits
}
