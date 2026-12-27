package verify

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	acBodyChildPat       = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	acRefEntryPat        = regexp.MustCompile(`^\[\s*(\d+)\s*\]\s*\S`)
	acBracketCitationPat = regexp.MustCompile(`\[(\d+(?:\s*[-–—,，]\s*\d+)*)\]`)
	acCitationSplitPat   = regexp.MustCompile(`\s*([\-–—,，])\s*`)
	acHeadingNumberPat   = regexp.MustCompile(`^(\d+(?:\.\d+){0,3})(?:[.．、]|\s+)\s*([^\d\s].*)$`)
	acKeywordsCNPat      = regexp.MustCompile(`^(?:关键词|关键字)\s*[:：]\s*(.+)$`)
	acKeywordsENPat      = regexp.MustCompile(`(?i)^key\s*words\s*[:：]\s*(.+)$`)
	acKeywordsSepCNPat   = regexp.MustCompile(`\s*[；;、，,]\s*`)
	acKeywordsSepENPat   = regexp.MustCompile(`\s*[；;,，]\s*`)
	acPlaceholderPat     = regexp.MustCompile(`(?i)(?:202x|xxx|_{4,}|某某大学|某某学院|\[论文题目\]|【论文题目】)`)
	acTOCEntryDotPat     = regexp.MustCompile(`(?:……|\.{3,})\s*(?:\d+|[IVXLCDM]+)\s*$`)
)

func acExtractPlainText(raw string) string {
	var b strings.Builder
	for _, m := range verifyTextPattern.FindAllStringSubmatch(raw, -1) {
		if len(m) == 2 {
			b.WriteString(html.UnescapeString(m[1]))
		}
	}
	return strings.TrimSpace(b.String())
}

// addAcademicConsistencyWarnings 执行交付级跨段落学术逻辑一致性体检，
// 所有发现均以结构化 Warnings 输出，不误拦截合法文档或破坏既有兼容性。
func addAcademicConsistencyWarnings(
	pkg *ooxmlpkg.DocxPackage,
	documentXML string,
	result *Result,
	profile *templateprofile.Profile,
) {
	if result == nil || strings.TrimSpace(documentXML) == "" {
		return
	}
	elements := acBodyChildPat.FindAllString(documentXML, -1)

	inTOC := false
	inBody := false
	inRefs := false
	hasRefsTitle := false

	var bodyTexts []string
	var refNums []int
	var headings [][]int
	kwCNCount := -1
	kwENCount := -1

	for _, el := range elements {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		txt := acExtractPlainText(el)
		if txt == "" {
			continue
		}
		compact := strings.Join(strings.Fields(txt), "")
		lower := strings.ToLower(compact)

		if compact == "目录" || compact == "目次" || lower == "contents" {
			inTOC = true
			inRefs = false
			continue
		}
		if compact == "参考文献" || compact == "主要参考文献" || lower == "references" || lower == "bibliography" {
			inTOC = false
			inBody = false
			inRefs = true
			hasRefsTitle = true
			continue
		}
		if compact == "致谢" || compact == "谢辞" || compact == "致谢词" || lower == "acknowledgements" || lower == "acknowledgments" || strings.HasPrefix(compact, "附录") {
			inTOC = false
			inRefs = false
			continue
		}

		// 在摘要区采集关键词数量
		if kwCNCount < 0 && !inBody && !inRefs && !inTOC {
			if m := acKeywordsCNPat.FindStringSubmatch(txt); len(m) == 2 {
				kwCNCount = countKeywordItems(m[1], acKeywordsSepCNPat)
				continue
			}
		}
		if kwENCount < 0 && !inBody && !inRefs && !inTOC {
			if m := acKeywordsENPat.FindStringSubmatch(txt); len(m) == 2 {
				kwENCount = countKeywordItems(m[1], acKeywordsSepENPat)
				continue
			}
		}

		if inTOC {
			if acTOCEntryDotPat.MatchString(txt) || strings.Contains(el, "PAGEREF") {
				continue
			}
			inTOC = false
		}

		if inRefs {
			if m := acRefEntryPat.FindStringSubmatch(txt); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
					refNums = append(refNums, n)
				}
			}
			continue
		}

		// 标题序号识别（跳过长句与句号结尾）
		if len([]rune(txt)) <= 50 && !strings.ContainsAny(txt, "。！？；") {
			if m := acHeadingNumberPat.FindStringSubmatch(txt); len(m) == 3 {
				inBody = true
				nums := parseHeadingNumberTuple(m[1])
				if len(nums) > 0 {
					headings = append(headings, nums)
				}
				continue
			}
		}

		if inBody {
			bodyTexts = append(bodyTexts, txt)
		}
	}

	// 1. 正文引用 [N] ↔ 参考文献 [1..M] 双向核对
	if hasRefsTitle && len(refNums) > 0 {
		checkReferenceAndCitationConsistency(refNums, bodyTexts, result, profile)
	}

	// 2. 章节标题序号连续性与跳级检测
	if len(headings) >= 2 {
		checkHeadingNumberingContinuity(headings, result)
	}

	// 3. 中英文关键词数量对等性与模板阈值核对
	checkKeywordCountsConsistency(kwCNCount, kwENCount, result, profile)

	// 4. 页眉/页脚占位符残留扫描（仅模板模式启用，避免误报 legacy FixDOCX 无模板默认页眉）
	if profile != nil {
		checkHeaderFooterPlaceholders(pkg, result)
	}
}

func countKeywordItems(body string, sep *regexp.Regexp) int {
	trimmed := strings.TrimRight(strings.TrimSpace(body), "。；;.,，、 \t\u3000")
	if trimmed == "" {
		return 0
	}
	count := 0
	for _, p := range sep.Split(trimmed, -1) {
		if strings.TrimSpace(p) != "" {
			count++
		}
	}
	return count
}

func parseHeadingNumberTuple(raw string) []int {
	parts := strings.Split(raw, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 99 {
			return nil
		}
		nums = append(nums, n)
	}
	return nums
}

func checkReferenceAndCitationConsistency(
	refNums []int,
	bodyTexts []string,
	result *Result,
	profile *templateprofile.Profile,
) {
	refSet := make(map[int]bool, len(refNums))
	var dups []int
	var gaps []string
	prev := 0
	for _, n := range refNums {
		if refSet[n] {
			dups = append(dups, n)
			continue
		}
		refSet[n] = true
		if prev > 0 && n != prev+1 {
			gaps = append(gaps, fmt.Sprintf("%d->%d", prev, n))
		}
		prev = n
	}
	if len(dups) > 0 || len(gaps) > 0 {
		msg := fmt.Sprintf("参考文献序号存在异常（跳号=%v，重号=%v）", gaps, dups)
		appendWarningIssueOnce(result, "reference_numbering_gap_or_dup", msg, documentTarget)
	}

	if profile != nil && profile.RulePack.ReferenceMinCount > 0 && len(refSet) < profile.RulePack.ReferenceMinCount {
		msg := fmt.Sprintf("参考文献数量 %d 少于模板要求下限 %d", len(refSet), profile.RulePack.ReferenceMinCount)
		appendWarningIssueOnce(result, "reference_count_below_minimum", msg, documentTarget)
	}

	cited := map[int]bool{}
	for _, txt := range bodyTexts {
		for _, m := range acBracketCitationPat.FindAllStringSubmatch(txt, -1) {
			for _, n := range expandCitationNumbers(m[1]) {
				cited[n] = true
			}
		}
	}
	if len(cited) == 0 {
		return
	}

	var outOfRange []int
	for n := range cited {
		if !refSet[n] {
			outOfRange = append(outOfRange, n)
		}
	}
	if len(outOfRange) > 0 {
		sort.Ints(outOfRange)
		appendWarningIssueOnce(result, "citation_out_of_range", fmt.Sprintf("正文引用编号 %v 在参考文献列表中缺失", outOfRange), documentTarget)
	}

	var uncited []int
	for n := range refSet {
		if !cited[n] {
			uncited = append(uncited, n)
		}
	}
	if len(uncited) > 0 {
		sort.Ints(uncited)
		appendWarningIssueOnce(result, "reference_uncited", fmt.Sprintf("参考文献 %v 未在正文中被引用", uncited), documentTarget)
	}
}

func expandCitationNumbers(inner string) []int {
	tokens := acCitationSplitPat.FindAllStringSubmatchIndex(inner, -1)
	if len(tokens) == 0 {
		n, err := strconv.Atoi(strings.TrimSpace(inner))
		if err != nil || n < 1 || n > 999 {
			return nil
		}
		return []int{n}
	}
	var out []int
	cursor := 0
	var nums []int
	var seps []string
	for _, loc := range tokens {
		val := strings.TrimSpace(inner[cursor:loc[0]])
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 999 {
			return nil
		}
		nums = append(nums, n)
		seps = append(seps, inner[loc[2]:loc[3]])
		cursor = loc[1]
	}
	last, err := strconv.Atoi(strings.TrimSpace(inner[cursor:]))
	if err != nil || last < 1 || last > 999 {
		return nil
	}
	nums = append(nums, last)

	for i := 0; i < len(nums); i++ {
		if i < len(seps) && (seps[i] == "-" || seps[i] == "–" || seps[i] == "—") && i+1 < len(nums) && nums[i+1] >= nums[i] && nums[i+1]-nums[i] <= 50 {
			for k := nums[i]; k <= nums[i+1]; k++ {
				out = append(out, k)
			}
			i++
		} else {
			out = append(out, nums[i])
		}
	}
	return out
}

func checkHeadingNumberingContinuity(headings [][]int, result *Result) {
	counters := make([]int, 4)
	var issues []string
	for _, h := range headings {
		lvl := len(h)
		if lvl < 1 || lvl > 4 {
			continue
		}
		// 检查跳级（如 2 之后直接出现 2.1.1 而缺少 2.1）
		if lvl > 1 && counters[lvl-2] == 0 {
			issues = append(issues, fmt.Sprintf("跳级标题 %s", formatHeadingTuple(h)))
		}
		// 检查同级跳号/重号
		expected := counters[lvl-1] + 1
		cur := h[lvl-1]
		if counters[lvl-1] > 0 && cur != expected {
			issues = append(issues, fmt.Sprintf("序号不连续 %s（期望末位 %d）", formatHeadingTuple(h), expected))
		}
		counters[lvl-1] = cur
		for k := lvl; k < 4; k++ {
			counters[k] = 0
		}
		if len(issues) >= 5 {
			break
		}
	}
	if len(issues) > 0 {
		appendWarningIssueOnce(result, "heading_numbering_discontinuity", "章节标题编号存在异常："+strings.Join(issues, "；"), documentTarget)
	}
}

func formatHeadingTuple(h []int) string {
	parts := make([]string, len(h))
	for i, v := range h {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ".")
}

func checkKeywordCountsConsistency(cnCount, enCount int, result *Result, profile *templateprofile.Profile) {
	if cnCount > 0 && enCount > 0 && cnCount != enCount {
		appendWarningIssueOnce(result, "keywords_bilingual_count_mismatch", fmt.Sprintf("中英文关键词数量不一致（中文 %d 个 vs 英文 %d 个）", cnCount, enCount), documentTarget)
	}
	if profile == nil {
		return
	}
	minK, maxK := profile.RulePack.KeywordMin, profile.RulePack.KeywordMax
	checkOne := func(lang string, count int) {
		if count <= 0 {
			return
		}
		if minK > 0 && count < minK {
			appendWarningIssueOnce(result, "keywords_count_out_of_range", fmt.Sprintf("%s关键词数量 %d 少于模板要求下限 %d", lang, count, minK), documentTarget)
		} else if maxK > 0 && count > maxK {
			appendWarningIssueOnce(result, "keywords_count_out_of_range", fmt.Sprintf("%s关键词数量 %d 超过模板要求上限 %d", lang, count, maxK), documentTarget)
		}
	}
	checkOne("中文", cnCount)
	checkOne("英文", enCount)
}

func checkHeaderFooterPlaceholders(pkg *ooxmlpkg.DocxPackage, result *Result) {
	if pkg == nil {
		return
	}
	for _, name := range pkg.Names() {
		lower := strings.ToLower(name)
		if !(strings.HasPrefix(lower, "word/header") || strings.HasPrefix(lower, "word/footer")) || !strings.HasSuffix(lower, ".xml") {
			continue
		}
		raw, ok := pkg.Get(name)
		if !ok {
			continue
		}
		txt := acExtractPlainText(string(raw))
		if m := acPlaceholderPat.FindString(txt); m != "" {
			appendWarningIssueOnce(result, "header_footer_placeholder_residual", fmt.Sprintf("%s 存在未替换占位符 %q（原文：%s）", name, m, txt), name)
		}
	}
}
