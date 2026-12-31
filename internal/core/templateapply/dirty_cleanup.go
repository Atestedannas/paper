package templateapply

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	dirtyFirstTextElementPattern = regexp.MustCompile(`(?s)<w:t(?:\s+[^>]*)?>(.*?)</w:t>`)
	dirtyCodeLineStartPattern    = regexp.MustCompile(`^(?:(?://|/\*|\*|#include\b|import\b|package\b|func\b|public\b|private\b|protected\b|class\b|def\b|if\s*\(|for\s*\(|while\s*\(|return\b|SELECT\b|INSERT\b|CREATE\b)|[\{\}\[\];<>])`)
	dirtyPPrBlockPattern         = regexp.MustCompile(`(?s)<w:pPr\b[^>]*>.*?</w:pPr>`)
	dirtyPBdrPattern             = regexp.MustCompile(`(?s)<w:pBdr\b[^>]*>.*?</w:pBdr>|<w:pBdr\b[^>]*/>`)
	dirtyShdPattern              = regexp.MustCompile(`<w:shd\b([^>]*)/>`)
	dirtyShdFillAttrPattern      = regexp.MustCompile(`\bw:fill="([^"]+)"`)
	dirtyHyperlinkOrRunPattern   = regexp.MustCompile(`(?s)<w:hyperlink\b[^>]*>.*?</w:hyperlink>|<w:r\b[^>]*>.*?</w:r>`)
	dirtyRPrBlockPattern         = regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>`)
	dirtyHighlightPattern        = regexp.MustCompile(`<w:highlight\b[^>]*/>`)
	dirtyColorPattern            = regexp.MustCompile(`<w:color\b([^>]*)/>`)
	dirtyColorValAttrPattern     = regexp.MustCompile(`\bw:val="([^"]+)"`)
	dirtyCharScalePattern        = regexp.MustCompile(`<w:w\b([^>]*)/>`)
	dirtyRunSpacingPattern       = regexp.MustCompile(`<w:spacing\b([^>]*)/>`)
	dirtyRunStrikePattern        = regexp.MustCompile(`<w:d?strike\b[^>]*/>`)
	dirtyRunPositionPattern      = regexp.MustCompile(`<w:position\b([^>]*)/>`)
	dirtyRunStylePattern         = regexp.MustCompile(`<w:rStyle\b[^>]*/>`)
	dirtyRunUnderlinePattern     = regexp.MustCompile(`<w:u\b[^>]*/>`)
	dirtyRunTagPattern           = regexp.MustCompile(`(?s)<w:r(?:\s[^>]*)?>.*?</w:r>`)
	dirtyVanishPattern           = regexp.MustCompile(`<w:vanish\b[^>]*/>`)
	dirtySoftBreakTagPattern     = regexp.MustCompile(`<w:br(?:\s+w:type="textWrapping")?\s*/>`)
)

var dirtyNeutralShadingFills = map[string]bool{
	"FFFFFF": true, "F8F9FA": true, "F5F5F5": true, "F7F7F7": true,
	"FAFAFA": true, "F0F0F0": true, "EEEEEE": true, "F2F2F2": true,
	"F4F4F4": true, "F9F9F9": true, "FCFCFC": true, "ECECEC": true,
	"E8E8E8": true, "AUTO": true,
}

var dirtyPasteDarkGrayColors = map[string]bool{
	"010205": true, "111111": true, "1C1C1C": true, "212529": true,
	"2D2D2D": true, "333333": true, "222222": true, "262626": true,
	"2C2C2C": true, "303133": true, "3B3B3B": true, "404040": true,
	"444444": true, "4A4A4A": true, "505050": true, "555555": true,
	"595959": true, "666666": true, "1F1F1F": true, "1A1A1A": true,
	"2B2B2B": true, "3C3C3C": true,
}

var dirtyReferenceWebBlueColors = map[string]bool{
	"0563C1": true, "0000FF": true, "0000EE": true, "1155CC": true,
	"0070C0": true, "0066CC": true, "4472C4": true,
}

func stripRunCharSpacingAndStrike(rPr string) string {
	updated := dirtyRunSpacingPattern.ReplaceAllStringFunc(rPr, func(tag string) string {
		m := dirtyColorValAttrPattern.FindStringSubmatch(tag)
		if len(m) == 2 && strings.TrimSpace(m[1]) != "0" {
			return ""
		}
		return tag
	})
	updated = dirtyRunStrikePattern.ReplaceAllStringFunc(updated, func(tag string) string {
		if strings.Contains(tag, `w:val="0"`) || strings.Contains(tag, `w:val="false"`) {
			return tag
		}
		return ""
	})
	if !strings.Contains(updated, "<w:vertAlign") {
		updated = dirtyRunPositionPattern.ReplaceAllStringFunc(updated, func(tag string) string {
			m := dirtyColorValAttrPattern.FindStringSubmatch(tag)
			if len(m) == 2 && strings.TrimSpace(m[1]) != "0" {
				return ""
			}
			return tag
		})
	}
	return updated
}

func sanitizeReferenceHyperlinkRuns(hyperlinkXML string) string {
	return dirtyRunTagPattern.ReplaceAllStringFunc(hyperlinkXML, func(run string) string {
		if loc := dirtyRPrBlockPattern.FindStringIndex(run); loc != nil {
			rPr := run[loc[0]:loc[1]]
			updated := dirtyRunStylePattern.ReplaceAllString(rPr, "")
			updated = stripRunCharSpacingAndStrike(updated)
			updated = dirtyHighlightPattern.ReplaceAllString(updated, "")
			updated = removeNeutralShading(updated)
			if dirtyColorPattern.MatchString(updated) {
				updated = dirtyColorPattern.ReplaceAllString(updated, `<w:color w:val="000000"/>`)
			} else {
				updated = strings.Replace(updated, "</w:rPr>", `<w:color w:val="000000"/></w:rPr>`, 1)
			}
			if dirtyRunUnderlinePattern.MatchString(updated) {
				updated = dirtyRunUnderlinePattern.ReplaceAllString(updated, `<w:u w:val="none"/>`)
			} else {
				updated = strings.Replace(updated, "</w:rPr>", `<w:u w:val="none"/></w:rPr>`, 1)
			}
			return run[:loc[0]] + updated + run[loc[1]:]
		}
		openEnd := strings.Index(run, ">")
		if openEnd < 0 {
			return run
		}
		return run[:openEnd+1] + `<w:rPr><w:color w:val="000000"/><w:u w:val="none"/></w:rPr>` + run[openEnd+1:]
	})
}

// CleanDirtyFormatting 在应用模板首行缩进前清洗学生原稿正文/摘要/致谢段落首部的手敲全角/连续半角空格伪缩进，
// 防止套用模板 firstLineChars="200" 后产生“4 字符双倍缩进”的高频排版缺陷，同时严格跳过代码段落与表格段落。
func CleanDirtyFormatting(ctx context.Context, path string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (int, error) {
	count, _, err := CleanDirtyFormattingWithRewrites(ctx, path, profile, assignments)
	return count, err
}

// CleanDirtyFormattingWithRewrites 执行脏格式、隐形零宽字符/异常空格与段尾悬空软回车清洗，
// 返回修改段落数及受控文本重写账本（供内容保全门禁放行零宽字符清洗）。
func CleanDirtyFormattingWithRewrites(ctx context.Context, path string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (int, []NumberingRewrite, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	if profile == nil || len(assignments) == 0 {
		return 0, nil, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, nil, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, nil, fmt.Errorf("missing %s", documentTarget)
	}
	updated, count, rewrites := CleanDirtyFormattingInDocumentXMLWithRewrites(string(content), profile, assignments)
	if count == 0 || updated == string(content) {
		return 0, nil, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, nil, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, nil, err
	}
	return count, rewrites, nil
}

// CleanDirtyFormattingInDocumentXML 对 document.xml 执行段首伪缩进空格清洗并返回修改段落数。
func CleanDirtyFormattingInDocumentXML(documentXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, int) {
	updated, count, _ := CleanDirtyFormattingInDocumentXMLWithRewrites(documentXML, profile, assignments)
	return updated, count
}

// CleanDirtyFormattingInDocumentXMLWithRewrites 对 document.xml 执行脏属性、零宽字符/异常空格与段尾悬空软回车清洗。
func CleanDirtyFormattingInDocumentXMLWithRewrites(documentXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, int, []NumberingRewrite) {
	if profile == nil || strings.TrimSpace(documentXML) == "" || len(assignments) == 0 {
		return documentXML, 0, nil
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

	changes := 0
	var rewrites []NumberingRewrite
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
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
		if role != "references" && looksLikeCodeParagraph(elem) {
			return elem
		}
		origVis := strings.TrimSpace(html.UnescapeString(paragraphPlainText(elem)))
		current := elem
		changed := false
		// 隐藏纯 <w:commentReference/> run 的印刷可见性（保留节点本身，消除 LibreOffice 渲染出的 ≡ 小框符号）
		if hidden, ok := hideVisibleCommentReferenceRuns(current); ok {
			current = hidden
			changed = true
		}
		if roleRequiresCleanLeadingSpaces(role, profile) {
			if cleaned, ok := stripParagraphLeadingManualIndentSpaces(current); ok {
				current = cleaned
				changed = true
			}
		}
		if roleAllowsDirtyPropertySanitize(role) && isSafeForDirtyPropertySanitize(current) {
			if sanitized, ok := sanitizePastedDirtyProperties(current, role); ok {
				current = sanitized
				changed = true
			}
			if cleanedInv, ok := sanitizeInvisibleCharsAndTrailingBreaks(current); ok {
				current = cleanedInv
				changed = true
			}
		}
		if changed {
			changes++
			afterVis := strings.TrimSpace(html.UnescapeString(paragraphPlainText(current)))
			if origVis != "" && afterVis != "" && origVis != afterVis {
				rewrites = append(rewrites, NumberingRewrite{
					Before: origVis,
					After:  afterVis,
					Reason: "dirty_invisible_chars_cleanup",
				})
			}
			return current
		}
		return elem
	})
	return updated, changes, rewrites
}

var dirtyVanishFalsePattern = regexp.MustCompile(`<w:vanish\b[^>]*\bw:val="(?:false|0|off)"[^>]*/>`)

// hideVisibleCommentReferenceRuns 仅对不含可见文字 (<w:t) 的纯 <w:commentReference/> run 注入 <w:vanish/>，
// 完整保留批注引用节点以满足结构保全契约，并消除 LibreOffice/WPS 将 <w:vanish w:val="false"/> 渲染成 ≡ 小框图标的缺陷。
func hideVisibleCommentReferenceRuns(paraXML string) (string, bool) {
	if !strings.Contains(paraXML, "<w:commentReference") {
		return paraXML, false
	}
	changed := false
	updated := dirtyRunTagPattern.ReplaceAllStringFunc(paraXML, func(run string) string {
		if !strings.Contains(run, "<w:commentReference") || strings.Contains(run, "<w:t") {
			return run
		}
		if loc := dirtyRPrBlockPattern.FindStringIndex(run); loc != nil {
			rPr := run[loc[0]:loc[1]]
			if dirtyVanishFalsePattern.MatchString(rPr) {
				changed = true
				return run[:loc[0]] + dirtyVanishFalsePattern.ReplaceAllString(rPr, `<w:vanish/>`) + run[loc[1]:]
			}
			if strings.Contains(rPr, "<w:vanish") {
				return run
			}
			changed = true
			return run[:loc[0]] + strings.Replace(rPr, "</w:rPr>", `<w:vanish/></w:rPr>`, 1) + run[loc[1]:]
		}
		openEnd := strings.Index(run, ">")
		if openEnd < 0 {
			return run
		}
		changed = true
		return run[:openEnd+1] + `<w:rPr><w:vanish/></w:rPr>` + run[openEnd+1:]
	})
	return updated, changed
}

func roleRequiresCleanLeadingSpaces(role string, profile *templateprofile.Profile) bool {
	switch role {
	case "body", "abstract_body", "abstract_en_body", "acknowledgements":
	default:
		return false
	}
	styleKey := role
	if role == "abstract_body" {
		if _, ok := profile.Styles["abstract_body"]; !ok {
			styleKey = "body"
		}
	}
	rule, ok := profile.Styles[styleKey]
	if !ok {
		return false
	}
	return (rule.FirstLineChars != "" && rule.FirstLineChars != "0") || (rule.FirstLineTwips != "" && rule.FirstLineTwips != "0")
}

func roleAllowsDirtyPropertySanitize(role string) bool {
	switch role {
	case "body", "abstract_body", "abstract_en_body", "acknowledgements", "references", "appendix",
		"heading_1", "heading_2", "heading_3", "heading_4":
		return true
	default:
		return false
	}
}

func isDirtyHeadingRole(role string) bool {
	return strings.HasPrefix(role, "heading_")
}

func isSafeForDirtyPropertySanitize(paraXML string) bool {
	for _, blocked := range []string{"<m:oMath", "<w:fldChar", "<w:instrText", "<w:drawing", "<w:pict", "<w:txbxContent"} {
		if strings.Contains(paraXML, blocked) {
			return false
		}
	}
	return true
}

func removeNeutralShading(xmlFragment string) string {
	return dirtyShdPattern.ReplaceAllStringFunc(xmlFragment, func(match string) string {
		m := dirtyShdFillAttrPattern.FindStringSubmatch(match)
		if len(m) != 2 {
			return match
		}
		if dirtyNeutralShadingFills[strings.ToUpper(strings.TrimSpace(m[1]))] {
			return ""
		}
		return match
	})
}

func sanitizePastedDirtyProperties(paraXML string, role string) (string, bool) {
	next := paraXML
	// 1. 段落级（仅非标题正文类角色）：剥离粘贴残留段落边框与白/浅灰底纹
	if !isDirtyHeadingRole(role) {
		pPrLoc := dirtyPPrBlockPattern.FindStringIndex(next)
		if pPrLoc != nil {
			pPr := next[pPrLoc[0]:pPrLoc[1]]
			updatedPPr := dirtyPBdrPattern.ReplaceAllString(pPr, "")
			updatedPPr = removeNeutralShading(updatedPPr)
			if updatedPPr != pPr {
				next = next[:pPrLoc[0]] + updatedPPr + next[pPrLoc[1]:]
			}
		}
	}

	// 2. Run 级：非参考文献角色跳过超链接内部；参考文献外部链接保留跳转但去蓝去下划线
	next = dirtyHyperlinkOrRunPattern.ReplaceAllStringFunc(next, func(block string) string {
		if strings.HasPrefix(block, "<w:hyperlink") {
			if role == "references" && strings.Contains(block, `r:id="`) {
				return sanitizeReferenceHyperlinkRuns(block)
			}
			return block
		}
		return dirtyRPrBlockPattern.ReplaceAllStringFunc(block, func(rPr string) string {
			updated := dirtyHighlightPattern.ReplaceAllString(rPr, "")
			if role == "references" {
				updated = dirtyShdPattern.ReplaceAllString(updated, "")
			} else {
				updated = removeNeutralShading(updated)
			}
			updated = dirtyVanishPattern.ReplaceAllString(updated, "")
			updated = stripRunCharSpacingAndStrike(updated)
			updated = dirtyCharScalePattern.ReplaceAllStringFunc(updated, func(tag string) string {
				m := dirtyColorValAttrPattern.FindStringSubmatch(tag)
				if len(m) == 2 && strings.TrimSpace(m[1]) != "100" {
					return ""
				}
				return tag
			})
			updated = dirtyColorPattern.ReplaceAllStringFunc(updated, func(tag string) string {
				m := dirtyColorValAttrPattern.FindStringSubmatch(tag)
				if len(m) == 2 {
					hex := strings.ToUpper(strings.TrimSpace(m[1]))
					if dirtyPasteDarkGrayColors[hex] || (role == "references" && dirtyReferenceWebBlueColors[hex]) {
						return `<w:color w:val="000000"/>`
					}
				}
				return tag
			})
			return updated
		})
	})

	return next, next != paraXML
}

func isZeroWidthInvisibleRune(r rune) bool {
	return r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\uFEFF'
}

func isCJKOrChinesePunct(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		strings.ContainsRune("。，、；：？！（）《》【】“”‘’—…·", r)
}

func cleanInvisibleRunText(raw string) (string, bool) {
	runes := []rune(raw)
	out := make([]rune, 0, len(runes))
	changed := false
	for i, r := range runes {
		if isZeroWidthInvisibleRune(r) {
			changed = true
			continue
		}
		if r == '\u00A0' {
			changed = true
			prevCJK := len(out) > 0 && isCJKOrChinesePunct(out[len(out)-1])
			nextCJK := false
			for j := i + 1; j < len(runes); j++ {
				if isZeroWidthInvisibleRune(runes[j]) {
					continue
				}
				if runes[j] == '\u00A0' {
					continue
				}
				nextCJK = isCJKOrChinesePunct(runes[j])
				break
			}
			if prevCJK || nextCJK {
				continue
			}
			out = append(out, ' ')
			continue
		}
		out = append(out, r)
	}
	if !changed {
		return raw, false
	}
	return string(out), true
}

func isDanglingSoftBreakOnlyRun(runXML string) bool {
	for _, forbidden := range []string{
		"<w:t", "<w:drawing", "<w:pict", "<w:object",
		"<w:fldChar", "<w:instrText", "<w:tab",
		"<w:footnoteReference", "<w:endnoteReference",
		`w:type="page"`, `w:type="column"`,
	} {
		if strings.Contains(runXML, forbidden) {
			return false
		}
	}
	return dirtySoftBreakTagPattern.MatchString(runXML)
}

// sanitizeInvisibleCharsAndTrailingBreaks 安全剥离零宽字符、中文相邻 NBSP 及段尾悬空软回车 run，
// 跳过超链接内部、分页符与分栏符。
func sanitizeInvisibleCharsAndTrailingBreaks(paraXML string) (string, bool) {
	next := paraXML
	next = dirtyHyperlinkOrRunPattern.ReplaceAllStringFunc(next, func(block string) string {
		if strings.HasPrefix(block, "<w:hyperlink") {
			return block
		}
		return dirtyFirstTextElementPattern.ReplaceAllStringFunc(block, func(tElem string) string {
			m := dirtyFirstTextElementPattern.FindStringSubmatch(tElem)
			if len(m) != 2 {
				return tElem
			}
			decoded := html.UnescapeString(m[1])
			cleaned, changed := cleanInvisibleRunText(decoded)
			if !changed {
				return tElem
			}
			escaped := html.EscapeString(cleaned)
			if strings.HasPrefix(cleaned, " ") || strings.HasSuffix(cleaned, " ") || strings.Contains(cleaned, "  ") {
				return `<w:t xml:space="preserve">` + escaped + `</w:t>`
			}
			return `<w:t>` + escaped + `</w:t>`
		})
	})

	for {
		closeIdx := strings.LastIndex(next, "</w:p>")
		if closeIdx < 0 {
			break
		}
		beforeClose := strings.TrimRight(next[:closeIdx], " \t\r\n")
		if !strings.HasSuffix(beforeClose, "</w:r>") {
			break
		}
		runStart := lastWordRunStart(beforeClose)
		if runStart < 0 {
			break
		}
		prefix := beforeClose[:runStart]
		if strings.LastIndex(prefix, "<w:hyperlink") > strings.LastIndex(prefix, "</w:hyperlink>") {
			break
		}
		lastRun := beforeClose[runStart:]
		if !isDanglingSoftBreakOnlyRun(lastRun) {
			break
		}
		next = prefix + next[closeIdx:]
	}

	return next, next != paraXML
}

func lastWordRunStart(s string) int {
	end := len(s)
	for {
		idx := strings.LastIndex(s[:end], "<w:r")
		if idx < 0 {
			return -1
		}
		after := idx + len("<w:r")
		if after < len(s) && (s[after] == '>' || s[after] == ' ' || s[after] == '\t' || s[after] == '\r' || s[after] == '\n') {
			return idx
		}
		end = idx
	}
}

func looksLikeCodeParagraph(paraXML string) bool {
	lower := strings.ToLower(paraXML)
	for _, font := range []string{"consolas", "courier", "menlo", "monaco", "fira code", "jetbrains mono"} {
		if strings.Contains(lower, font) {
			return true
		}
	}
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	return dirtyCodeLineStartPattern.MatchString(plain)
}

func stripParagraphLeadingManualIndentSpaces(paraXML string) (string, bool) {
	if strings.Contains(paraXML, "<w:fldChar") || strings.Contains(paraXML, "<w:instrText") {
		return paraXML, false
	}
	if strings.TrimSpace(paragraphPlainText(paraXML)) == "" {
		return paraXML, false
	}
	locs := dirtyFirstTextElementPattern.FindAllStringSubmatchIndex(paraXML, -1)
	if len(locs) == 0 {
		return paraXML, false
	}

	var out strings.Builder
	cursor := 0
	changed := false
	strippedDone := false

	for _, loc := range locs {
		out.WriteString(paraXML[cursor:loc[0]])
		fullTag := paraXML[loc[0]:loc[1]]
		innerRaw := paraXML[loc[2]:loc[3]]
		decoded := html.UnescapeString(innerRaw)

		if !strippedDone {
			if decoded == "" {
				out.WriteString(fullTag)
				cursor = loc[1]
				continue
			}
			// 检查前导空白：全角空格(\u3000)/制表符或任意误敲的前导半角空格（含独立 run 单空格）
			leadingRunes := 0
			hasFullWidthOrTab := false
			spaceCount := 0
			for _, r := range decoded {
				if r == '\u3000' || r == '\t' {
					hasFullWidthOrTab = true
					leadingRunes++
				} else if r == ' ' || r == '\u00a0' {
					spaceCount++
					leadingRunes++
				} else if unicode.IsSpace(r) {
					leadingRunes++
				} else {
					break
				}
			}
			if leadingRunes > 0 && (hasFullWidthOrTab || spaceCount >= 1) {
				runes := []rune(decoded)
				rest := string(runes[leadingRunes:])
				if rest == "" && len(locs) > 1 {
					// 该首个 <w:t> 全是手工缩进空格，清空它并继续检查紧邻的下一个 <w:t>
					out.WriteString("<w:t></w:t>")
					changed = true
					cursor = loc[1]
					continue
				}
				if rest != "" {
					escaped := html.EscapeString(rest)
					if strings.HasPrefix(rest, " ") || strings.HasSuffix(rest, " ") {
						out.WriteString(`<w:t xml:space="preserve">` + escaped + `</w:t>`)
					} else {
						out.WriteString(`<w:t>` + escaped + `</w:t>`)
					}
					changed = true
				} else {
					out.WriteString(fullTag)
				}
			} else {
				out.WriteString(fullTag)
			}
			strippedDone = true
		} else {
			out.WriteString(fullTag)
		}
		cursor = loc[1]
	}
	out.WriteString(paraXML[cursor:])
	return out.String(), changed
}
