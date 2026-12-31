package templateapply

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"strconv"
)

var (
	circledNoteCharPattern        = regexp.MustCompile(`[\x{2460}-\x{2473}]+`)
	bracketCitationPattern        = regexp.MustCompile(`\[(\d+(?:\s*[-–—,，]\s*\d+)*)\]`)
	bracketCitationNumberSplit    = regexp.MustCompile(`[-–—,，]`)
	bracketCitationLeadStartPat   = regexp.MustCompile(`^\[\d+`)
	bracketCitationInlineGuardPat = regexp.MustCompile(`(?i)(?:参考文献|文献|参见|参考|引自|见|如|第|图|表|公式|式|颜色空间|色彩空间|空间|(?:范围|区间|取值|值域)为?|维度|向量|矩阵|数组|索引|下标|坐标|像素|通道|集合|列表|元素|参数|权重|阈值|等级|级别|阶段|步骤|属于|∈|=|:|：|references?|refs?\.?|fig\.?|table|eq\.?|\brange|\binterval|\bspace|\barray|\bindex|\bmatrix|\bvector|\bset|\bdim|\bshape|\bin)$`)
	singleRunXMLPattern           = regexp.MustCompile(`(?s)<w:r(?:\s[^>]*)?>.*?</w:r>`)
	bracketTokenXMLPattern        = regexp.MustCompile(`(?s)<w:hyperlink\b[^>]*>.*?</w:hyperlink>|<w:r(?:\s[^>]*)?>.*?</w:r>`)
	runOpenTagPattern             = regexp.MustCompile(`^<w:r(?:\s[^>]*)?>`)
	runPrXMLPattern               = regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>|<w:rPr\b[^>]*/>`)
	runTextTagPattern             = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
	lastRenderedPageBreakPattern  = regexp.MustCompile(`<w:lastRenderedPageBreak\b[^>]*/>`)
)

// ApplyInlineCircledNoteSuperscripts 为正文（body / body_list）段落中尚未设置上标的带圈注释序号 ①–⑳
// 自动拆分 run 并补齐 <w:vertAlign w:val="superscript"/>，跳过公式、域代码、已有上标与注释行首条目。
func ApplyInlineCircledNoteSuperscripts(ctx context.Context, path string, assignments []roleclassify.Assignment) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	rawDoc, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changed := ApplyInlineCircledNoteSuperscriptsInDocumentXML(string(rawDoc), assignments)
	if changed == 0 || updated == string(rawDoc) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return changed, nil
}

// ApplyInlineCircledNoteSuperscriptsInDocumentXML 对内存 document.xml 执行正文带圈注释序号自动上标。
func ApplyInlineCircledNoteSuperscriptsInDocumentXML(docXML string, assignments []roleclassify.Assignment) (string, int) {
	if strings.TrimSpace(docXML) == "" || !circledNoteCharPattern.MatchString(docXML) {
		return docXML, 0
	}
	remapped := remapRoleAssignments(docXML, assignments)
	roleByParaID := make(map[string]string, len(remapped))
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if id := strings.ToUpper(extractAssignmentParaID(a.NodeID)); id != "" {
			roleByParaID[id] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	changedParas := 0
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(docXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		role := ""
		if pid := ooxmlpkg.ParagraphParaID(elem); pid != "" {
			role = roleByParaID[strings.ToUpper(pid)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}
		if role != "body" && role != "body_list" {
			return elem
		}
		// 跳过注释条目前导（如段落一开头即为 ① 王氏所言...）或整段不含带圈字符
		plainTrimmed := strings.TrimSpace(paragraphPlainText(elem))
		if plainTrimmed == "" || !circledNoteCharPattern.MatchString(plainTrimmed) {
			return elem
		}
		if loc := circledNoteCharPattern.FindStringIndex(plainTrimmed); loc != nil && loc[0] == 0 {
			return elem
		}

		// 若段落位于域代码块或包含公式，跳过含域指令的 run（段落级 fieldDepth 隔离，避免未闭合域污染后续段落）
		nextPara, paraChanged := applyCircledSuperscriptToParagraph(elem)
		if paraChanged {
			changedParas++
		}
		return nextPara
	})
	return updated, changedParas
}

func extractAssignmentParaID(nodeID string) string {
	trimmed := strings.TrimSpace(nodeID)
	if len(trimmed) > 2 && (strings.HasPrefix(trimmed, "p:") || strings.HasPrefix(trimmed, "P:")) {
		return trimmed[2:]
	}
	return trimmed
}

func isPureTextRunForSplit(runXML string) bool {
	if strings.Contains(runXML, `<w:instrText`) ||
		strings.Contains(runXML, `<m:oMath`) ||
		strings.Contains(runXML, `<w:drawing`) ||
		strings.Contains(runXML, `<w:pict`) ||
		strings.Contains(runXML, `<v:`) ||
		strings.Contains(runXML, `<w:vertAlign`) {
		return false
	}
	tMatches := runTextTagPattern.FindAllStringSubmatchIndex(runXML, -1)
	if len(tMatches) != 1 {
		return false
	}
	openLoc := runOpenTagPattern.FindStringIndex(runXML)
	if openLoc == nil || openLoc[0] != 0 || !strings.HasSuffix(runXML, `</w:r>`) {
		return false
	}
	inner := runXML[openLoc[1] : len(runXML)-len(`</w:r>`)]
	if rPrLoc := runPrXMLPattern.FindStringIndex(inner); rPrLoc != nil {
		inner = inner[:rPrLoc[0]] + inner[rPrLoc[1]:]
	}
	if tLoc := runTextTagPattern.FindStringIndex(inner); tLoc != nil {
		inner = inner[:tLoc[0]] + inner[tLoc[1]:]
	}
	inner = lastRenderedPageBreakPattern.ReplaceAllString(inner, "")
	return strings.TrimSpace(inner) == ""
}

func applyCircledSuperscriptToParagraph(paraXML string) (string, bool) {
	changed := false
	fieldDepth := 0
	next := singleRunXMLPattern.ReplaceAllStringFunc(paraXML, func(runXML string) string {
		if strings.Contains(runXML, `<w:fldChar`) {
			if strings.Contains(runXML, `fldCharType="begin"`) {
				fieldDepth++
			}
			if strings.Contains(runXML, `fldCharType="end"`) && fieldDepth > 0 {
				fieldDepth--
			}
			return runXML
		}
		if fieldDepth > 0 || !isPureTextRunForSplit(runXML) {
			return runXML
		}
		tMatches := runTextTagPattern.FindAllStringSubmatchIndex(runXML, -1)
		innerEscaped := runXML[tMatches[0][2]:tMatches[0][3]]
		text := html.UnescapeString(innerEscaped)
		locs := circledNoteCharPattern.FindAllStringIndex(text, -1)
		if len(locs) == 0 {
			return runXML
		}

		openMatch := runOpenTagPattern.FindString(runXML)
		if openMatch == "" {
			openMatch = "<w:r>"
		}
		rPr := runPrXMLPattern.FindString(runXML)

		var builder strings.Builder
		cursor := 0
		for _, loc := range locs {
			if loc[0] > cursor {
				builder.WriteString(buildSplitTextRun(openMatch, rPr, text[cursor:loc[0]], false))
			}
			supRun := buildSplitTextRun(openMatch, rPr, text[loc[0]:loc[1]], true)
			builder.WriteString(supRun)
			cursor = loc[1]
		}
		if cursor < len(text) {
			builder.WriteString(buildSplitTextRun(openMatch, rPr, text[cursor:], false))
		}
		changed = true
		return builder.String()
	})
	return next, changed
}

func buildSplitTextRun(openTag, rPr, segment string, superscript bool) string {
	escaped := html.EscapeString(segment)
	tTag := `<w:t>` + escaped + `</w:t>`
	if strings.HasPrefix(segment, " ") || strings.HasSuffix(segment, " ") || strings.Contains(segment, "  ") {
		tTag = `<w:t xml:space="preserve">` + escaped + `</w:t>`
	}
	rawRun := openTag + rPr + tTag + `</w:r>`
	if !superscript {
		return rawRun
	}
	if patched, ok := ooxmlpatch.ApplyRunProperties(rawRun, ooxmlpatch.RunPropertiesSpec{VerticalAlign: "superscript"}); ok {
		return patched
	}
	return rawRun
}

// ApplyInlineBracketCitationSuperscripts 为正文（body / body_list）段落中尚未设置上标的方括号文献引用
// [1] / [1-3] / [1,2] 按 GB/T 7714 规则智能拆分 run 并注入 <w:vertAlign w:val="superscript"/>。
// 遵循句中成分保护（如“文献[1]指出”、“参见[2]”保持非上标），跳过哈佛 author-year 制模板、
// 代码块、表格、公式、域代码、图文及已有上标 run，全程零文字修改。
func ApplyInlineBracketCitationSuperscripts(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	rawDoc, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changed := ApplyInlineBracketCitationSuperscriptsInDocumentXML(string(rawDoc), profile, assignments)
	if changed == 0 || updated == string(rawDoc) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return changed, nil
}

func shouldApplyBracketCitationSuperscript(profile *templateprofile.Profile) bool {
	if profile == nil {
		return false
	}
	style := strings.ToLower(strings.TrimSpace(profile.RulePack.CitationStyle))
	if style != "" {
		return strings.Contains(style, "superscript") && !strings.Contains(style, "author")
	}
	return strings.Contains(strings.ToUpper(profile.RulePack.ReferenceStandard), "7714")
}

// ApplyInlineBracketCitationSuperscriptsInDocumentXML 对内存 document.xml 执行正文文献引用智能上标。
func ApplyInlineBracketCitationSuperscriptsInDocumentXML(
	docXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, int) {
	if strings.TrimSpace(docXML) == "" || !strings.Contains(docXML, "[") || !strings.Contains(docXML, "]") {
		return docXML, 0
	}
	if !shouldApplyBracketCitationSuperscript(profile) {
		return docXML, 0
	}
	remapped := remapRoleAssignments(docXML, assignments)
	roleByParaID := make(map[string]string, len(remapped))
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if id := strings.ToUpper(extractAssignmentParaID(a.NodeID)); id != "" {
			roleByParaID[id] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	changedParas := 0
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(docXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		role := ""
		if pid := ooxmlpkg.ParagraphParaID(elem); pid != "" {
			role = roleByParaID[strings.ToUpper(pid)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}
		if role != "body" && role != "body_list" {
			return elem
		}
		if isProtectedCodeParagraphXML(elem) {
			return elem
		}
		plainTrimmed := strings.TrimSpace(paragraphPlainText(elem))
		if plainTrimmed == "" || bracketCitationLeadStartPat.MatchString(plainTrimmed) || !bracketCitationPattern.MatchString(plainTrimmed) {
			return elem
		}
		nextPara, paraChanged := applyBracketCitationSuperscriptToParagraph(elem)
		if paraChanged {
			changedParas++
		}
		return nextPara
	})
	return updated, changedParas
}

func isValidCitationNumbers(inner string) bool {
	parts := bracketCitationNumberSplit.Split(inner, -1)
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return false
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 1 || n > 999 {
			return false
		}
	}
	return true
}

type citableRunItem struct {
	start, end int
	openTag    string
	rPr        string
	text       string
	groupStart int
	groupEnd   int
}

func applyBracketCitationSuperscriptToParagraph(paraXML string) (string, bool) {
	updated, _, changed := applyBracketCitationToXMLFragment(paraXML, "", true)
	return updated, changed
}

func applyBracketCitationInsideInternalHyperlink(hlXML, prefixBefore string) (string, bool) {
	if !strings.HasPrefix(hlXML, "<w:hyperlink") || !strings.HasSuffix(hlXML, "</w:hyperlink>") {
		return hlXML, false
	}
	openEnd := strings.IndexByte(hlXML, '>')
	if openEnd < 0 {
		return hlXML, false
	}
	openTag := hlXML[:openEnd+1]
	// 严格仅允许内部书签锚点链接（w:anchor），排除所有外部 URL/关系链接（r:id）
	if !strings.Contains(openTag, `w:anchor="`) || strings.Contains(openTag, `r:id="`) {
		return hlXML, false
	}
	inner := hlXML[openEnd+1 : len(hlXML)-len("</w:hyperlink>")]
	if strings.Contains(inner, "<w:fldChar") ||
		strings.Contains(inner, "<w:instrText") ||
		strings.Contains(inner, "<m:oMath") ||
		strings.Contains(inner, "<w:drawing") ||
		strings.Contains(inner, "<w:pict") ||
		strings.Contains(inner, "<v:") {
		return hlXML, false
	}
	patchedInner, _, changed := applyBracketCitationToXMLFragment(inner, prefixBefore, false)
	if !changed {
		return hlXML, false
	}
	return openTag + patchedInner + "</w:hyperlink>", true
}

func applyBracketCitationToXMLFragment(xmlFrag, initialPrefix string, allowHyperlink bool) (string, string, bool) {
	tokenLocs := bracketTokenXMLPattern.FindAllStringIndex(xmlFrag, -1)
	if len(tokenLocs) == 0 {
		return xmlFrag, "", false
	}

	var out strings.Builder
	out.Grow(len(xmlFrag))
	cursor := 0
	changed := false
	fieldDepth := 0
	var paraPrefix strings.Builder
	paraPrefix.WriteString(initialPrefix)
	var appendedPlain strings.Builder
	var group []citableRunItem
	groupJoined := strings.Builder{}

	flushGroup := func() {
		if len(group) == 0 {
			return
		}
		joined := groupJoined.String()
		prefix := paraPrefix.String()
		var applyLocs [][2]int
		for _, m := range bracketCitationPattern.FindAllStringSubmatchIndex(joined, -1) {
			inner := joined[m[2]:m[3]]
			if !isValidCitationNumbers(inner) {
				continue
			}
			before := strings.TrimSpace(prefix + joined[:m[0]])
			if bracketCitationInlineGuardPat.MatchString(before) {
				continue
			}
			applyLocs = append(applyLocs, [2]int{m[0], m[1]})
		}
		if len(applyLocs) > 0 {
			for _, item := range group {
				var overlaps [][2]int
				for _, loc := range applyLocs {
					ovStart := loc[0]
					if item.groupStart > ovStart {
						ovStart = item.groupStart
					}
					ovEnd := loc[1]
					if item.groupEnd < ovEnd {
						ovEnd = item.groupEnd
					}
					if ovStart < ovEnd {
						overlaps = append(overlaps, [2]int{ovStart - item.groupStart, ovEnd - item.groupStart})
					}
				}
				if len(overlaps) == 0 {
					continue
				}
				out.WriteString(xmlFrag[cursor:item.start])
				pos := 0
				for _, ov := range overlaps {
					if ov[0] > pos {
						out.WriteString(buildSplitTextRun(item.openTag, item.rPr, item.text[pos:ov[0]], false))
					}
					out.WriteString(buildSplitTextRun(item.openTag, item.rPr, item.text[ov[0]:ov[1]], true))
					pos = ov[1]
				}
				if pos < len(item.text) {
					out.WriteString(buildSplitTextRun(item.openTag, item.rPr, item.text[pos:], false))
				}
				cursor = item.end
				changed = true
			}
		}
		paraPrefix.WriteString(joined)
		appendedPlain.WriteString(joined)
		group = group[:0]
		groupJoined.Reset()
	}

	for _, loc := range tokenLocs {
		tok := xmlFrag[loc[0]:loc[1]]
		if strings.HasPrefix(tok, "<w:hyperlink") {
			flushGroup()
			if allowHyperlink && fieldDepth == 0 {
				if patchedHL, hlChanged := applyBracketCitationInsideInternalHyperlink(tok, paraPrefix.String()); hlChanged {
					out.WriteString(xmlFrag[cursor:loc[0]])
					out.WriteString(patchedHL)
					cursor = loc[1]
					changed = true
				}
			}
			hlText := html.UnescapeString(paragraphPlainText(tok))
			paraPrefix.WriteString(hlText)
			appendedPlain.WriteString(hlText)
			continue
		}
		if strings.Contains(tok, `<w:fldChar`) {
			flushGroup()
			if strings.Contains(tok, `fldCharType="begin"`) {
				fieldDepth++
			}
			if strings.Contains(tok, `fldCharType="end"`) && fieldDepth > 0 {
				fieldDepth--
			}
			continue
		}
		tMatches := runTextTagPattern.FindAllStringSubmatchIndex(tok, -1)
		safe := fieldDepth == 0 && isPureTextRunForSplit(tok)
		if !safe {
			flushGroup()
			if len(tMatches) == 1 {
				seg := html.UnescapeString(tok[tMatches[0][2]:tMatches[0][3]])
				paraPrefix.WriteString(seg)
				appendedPlain.WriteString(seg)
			}
			continue
		}
		if len(group) > 0 && strings.TrimSpace(xmlFrag[group[len(group)-1].end:loc[0]]) != "" {
			flushGroup()
		}
		text := html.UnescapeString(tok[tMatches[0][2]:tMatches[0][3]])
		openMatch := runOpenTagPattern.FindString(tok)
		if openMatch == "" {
			openMatch = "<w:r>"
		}
		rPr := runPrXMLPattern.FindString(tok)
		gs := groupJoined.Len()
		groupJoined.WriteString(text)
		group = append(group, citableRunItem{
			start:      loc[0],
			end:        loc[1],
			openTag:    openMatch,
			rPr:        rPr,
			text:       text,
			groupStart: gs,
			groupEnd:   groupJoined.Len(),
		})
	}
	flushGroup()

	if !changed {
		return xmlFrag, appendedPlain.String(), false
	}
	out.WriteString(xmlFrag[cursor:])
	return out.String(), appendedPlain.String(), true
}
