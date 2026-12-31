package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	academicSubheadingPat        = regexp.MustCompile(`^(\d+(?:\.\d+){1,3})(?:[.．、])?\s*([^\d\s.．].*)$`)
	academicKeywordsCNPat        = regexp.MustCompile(`^(关\s*键\s*词|关\s*键\s*字)\s*([:：])([ \t\x{3000}]*)(.*)$`)
	academicKeywordsCNSpacedPat  = regexp.MustCompile(`^(关\s*键\s*词|关\s*键\s*字)([ \t\x{00a0}\x{3000}]+)(.+)$`)
	academicKeywordsENPat        = regexp.MustCompile(`(?i)^(key\s*words?)\s*([:：])([ \t]*)(.*)$`)
	academicKeywordsENSpacedPat  = regexp.MustCompile(`(?i)^(key\s*words?)([ \t\x{00a0}\x{3000}]+)(.+)$`)
	academicKeywordsCNSepPat   = regexp.MustCompile(`\s*[；;、，,]\s*`)
	academicKeywordsENSepPat   = regexp.MustCompile(`(?:\s*[；;，,、\t\x{3000}]\s*|[ ]{2,})`)
	academicRefLeadPat         = regexp.MustCompile(`^(?:【\s*(\d+)\s*】|［\s*(\d+)\s*］|\[\s*(\d+)\s*\][.．、]?)\s*(\S.*)$`)
	academicRefProtectedPat    = regexp.MustCompile(`(?:(?i)\bDOI\s*[:：]\s*[^\s\x{3000}，。；]+|https?://[^\s\x{3000}，。；：、（）《》]+|《[^》]*》|[\p{Han}]{2,8}：[\p{Han}A-Za-z0-9·]*(?:出版社|大学|学院|研究院|研究所|书局|印书馆|编辑部|杂志社|报社|学会|中心|委员会|署|局))`)
	academicRefHasHanPat       = regexp.MustCompile(`\p{Han}`)
	academicRefFullwidthPuncts = strings.NewReplacer(
		"。", ".",
		"．", ".",
		"，", ",",
		"：", ":",
		"（", "(",
		"）", ")",
		"［", "[",
		"］", "]",
	)
	academicRefSpaceBeforePunctPat = regexp.MustCompile(`([A-Za-z0-9\x{4e00}-\x{9fff}\)\]])[ ]+([,;:.])`)
	academicRefDupPunctPat         = regexp.MustCompile(`([,;]){2,}`)
	academicRefDupCNPunctPat       = regexp.MustCompile(`([，；]){2,}`)
	academicRefTightCommaENPat     = regexp.MustCompile(`([A-Za-z]),([A-Za-z])`)
	academicRefEtAlTightPat        = regexp.MustCompile(`(?i)\b(et\s+al\.)([A-Za-z])`)
	academicRefDocTypeTightPat     = regexp.MustCompile(`(\[(?:J|M|D|C|N|R|S|P|Z|EB/OL|DB/OL|CP/OL)\]\.)([A-Za-z])`)
	academicRefENJournalYearPat    = regexp.MustCompile(`([A-Za-z]),((?:19|20)\d{2}\b)`)
	academicRefENYearIssuePat      = regexp.MustCompile(`(\b(?:19|20)\d{2}),(\d+\()`)
)

// ApplyAcademicTextMicroNormalization 对 2-4 级标题编号间距、中英文关键词分隔符与末尾标点、
// 以及参考文献行首序号与 GB/T 7714 标点（保护 URL 与书名号）执行幂等微规范化，
// 返回受控重写账本供工作流内容保全门禁核验放行。
func ApplyAcademicTextMicroNormalization(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) ([]NumberingRewrite, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return nil, fmt.Errorf("missing %s", documentTarget)
	}
	updated, rewrites := NormalizeAcademicTextInDocumentXML(string(content), profile, assignments)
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

// NormalizeAcademicTextInDocumentXML 在内存 XML 上执行学术文本微规范化。
func NormalizeAcademicTextInDocumentXML(
	documentXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, []NumberingRewrite) {
	if strings.TrimSpace(documentXML) == "" || len(assignments) == 0 {
		return documentXML, nil
	}
	cnSep := ""
	enSep := ""
	cnLabel := ""
	enLabel := ""
	if profile != nil {
		// 保留纯空白分隔符（如 " " / "  " / "\u3000"），禁止使用 TrimSpace 判定
		if profile.RulePack.KeywordSeparatorCN != "" {
			cnSep = profile.RulePack.KeywordSeparatorCN
		}
		if profile.RulePack.KeywordSeparatorEN != "" {
			enSep = profile.RulePack.KeywordSeparatorEN
		}
		cnLabel = strings.TrimSpace(profile.RulePack.KeywordLabelCN)
		enLabel = strings.TrimSpace(profile.RulePack.KeywordLabelEN)
	}

	remapped := remapRoleAssignments(documentXML, assignments)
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

	var rewrites []NumberingRewrite
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		if strings.Contains(elem, "<m:oMath") || strings.Contains(elem, "<w:fldChar") || strings.Contains(elem, "<w:instrText") {
			return elem
		}
		role := ""
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			role = roleByParaID["P:"+strings.ToUpper(id)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}

		switch role {
		case "heading_2", "heading_3", "heading_4":
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, normalizeSubheadingSpacing); ok {
				rewrites = append(rewrites, NumberingRewrite{Before: before, After: after, Reason: "academic_subheading_spacing"})
				return next
			}
		case "keywords_cn":
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, func(vis string) (string, bool) {
				return normalizeKeywordsCNWithLabel(vis, cnSep, cnLabel)
			}); ok {
				rewrites = append(rewrites, NumberingRewrite{Before: before, After: after, Reason: "academic_keywords_cn_format"})
				return next
			}
		case "keywords_en":
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, func(vis string) (string, bool) {
				return normalizeKeywordsENWithLabel(vis, enSep, enLabel)
			}); ok {
				rewrites = append(rewrites, NumberingRewrite{Before: before, After: after, Reason: "academic_keywords_en_format"})
				return next
			}
		case "references":
			preserveCN := profile != nil && strings.EqualFold(strings.TrimSpace(profile.RulePack.ReferencePunctuationMode), "preserve_cn")
			if next, before, after, ok := rewriteSimpleParagraphPreservingBookmarks(elem, func(vis string) (string, bool) {
				return normalizeReferenceItemTextWithMode(vis, preserveCN)
			}); ok {
				rewrites = append(rewrites, NumberingRewrite{Before: before, After: after, Reason: "academic_reference_gb7714_punct"})
				return next
			}
		}
		return elem
	})

	return updated, rewrites
}

func normalizeSubheadingSpacing(vis string) (string, bool) {
	trimmed := strings.TrimSpace(vis)
	m := academicSubheadingPat.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return vis, false
	}
	want := m[1] + " " + strings.TrimSpace(m[2])
	if trimmed == want {
		return vis, false
	}
	return want, true
}

func isEnglishPhraseJoinChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == '+' || r == '#'
}

// splitChineseKeywords 切分中文关键词，支持分号/逗号/顿号/半角符号/全角空格/Tab/多空格以及非英文短语内部的单空格混用，
// 同时保护“Spring Boot”“Vue 3”“Web 2.0”等英文短语内部单空格不被误切。
func splitChineseKeywords(body string) (terms []string, validCNSeps map[string]int, hadInvalidASCII bool, hadMixedWS bool) {
	validCNSeps = map[string]int{}
	runes := []rune(body)
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			terms = append(terms, t)
		}
		cur.Reset()
	}
	for i := 0; i < len(runes); {
		r := runes[i]
		switch r {
		case '；', '、', '，':
			flush()
			validCNSeps[string(r)]++
			i++
		case ';', ',':
			flush()
			hadInvalidASCII = true
			i++
		case '\u3000', '\t':
			flush()
			// 合并连续空白
			j := i + 1
			for j < len(runes) && (runes[j] == '\u3000' || runes[j] == '\t' || runes[j] == ' ') {
				j++
			}
			validCNSeps[string(r)]++
			if j-i > 1 {
				hadMixedWS = true
			}
			i = j
		case ' ':
			j := i
			for j < len(runes) && (runes[j] == ' ' || runes[j] == '\t' || runes[j] == '\u3000') {
				j++
			}
			ws := string(runes[i:j])
			if j-i >= 2 || strings.ContainsAny(ws, "\t\u3000") {
				flush()
				if strings.ContainsRune(ws, '\u3000') {
					validCNSeps["\u3000"]++
				} else if j-i >= 2 {
					validCNSeps["  "]++
				}
				i = j
				continue
			}
			// 单个半角空格：仅当紧邻两侧均为 ASCII 字母/数字/符号时视作英文短语内部空格并保留
			prevOK := i > 0 && isEnglishPhraseJoinChar(runes[i-1])
			nextOK := j < len(runes) && isEnglishPhraseJoinChar(runes[j])
			if prevOK && nextOK {
				cur.WriteRune(' ')
			} else {
				flush()
				validCNSeps[" "]++
			}
			i = j
		default:
			if unicode.IsSpace(r) {
				flush()
				hadMixedWS = true
			} else {
				cur.WriteRune(r)
			}
			i++
		}
	}
	flush()
	return terms, validCNSeps, hadInvalidASCII, hadMixedWS
}

func splitEnglishKeywords(body string) []string {
	parts := academicKeywordsENSepPat.Split(body, -1)
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	return cleaned
}

func normalizeKeywordsCN(vis, targetSep string) (string, bool) {
	return normalizeKeywordsCNWithLabel(vis, targetSep, "")
}

func normalizeKeywordsCNWithLabel(vis, targetSep, targetLabel string) (string, bool) {
	trimmed := strings.TrimSpace(vis)
	var label, colon, afterColonSpace, body string
	if m := academicKeywordsCNPat.FindStringSubmatch(trimmed); len(m) == 5 {
		label, colon, afterColonSpace, body = m[1], m[2], m[3], m[4]
	} else if m := academicKeywordsCNSpacedPat.FindStringSubmatch(trimmed); len(m) == 4 {
		rest := strings.TrimSpace(m[3])
		if rest == "" || hasAnyLeadingPrefix(rest, inlineCNKeywordsDiscussionLeads) {
			return vis, false
		}
		label, colon, afterColonSpace, body = m[1], "", m[2], m[3]
	} else {
		return vis, false
	}
	body = strings.TrimSpace(body)
	body = strings.TrimRight(body, "。；;.,，、 \t\u3000")
	if body == "" {
		return vis, false
	}
	cleaned, validCNSeps, hadInvalidASCII, hadMixedWS := splitChineseKeywords(body)
	if len(cleaned) == 0 {
		return vis, false
	}
	targetLabel = strings.TrimSpace(targetLabel)
	if targetLabel != "" {
		label = targetLabel
	}

	var want string
	if targetSep != "" {
		// 模板明确规定了分隔符：中文关键词统一全角冒号；有冒号时保留原文冒号后空格
		sepPrefix := "："
		if colon != "" {
			sepPrefix = "：" + afterColonSpace
		}
		want = label + sepPrefix + strings.Join(cleaned, targetSep)
	} else {
		// 模板未规定分隔符：无冒号且未指定标签时不强行补冒号，保留原文分隔形态
		sepPrefix := colon + afterColonSpace
		if targetLabel != "" {
			if colon != "" {
				sepPrefix = "：" + afterColonSpace
			} else {
				sepPrefix = "："
			}
		}
		if len(validCNSeps) == 1 && !hadInvalidASCII && !hadMixedWS {
			// 原稿分隔符本身已单一合法，保留原分隔符，仅同步清理末尾多余标点及必要的标签归一化
			want = label + sepPrefix + body
		} else {
			sep := ""
			bestCnt := 0
			for _, cand := range []string{"；", "，", "、", "\u3000", "  ", " "} {
				if cnt := validCNSeps[cand]; cnt > bestCnt {
					sep, bestCnt = cand, cnt
				}
			}
			if sep == "" {
				sep = "；"
			}
			want = label + sepPrefix + strings.Join(cleaned, sep)
		}
	}
	if trimmed == want {
		return vis, false
	}
	return want, true
}

func normalizeKeywordsEN(vis, targetSep string) (string, bool) {
	return normalizeKeywordsENWithLabel(vis, targetSep, "")
}

func normalizeKeywordsENWithLabel(vis, targetSep, targetLabel string) (string, bool) {
	trimmed := strings.TrimSpace(vis)
	var label, colon, afterColonSpace, body string
	if m := academicKeywordsENPat.FindStringSubmatch(trimmed); len(m) == 5 {
		label, colon, afterColonSpace, body = m[1], m[2], m[3], m[4]
	} else if m := academicKeywordsENSpacedPat.FindStringSubmatch(trimmed); len(m) == 4 {
		rest := strings.TrimSpace(m[3])
		fields := strings.Fields(strings.ToLower(rest))
		if len(fields) == 0 || inlineENKeywordsGrammarLeads[fields[0]] {
			return vis, false
		}
		label, colon, afterColonSpace, body = m[1], "", m[2], m[3]
	} else {
		return vis, false
	}
	body = strings.TrimSpace(body)
	body = strings.TrimRight(body, ".;；,，、 \t\u3000")
	if body == "" {
		return vis, false
	}
	targetLabel = strings.TrimSpace(targetLabel)
	if targetLabel != "" {
		label = targetLabel
	}
	if targetSep != "" {
		cleaned := splitEnglishKeywords(body)
		if len(cleaned) == 0 {
			return vis, false
		}
		body = strings.Join(cleaned, targetSep)
	} else {
		body = strings.ReplaceAll(body, "；", "; ")
		body = strings.ReplaceAll(body, "，", ", ")
		body = strings.ReplaceAll(body, "、", ", ")
		// 压缩多出来的重复空格（不破坏有意双空格时仅处理全角替换后多余空格）
		body = strings.ReplaceAll(body, ";  ", "; ")
		body = strings.ReplaceAll(body, ",  ", ", ")
	}
	var prefix string
	if colon == "" {
		if targetSep == "" && targetLabel == "" {
			prefix = afterColonSpace
		} else {
			prefix = ": "
		}
	} else {
		// 原文已是半角冒号时保留原有尾随空格（含无空格/多空格）；由全角冒号修正时若无空格则补一个空格
		prefix = ":" + afterColonSpace
		if colon != ":" && afterColonSpace == "" {
			prefix = ": "
		}
	}
	want := label + prefix + body
	if trimmed == want {
		return vis, false
	}
	return want, true
}

func normalizeReferenceItemText(vis string) (string, bool) {
	return normalizeReferenceItemTextWithMode(vis, false)
}

func normalizeReferenceItemTextWithMode(vis string, preserveCN bool) (string, bool) {
	trimmed := strings.TrimSpace(vis)
	if trimmed == "" {
		return vis, false
	}
	next := trimmed
	if m := academicRefLeadPat.FindStringSubmatch(next); len(m) == 5 {
		num := m[1]
		if num == "" {
			num = m[2]
		}
		if num == "" {
			num = m[3]
		}
		rest := strings.TrimSpace(m[4])
		next = "[" + num + "] " + rest
	}

	// preserve_cn 模式下，含中文的参考文献仅统一行首序号并折叠连续重复逗号/分号，保留中文全角标点
	if preserveCN && academicRefHasHanPat.MatchString(next) {
		next = academicRefDupPunctPat.ReplaceAllString(next, "$1")
		next = academicRefDupCNPunctPat.ReplaceAllString(next, "$1")
		if next == trimmed {
			return vis, false
		}
		return next, true
	}

	// 保护 URL、DOI、《书名号》及“出版地：出版社/机构”全角冒号不被替换为半角标点
	var protected []string
	masked := academicRefProtectedPat.ReplaceAllStringFunc(next, func(match string) string {
		idx := len(protected)
		protected = append(protected, match)
		return fmt.Sprintf("\x00REFPROT%d\x00", idx)
	})
	masked = academicRefFullwidthPuncts.Replace(masked)
	masked = academicRefSpaceBeforePunctPat.ReplaceAllString(masked, "$1$2")
	masked = academicRefDupPunctPat.ReplaceAllString(masked, "$1")
	masked = academicRefTightCommaENPat.ReplaceAllString(masked, "$1, $2")
	// 仅对纯英文参考文献补齐 et al. 后、文献类型标识后及卷期年份逗号后的标准单空格，不影响中文 GB/T 7714 紧凑写法
	if !academicRefHasHanPat.MatchString(masked) {
		masked = academicRefEtAlTightPat.ReplaceAllString(masked, "$1 $2")
		masked = academicRefDocTypeTightPat.ReplaceAllString(masked, "$1 $2")
		masked = academicRefENJournalYearPat.ReplaceAllString(masked, "$1, $2")
		masked = academicRefENYearIssuePat.ReplaceAllString(masked, "$1, $2")
	}
	for i, orig := range protected {
		masked = strings.Replace(masked, fmt.Sprintf("\x00REFPROT%d\x00", i), orig, 1)
	}

	if masked == trimmed {
		return vis, false
	}
	return masked, true
}
