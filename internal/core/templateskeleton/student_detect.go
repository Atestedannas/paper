package templateskeleton

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperparse"
)

var (
	studentTitleSuffixTrimRegex = regexp.MustCompile(`(?i)(?:[-_\s]*(?:修改稿|初稿|终稿|定稿|修订稿|R\d*|\(1\)|\(\d+\)))+$`)
	studentFieldColonRegex      = regexp.MustCompile(`^\s*([^：:\s]{1,12})\s*[:：]\s*(.+)$`)
	studentCoverPageKeyword     = regexp.MustCompile(`毕业论文|毕业设计|学位论文|本科生毕业`)
)

// DetectStudentFrontMatter 确定性识别学生原稿的前置骨架边界、校徽/封面表完整度以及所有已填封面字段。
func DetectStudentFrontMatter(ctx context.Context, studentPath string, fallbackTitle string, parsed *paperparse.ParsedPaper, skel *TemplateSkeleton) (*StudentFrontMatter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(studentPath)
	if err != nil {
		return nil, fmt.Errorf("open student docx: %w", err)
	}
	rawDoc, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("student missing word/document.xml")
	}
	body, ok := splitDocumentBody(string(rawDoc))
	if !ok {
		return nil, fmt.Errorf("student word/document.xml missing body")
	}

	elements := body.Elements
	out := &StudentFrontMatter{
		DeclarationStart:   -1,
		AbstractTitleIndex: -1,
		AbstractCNStart:    -1,
		KeywordsCNStart:    -1,
		AbstractENStart:    -1,
		KeywordsENStart:    -1,
		TOCStart:           -1,
		BodyStartIndex:     len(elements),
		ExtractedFields:    map[string]string{},
	}

	declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx, bodyStartIdx := locateStudentAnchors(elements)

	// 计算正文精准起始索引：必须落在所有前置锚点之后
	frontMaxEnd := 0
	for _, idx := range []int{declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx} {
		if idx >= 0 && idx+1 > frontMaxEnd {
			frontMaxEnd = idx + 1
		}
	}
	if bodyStartIdx >= 0 && bodyStartIdx >= frontMaxEnd {
		out.BodyStartIndex = bodyStartIdx
	} else {
		// 扫描所有前置区结束后的第一条正文边界
		out.BodyStartIndex = inferStudentBodyStart(elements, declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx)
	}

	// 确定首个非封面区锚点（声明 / 中摘 / 英摘 / 目录 / 正文）
	firstNonCover := minPositiveIdx(out.BodyStartIndex, declIdx, absCNIdx, absENIdx, tocIdx)
	if firstNonCover > 0 {
		// 区分“真封面” vs “只是无封面的摘要页顶部论文标题”
		coverElements := elements[:firstNonCover]
		hasRealCover, coverEnd, titleInAbsIdx := classifyStudentPreAbstractRegion(coverElements)
		if hasRealCover {
			out.HasCover = true
			out.CoverEndIndex = coverEnd
			for _, ce := range elements[:coverEnd] {
				if elementHasVisualDrawing(ce) {
					out.CoverHasVisualEmblem = true
				}
				if strings.HasPrefix(strings.TrimSpace(ce), "<w:tbl") && tableIsCoverInfoTable(ce) {
					out.CoverHasInfoTable = true
				}
			}
			if titleInAbsIdx >= 0 {
				out.AbstractPageHasTitle = true
				out.AbstractTitleIndex = titleInAbsIdx
			}
		} else if titleInAbsIdx >= 0 {
			out.AbstractPageHasTitle = true
			out.AbstractTitleIndex = titleInAbsIdx
		}
	}

	// 与模板对比封面骨架匹配度
	if skel != nil && skel.HasCover && out.HasCover {
		match := true
		if skel.CoverHasVisualEmblem && !out.CoverHasVisualEmblem {
			match = false
		}
		if skel.CoverHasInfoTable && !out.CoverHasInfoTable {
			match = false
		}
		out.CoverMatchesTemplateStructure = match
	}

	// 声明页区间
	if declIdx >= 0 && declIdx < out.BodyStartIndex {
		out.HasDeclaration = true
		out.DeclarationStart = declIdx
		out.DeclarationEnd = minIdxAfter(declIdx, out.BodyStartIndex, absCNIdx, absENIdx, tocIdx)
	}

	// 中文摘要、关键词区间与内容
	if absCNIdx >= 0 && absCNIdx < out.BodyStartIndex {
		out.AbstractCNStart = absCNIdx
		absEnd := minIdxAfter(absCNIdx, out.BodyStartIndex, kwCNIdx, absENIdx, kwENIdx, tocIdx)
		out.AbstractCNEnd = absEnd
		out.AbstractCNText = collectSectionParagraphTexts(elements[absCNIdx:absEnd], "中文摘要", "摘要")
	}
	if kwCNIdx >= 0 && kwCNIdx < out.BodyStartIndex {
		out.KeywordsCNStart = kwCNIdx
		kwEnd := minIdxAfter(kwCNIdx, out.BodyStartIndex, absENIdx, kwENIdx, tocIdx)
		// 关键词最多独占 2 段（标题段 + 内容段）
		if kwEnd > kwCNIdx+2 {
			kwEnd = kwCNIdx + 2
		}
		out.KeywordsCNEnd = kwEnd
		out.KeywordsCNList = collectKeywordItems(elements[kwCNIdx:kwEnd], "关键词")
	}

	// 英文摘要、关键词区间与内容
	if absENIdx >= 0 && absENIdx < out.BodyStartIndex {
		out.AbstractENStart = absENIdx
		absEnd := minIdxAfter(absENIdx, out.BodyStartIndex, kwENIdx, tocIdx)
		out.AbstractENEnd = absEnd
		out.AbstractENText = collectSectionParagraphTexts(elements[absENIdx:absEnd], "abstract")
	}
	if kwENIdx >= 0 && kwENIdx < out.BodyStartIndex {
		out.KeywordsENStart = kwENIdx
		kwEnd := minIdxAfter(kwENIdx, out.BodyStartIndex, tocIdx)
		if kwEnd > kwENIdx+2 {
			kwEnd = kwENIdx + 2
		}
		out.KeywordsENEnd = kwEnd
		out.KeywordsENList = collectKeywordItems(elements[kwENIdx:kwEnd], "keywords", "key words")
	}

	// 目录区间
	if tocIdx >= 0 && tocIdx < out.BodyStartIndex {
		out.HasTOC = true
		out.TOCStart = tocIdx
		out.TOCEnd = out.BodyStartIndex
	}

	// 汇总所有规范化学生封面字段
	collectStudentExtractedFields(elements, out, parsed, fallbackTitle)

	return out, nil
}

func locateStudentAnchors(elements []string) (declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx, bodyStartIdx int) {
	declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx, bodyStartIdx = -1, -1, -1, -1, -1, -1, -1
	for i, elem := range elements {
		if strings.HasPrefix(strings.TrimSpace(elem), "<w:tbl") {
			continue
		}
		txt := extractPlainText(elem)
		if txt == "" {
			continue
		}
		compact := compactAllWhitespace(txt)
		isDotTOC := strings.Contains(txt, "……") || strings.Contains(txt, "...") || strings.Contains(txt, "．．．")
		switch {
		case declIdx < 0 && i < 60 && tplDeclStartRegex.MatchString(compact):
			declIdx = i
		case absCNIdx < 0 && tplAbstractCNRegex.MatchString(txt):
			absCNIdx = i
		case kwCNIdx < 0 && tplKeywordsCNRegex.MatchString(txt):
			kwCNIdx = i
		case absENIdx < 0 && tplAbstractENRegex.MatchString(txt):
			absENIdx = i
		case kwENIdx < 0 && tplKeywordsENRegex.MatchString(txt):
			kwENIdx = i
		case tocIdx < 0 && tplTOCRegex.MatchString(txt):
			tocIdx = i
		case bodyStartIdx < 0 && !isDotTOC && !strings.HasPrefix(txt, "表") && !strings.HasPrefix(txt, "图") && tplBodyStartRegex.MatchString(strings.ToLower(txt)):
			if i >= 1 || absCNIdx >= 0 || tocIdx >= 0 {
				bodyStartIdx = i
			}
		}
	}
	return
}

func inferStudentBodyStart(elements []string, declIdx, absCNIdx, kwCNIdx, absENIdx, kwENIdx, tocIdx int) int {
	// 如果没有任何第1章匹配，先跳过所有前置区后的第一个非空非前置元素
	anchor := -1
	if tocIdx >= 0 {
		anchor = tocIdx
		for i := tocIdx + 1; i < len(elements); i++ {
			t := extractPlainText(elements[i])
			if t == "" {
				continue
			}
			// 目录条目常以页码结尾
			if strings.Contains(t, "……") || strings.Contains(t, "...") || regexp.MustCompile(`\s\d+$`).MatchString(t) {
				anchor = i
				continue
			}
			return i
		}
	}
	if kwENIdx >= 0 {
		anchor = kwENIdx
	} else if absENIdx >= 0 {
		return absENIdx + 2
	} else if kwCNIdx >= 0 {
		anchor = kwCNIdx
	} else if absCNIdx >= 0 {
		anchor = absCNIdx
	} else if declIdx >= 0 {
		anchor = declIdx
	}
	if anchor < 0 {
		// 连摘要和声明都没有：检查是否有封面，如果有，正文从封面后开始；如果也没有，从第 0 段开始保留
		return 0
	}
	// 如果停在关键词段（支持标题+内容最多两段）
	if anchor == kwCNIdx || anchor == kwENIdx {
		_, inlineBody := splitInlinePrefixAndBody(extractPlainText(elements[anchor]), "关键词", "keywords", "key words")
		if inlineBody != "" {
			return minInt(len(elements), anchor+1)
		}
		if anchor+1 < len(elements) && extractPlainText(elements[anchor+1]) != "" {
			return minInt(len(elements), anchor+2)
		}
		return minInt(len(elements), anchor+1)
	}
	if anchor == absCNIdx || anchor == absENIdx {
		_, inlineBody := splitInlinePrefixAndBody(extractPlainText(elements[anchor]), "中文摘要", "摘要", "abstract")
		if inlineBody != "" {
			return minInt(len(elements), anchor+1)
		}
	}
	// 若只有独立摘要，未见关键词：直到遇分段或长段后第一条
	if anchor+2 < len(elements) {
		return anchor + 2
	}
	return len(elements)
}

func classifyStudentPreAbstractRegion(front []string) (hasRealCover bool, coverEnd int, abstractTitleIdx int) {
	abstractTitleIdx = -1
	if len(front) == 0 {
		return false, 0, -1
	}

	// 检查是否存在显式封面表、图片、分页/分节符、或封面关键词
	lastBreak := -1
	hasTable := false
	hasVisual := false
	fieldHits := 0
	hasCoverKeyword := false

	for i, el := range front {
		if strings.Contains(el, "<w:sectPr") || strings.Contains(el, `<w:br w:type="page"`) || strings.Contains(el, "<w:pageBreakBefore") {
			if strings.Contains(el, "<w:pageBreakBefore") && !strings.Contains(el, "<w:sectPr") && extractPlainText(el) != "" {
				lastBreak = i - 1
			} else {
				lastBreak = i
			}
		}
		if elementHasVisualDrawing(el) {
			hasVisual = true
		}
		if strings.HasPrefix(strings.TrimSpace(el), "<w:tbl") {
			if tableIsCoverInfoTable(el) {
				hasTable = true
				fieldHits += 2
			}
			continue
		}
		txt := extractPlainText(el)
		if txt == "" {
			continue
		}
		if studentCoverPageKeyword.MatchString(compactAllWhitespace(txt)) {
			hasCoverKeyword = true
		}
		if m := studentFieldColonRegex.FindStringSubmatch(txt); len(m) == 3 {
			if k, _ := CanonicalCoverFieldKey(m[1]); k != "" {
				fieldHits++
			}
		}
	}

	hasRealCover = hasTable || hasVisual || fieldHits >= 2 || hasCoverKeyword || (lastBreak >= 0 && len(front) >= 2)
	if !hasRealCover {
		// 无封面时检查是否有一段短的非句子标题紧贴摘要前
		var nonEmpty []int
		for i, el := range front {
			if t := extractPlainText(el); t != "" {
				nonEmpty = append(nonEmpty, i)
			}
		}
		if len(nonEmpty) > 0 && len(nonEmpty) <= 2 {
			firstTxt := extractPlainText(front[nonEmpty[0]])
			if len([]rune(firstTxt)) <= 60 && !strings.ContainsAny(firstTxt, "。！？") {
				abstractTitleIdx = nonEmpty[0]
			}
		}
		return false, 0, abstractTitleIdx
	}

	// 有封面时，如果最后有分页/分节符且之后紧跟 1~2 行标题，那 1~2 行属于摘要页顶部标题，不应归进 CoverEndIndex
	if lastBreak >= 0 && lastBreak+1 < len(front) {
		var after []int
		for i := lastBreak + 1; i < len(front); i++ {
			if extractPlainText(front[i]) != "" && !strings.HasPrefix(strings.TrimSpace(front[i]), "<w:tbl") {
				after = append(after, i)
			}
		}
		if len(after) > 0 && len(after) <= 2 {
			return true, lastBreak + 1, after[0]
		}
	}
	return true, len(front), -1
}

func tableIsCoverInfoTable(tblXML string) bool {
	hits := 0
	for _, row := range tblRowSplitPattern.FindAllString(tblXML, -1) {
		cells := tblCellSplitPattern.FindAllString(row, -1)
		if len(cells) >= 1 {
			if k, _ := CanonicalCoverFieldKey(extractPlainText(cells[0])); k != "" {
				hits++
			}
		}
	}
	return hits >= 1
}

func collectSectionParagraphTexts(elems []string, matchLabels ...string) []string {
	var out []string
	for idx, el := range elems {
		if strings.HasPrefix(strings.TrimSpace(el), "<w:tbl") {
			continue
		}
		txt := extractPlainText(el)
		if txt == "" {
			continue
		}
		if idx == 0 {
			_, rem := splitInlinePrefixAndBody(txt, matchLabels...)
			if rem != "" {
				out = append(out, rem)
			}
			continue
		}
		out = append(out, txt)
	}
	return out
}

func collectKeywordItems(elems []string, matchLabels ...string) []string {
	var items []string
	for idx, el := range elems {
		txt := extractPlainText(el)
		if txt == "" {
			continue
		}
		if idx == 0 {
			_, rem := splitInlinePrefixAndBody(txt, matchLabels...)
			txt = rem
		}
		if txt == "" {
			continue
		}
		parts := strings.FieldsFunc(txt, func(r rune) bool {
			return r == '；' || r == ';' || r == '，' || r == ',' || r == '、'
		})
		for _, p := range parts {
			if tp := strings.TrimSpace(p); tp != "" && !isPlaceholderOrSampleValue(tp) {
				items = append(items, tp)
			}
		}
	}
	return items
}

func collectStudentExtractedFields(elements []string, out *StudentFrontMatter, parsed *paperparse.ParsedPaper, fallbackTitle string) {
	setIfValid := func(k, v string) {
		if k == "" {
			return
		}
		v = strings.TrimSpace(v)
		if isPlaceholderOrSampleValue(v) {
			return
		}
		if _, exists := out.ExtractedFields[k]; !exists {
			out.ExtractedFields[k] = v
		}
	}

	// 1. 从学生原稿实际封面与前置区域抽取表格和冒号字段
	limit := out.BodyStartIndex
	if out.CoverEndIndex > 0 && out.CoverEndIndex < limit {
		limit = out.CoverEndIndex
	}
	for i := 0; i < limit && i < len(elements); i++ {
		el := elements[i]
		if strings.HasPrefix(strings.TrimSpace(el), "<w:tbl") {
			lastKey := ""
			for _, row := range tblRowSplitPattern.FindAllString(el, -1) {
				cells := tblCellSplitPattern.FindAllString(row, -1)
				var nonEmpty []string
				for _, c := range cells {
					if ct := strings.TrimSpace(extractPlainText(c)); ct != "" {
						nonEmpty = append(nonEmpty, ct)
					}
				}
				if len(nonEmpty) >= 2 {
					k, _ := CanonicalCoverFieldKey(nonEmpty[0])
					val := strings.Join(nonEmpty[1:], " ")
					if k != "" {
						setIfValid(k, val)
						lastKey = k
					}
				} else if len(nonEmpty) == 1 && lastKey == "title" {
					v := strings.TrimSpace(nonEmpty[0])
					if strings.HasPrefix(v, "——") || strings.HasPrefix(v, "--") {
						setIfValid("subtitle", strings.TrimSpace(strings.TrimLeft(v, "—- ")))
					}
				}
			}
			continue
		}
		txt := extractPlainText(el)
		if txt == "" {
			continue
		}
		if m := studentFieldColonRegex.FindStringSubmatch(txt); len(m) == 3 {
			if k, _ := CanonicalCoverFieldKey(m[1]); k != "" {
				setIfValid(k, m[2])
				continue
			}
		}
		if strings.HasPrefix(txt, "——") || strings.HasPrefix(txt, "--") {
			setIfValid("subtitle", strings.TrimSpace(strings.TrimLeft(txt, "—- ")))
		}
		if m := regexp.MustCompile(`(20\d{2})\s*届`).FindStringSubmatch(txt); len(m) == 2 {
			setIfValid("year", m[1])
		}
		if regexp.MustCompile(`^(20\d{2})\s*年(?:\s*\d{1,2}\s*月)?`).MatchString(txt) {
			setIfValid("date", txt)
		}
	}

	// 2. 合并 parsed.CoverFields（若上方有未覆盖字段）
	if parsed != nil {
		for rawK, val := range parsed.CoverFields {
			if k, _ := CanonicalCoverFieldKey(rawK); k != "" {
				setIfValid(k, val)
			}
		}
		if len(out.AbstractCNText) == 0 && len(parsed.AbstractCN) > 0 {
			out.AbstractCNText = append([]string(nil), parsed.AbstractCN...)
		}
		if len(out.KeywordsCNList) == 0 && len(parsed.KeywordsCN) > 0 {
			out.KeywordsCNList = append([]string(nil), parsed.KeywordsCN...)
		}
		if len(out.AbstractENText) == 0 && len(parsed.AbstractEN) > 0 {
			out.AbstractENText = append([]string(nil), parsed.AbstractEN...)
		}
		if len(out.KeywordsENList) == 0 && len(parsed.KeywordsEN) > 0 {
			out.KeywordsENList = append([]string(nil), parsed.KeywordsEN...)
		}
	}

	// 3. 若 title 仍为空，检查摘要页顶部独立论文标题，或使用清洗后的 fallbackTitle
	if _, ok := out.ExtractedFields["title"]; !ok && out.AbstractTitleIndex >= 0 && out.AbstractTitleIndex < len(elements) {
		cand := extractPlainText(elements[out.AbstractTitleIndex])
		if !studentCoverPageKeyword.MatchString(cand) {
			setIfValid("title", cand)
		}
	}
	if _, ok := out.ExtractedFields["title"]; !ok && strings.TrimSpace(fallbackTitle) != "" {
		cleanTitle := strings.TrimSpace(fallbackTitle)
		cleanTitle = strings.TrimSuffix(cleanTitle, filepath.Ext(cleanTitle))
		cleanTitle = strings.TrimSpace(studentTitleSuffixTrimRegex.ReplaceAllString(cleanTitle, ""))
		if cleanTitle != "" && !strings.EqualFold(cleanTitle, "untitled") {
			setIfValid("title", cleanTitle)
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
