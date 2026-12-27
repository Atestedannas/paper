package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type sectionRoleKind string

const (
	sectionKindCover       sectionRoleKind = "cover"
	sectionKindFrontmatter sectionRoleKind = "frontmatter"
	sectionKindTOC         sectionRoleKind = "toc"
	sectionKindBody        sectionRoleKind = "body"
)

var (
	docSectPrPattern = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>|<w:sectPr\b[^>]*/>`)
	pgNumFmtPattern  = regexp.MustCompile(`\bw:fmt="([^"]+)"`)
)

// ApplyMultiSectionHeaderFooterAndPageNumbering 将模板页眉、页脚与分节页码策略按语义区间
// 精准映射到文档的各个节（封面/声明无页眉页码 -> 摘要/目录前置罗马页码 -> 正文及后置部分阿拉伯页码从起始页码开始并连续）。
func ApplyMultiSectionHeaderFooterAndPageNumbering(ctx context.Context, path string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (int, error) {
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
	rawDoc, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := ensureTerminalSectionAfterElements(string(rawDoc))
	sectCount := len(docSectPrPattern.FindAllStringIndex(docXML, -1))
	if sectCount == 0 {
		return 0, nil
	}
	if splitXML, splitChanged := ensureTemplateDrivenSections(docXML, profile, assignments); splitChanged {
		docXML = splitXML
		sectCount = len(docSectPrPattern.FindAllStringIndex(docXML, -1))
	}

	sectionKinds := classifyDocumentSections(docXML, sectCount, assignments)
	// 当正文页脚要求“第X页 共Y页”（依赖 SECTIONPAGES 统计正文总页数）且正文之后仅剩独立参考文献/致谢小节时，
	// 合并尾部同属正文区的冗余分节符（保留其段落换页语义），使全文阿拉伯页码总页数与 SECTIONPAGES 完全一致且不减少原稿总节数。
	if profile.RulePack.BodyPageWrapper == "chinese_total" {
		if mergedXML, merged := collapseTrailingBodySectionsWithPageBreak(docXML, sectionKinds); merged {
			docXML = mergedXML
			sectCount = len(docSectPrPattern.FindAllStringIndex(docXML, -1))
			sectionKinds = classifyDocumentSections(docXML, sectCount, assignments)
		}
	}
	if syncedXML, synced := ensureSectionsHaveTemplatePageSetup(docXML, profile.PageSetup); synced > 0 {
		docXML = syncedXML
	}
	coverMeta := extractQuickCoverSlotsFromDocXML(docXML)
	specs := buildSectionHeaderFooterSpecs(profile, sectionKinds, coverMeta)
	if len(specs) == 0 {
		if docXML != string(rawDoc) {
			if err := pkg.Set(documentTarget, []byte(docXML)); err != nil {
				return 0, err
			}
			if err := pkg.Write(path); err != nil {
				return 0, err
			}
			return 1, nil
		}
		return 0, nil
	}
	if docXML != string(rawDoc) {
		if err := pkg.Set(documentTarget, []byte(docXML)); err != nil {
			return 0, err
		}
	}
	changed, err := ooxmlpatch.ApplySectionHeaderFooterSpecs(pkg, documentTarget, specs)
	if err != nil {
		return 0, err
	}
	if docXML != string(rawDoc) && changed == 0 {
		changed = 1
	}
	if changed > 0 {
		if err := pkg.Write(path); err != nil {
			return 0, err
		}
	}
	return changed, nil
}

// ensureTerminalSectionAfterElements 检查最后一个 <w:sectPr> 之后是否仍有顶层内容元素。
// 在 OOXML 中分节符属于其前置内容；若末尾正文后缺少闭合 <w:sectPr>，自动在 </w:body> 前补全，
// 避免前置分节符吞并最后一节。
func ensureTerminalSectionAfterElements(documentXML string) string {
	sectLocs := docSectPrPattern.FindAllStringIndex(documentXML, -1)
	if len(sectLocs) == 0 {
		return documentXML
	}
	lastSectEnd := sectLocs[len(sectLocs)-1][1]
	tail := documentXML[lastSectEnd:]
	if !strings.Contains(tail, "<w:p") && !strings.Contains(tail, "<w:tbl") {
		return documentXML
	}
	bodyClose := strings.LastIndex(documentXML, "</w:body>")
	if bodyClose < 0 {
		return documentXML
	}
	return documentXML[:bodyClose] + `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` + documentXML[bodyClose:]
}

func classifyDocumentSections(documentXML string, sectCount int, assignments []roleclassify.Assignment) []sectionRoleKind {
	if sectCount <= 0 {
		return nil
	}
	if sectCount == 1 {
		return []sectionRoleKind{sectionKindBody}
	}
	remapped := remapRoleAssignments(documentXML, assignments)
	roleByElem := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if a.Index >= 0 && a.Role != "" {
			roleByElem[a.Index] = a.Role
		}
	}

	// 将顶层元素映射到所属分节索引（含该 <w:sectPr> 的元素属于当前闭合分节）
	elements := templateProfileDocElementPattern.FindAllString(documentXML, -1)
	elemSections := make([][]int, sectCount)
	curSec := 0
	for idx, elem := range elements {
		if curSec >= sectCount {
			curSec = sectCount - 1
		}
		elemSections[curSec] = append(elemSections[curSec], idx)
		if curSec < sectCount-1 && docSectPrPattern.MatchString(elem) {
			curSec++
		}
	}

	kinds := make([]sectionRoleKind, sectCount)
	seenFront := false
	seenBody := false
	for secIdx := 0; secIdx < sectCount; secIdx++ {
		if seenBody {
			kinds[secIdx] = sectionKindBody
			continue
		}
		hasCover, hasAbstract, hasTOC, hasBody := false, false, false, false
		var textBuf strings.Builder
		for _, elemIdx := range elemSections[secIdx] {
			role := roleByElem[elemIdx]
			switch {
			case role == "cover" || role == "cover_title" || role == "cover_field" || role == "declaration" || role == "title_cn" || role == "title_en" || strings.HasPrefix(role, "cover_"):
				hasCover = true
			case role == "toc_title" || role == "toc_entry" || strings.HasPrefix(role, "toc_"):
				hasTOC = true
			case role == "abstract_title" || role == "abstract_body" || role == "abstract_en_title" || role == "abstract_en_body" || role == "abstract_en" || role == "keywords_cn" || role == "keywords_en":
				hasAbstract = true
			case role == "heading_1" || role == "heading_2" || role == "heading_3" || role == "body" || role == "body_list" || role == "references_title" || role == "references" || role == "acknowledgements_title" || role == "acknowledgements" || role == "appendix_title" || role == "appendix":
				hasBody = true
			}
			if elemIdx < len(elements) {
				txt := strings.Join(strings.Fields(paragraphPlainText(elements[elemIdx])), "")
				textBuf.WriteString(txt)
				if !hasTOC && (txt == "目录" || txt == "目次") {
					hasTOC = true
				}
			}
		}
		rawText := textBuf.String()
		if !hasBody && (strings.Contains(rawText, "绪论") || strings.Contains(rawText, "引言")) && !hasAbstract && !hasTOC && !hasCover {
			hasBody = true
		}
		if hasBody && !hasTOC {
			kinds[secIdx] = sectionKindBody
			seenBody = true
			continue
		}
		if hasTOC && !hasAbstract {
			kinds[secIdx] = sectionKindTOC
			seenFront = true
			continue
		}
		if hasAbstract || hasTOC {
			kinds[secIdx] = sectionKindFrontmatter
			seenFront = true
			continue
		}
		if hasCover || (!seenFront && (strings.Contains(rawText, "学号") || strings.Contains(rawText, "指导教师") || strings.Contains(rawText, "原创性声明") || strings.Contains(rawText, "学位论文"))) {
			kinds[secIdx] = sectionKindCover
			continue
		}
		// 既无明确角色又无文本的兜底：最后一节固定归正文；前置第一空/杂节且尚未进入前置摘要则归封面，其余归前置。
		if secIdx == sectCount-1 {
			kinds[secIdx] = sectionKindBody
			seenBody = true
		} else if !seenFront && secIdx == 0 {
			kinds[secIdx] = sectionKindCover
		} else {
			kinds[secIdx] = sectionKindFrontmatter
			seenFront = true
		}
	}
	return kinds
}

func buildSectionHeaderFooterSpecs(profile *templateprofile.Profile, kinds []sectionRoleKind, coverMeta roleclassify.CoverMetadata) []ooxmlpatch.SectionHeaderFooterSpec {
	if profile == nil || len(kinds) == 0 {
		return nil
	}
	frontFmt := detectFrontPageFormat(profile)
	bodyFmt := detectBodyPageFormat(profile)
	bodyStart := profile.RulePack.BodyPageStart
	if bodyStart <= 0 && (bodyFmt != "" || profile.RulePack.PageNumbering != "") {
		bodyStart = 1
	}

	headerSpec := buildHeaderPolicySpec(profile)
	wantBodyHeader := headerSpec.Policy != "" || profile.Header.Exists || strings.TrimSpace(profile.RulePack.StaticHeaderText) != ""
	wantBodyFooter := bodyFmt != "" || profile.RulePack.PageNumbering != "" || profile.RulePack.BodyPageWrapper != "" || profile.Footer.Exists

	var bodyDefaultHeaderXML, bodyEvenHeaderXML string
	if wantBodyHeader {
		oddText := strings.TrimSpace(profile.RulePack.StaticHeaderText)
		if oddText == "" {
			oddText = strings.TrimSpace(headerSpec.OddText)
		}
		if oddText == "" {
			oddText = strings.TrimSpace(profile.Header.Text)
		}
		if oddText == "" {
			wantBodyHeader = false
		} else {
			if !strings.EqualFold(oddText, "chapter") {
				oddText = resolveStaticTemplateHeaderText(oddText, coverMeta)
			}
			bodyDefaultHeaderXML = ooxmlpatch.BuildHeaderXML(oddText, headerSpec)
			if headerSpec.Policy == "odd_even" || profile.HeaderEven.Exists {
				evenText := headerSpec.EvenText
				if strings.TrimSpace(evenText) == "" {
					evenText = profile.HeaderEven.Text
				}
				if strings.TrimSpace(evenText) != "" {
					evenText = resolveStaticTemplateHeaderText(evenText, coverMeta)
					bodyEvenHeaderXML = ooxmlpatch.BuildHeaderXML(evenText, headerSpec)
				}
			}
		}
	}

	footerSizeHalf := parseTemplateProfileTwips(profile.RulePack.FooterFontSizeHalfPt)
	if footerSizeHalf <= 0 {
		footerSizeHalf = parseTemplateProfileTwips(profile.Footer.FontSizeHalfPt)
	}
	var bodyFooterXML, frontFooterXML string
	if wantBodyFooter {
		bodyFooterXML = ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
			Policy:       profile.RulePack.PageNumbering,
			BodyFormat:   bodyFmt,
			BodyStart:    bodyStart,
			BodyWrapper:  profile.RulePack.BodyPageWrapper,
			FontSizeHalf: footerSizeHalf,
		})
	}
	if frontFmt != "" {
		// 前置罗马页码使用独立简洁居中 PAGE 域页脚
		frontFooterXML = ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
			Policy:       "body_arabic_footer_center",
			BodyFormat:   frontFmt,
			BodyStart:    1,
			FontSizeHalf: footerSizeHalf,
		})
	}

	specs := make([]ooxmlpatch.SectionHeaderFooterSpec, 0, len(kinds))
	firstFrontAssigned := false
	firstBodyAssigned := false
	for i, kind := range kinds {
		switch kind {
		case sectionKindCover:
			specs = append(specs, ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:    i,
				ClearHeader:     true,
				ClearFooter:     true,
				ClearPageNumber: true,
			})
		case sectionKindFrontmatter:
			spec := ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:     i,
				ClearHeader:      !profile.RulePack.HeaderStartsAtAbstract || !wantBodyHeader,
				ClearEvenFooter:  !profile.FooterEven.Exists,
				ClearFirstFooter: !profile.FooterFirst.Exists,
			}
			if profile.RulePack.HeaderStartsAtAbstract && wantBodyHeader {
				spec.DefaultHeaderXML = bodyDefaultHeaderXML
				spec.EvenHeaderXML = bodyEvenHeaderXML
				spec.ClearEvenHeader = bodyEvenHeaderXML == ""
				spec.ClearFirstHeader = true
			}
			if frontFmt != "" {
				spec.DefaultFooterXML = frontFooterXML
				spec.PageNumberFormat = frontFmt
				if !firstFrontAssigned {
					spec.PageNumberStart = 1
					firstFrontAssigned = true
				}
			}
			if spec.ClearHeader || spec.DefaultHeaderXML != "" || spec.DefaultFooterXML != "" || spec.PageNumberFormat != "" || spec.ClearEvenFooter || spec.ClearFirstFooter {
				specs = append(specs, spec)
			}
		case sectionKindTOC:
			spec := ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:     i,
				ClearHeader:      !profile.RulePack.HeaderStartsAtAbstract || !wantBodyHeader,
				ClearEvenFooter:  true,
				ClearFirstFooter: true,
			}
			if profile.RulePack.HeaderStartsAtAbstract && wantBodyHeader {
				spec.DefaultHeaderXML = bodyDefaultHeaderXML
				spec.EvenHeaderXML = bodyEvenHeaderXML
				spec.ClearEvenHeader = bodyEvenHeaderXML == ""
				spec.ClearFirstHeader = true
			}
			if profile.RulePack.TOCNoFooter {
				spec.ClearEvenFooter = true
				spec.ClearFirstFooter = true
				spec.ClearPageNumber = true
				spec.DefaultFooterXML = `<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p/></w:ftr>`
			} else if frontFmt != "" {
				spec.DefaultFooterXML = frontFooterXML
				spec.PageNumberFormat = frontFmt
				if !firstFrontAssigned {
					spec.PageNumberStart = 1
					firstFrontAssigned = true
				}
			}
			specs = append(specs, spec)
		case sectionKindBody:
			spec := ooxmlpatch.SectionHeaderFooterSpec{
				SectionIndex:     i,
				ClearHeader:      !wantBodyHeader,
				ClearEvenHeader:  wantBodyHeader && bodyEvenHeaderXML == "",
				ClearFirstHeader: wantBodyHeader && !profile.HeaderFirst.Exists,
				ClearEvenFooter:  !profile.FooterEven.Exists,
				ClearFirstFooter: !profile.FooterFirst.Exists,
				DefaultHeaderXML: bodyDefaultHeaderXML,
				EvenHeaderXML:    bodyEvenHeaderXML,
				DefaultFooterXML: bodyFooterXML,
				PageNumberFormat: bodyFmt,
			}
			if bodyFmt != "" && !firstBodyAssigned {
				spec.PageNumberStart = bodyStart
				firstBodyAssigned = true
			}
			if spec.ClearHeader || spec.ClearEvenHeader || spec.ClearFirstHeader || spec.ClearEvenFooter || spec.ClearFirstFooter ||
				spec.DefaultHeaderXML != "" || spec.EvenHeaderXML != "" || spec.DefaultFooterXML != "" || spec.PageNumberFormat != "" {
				specs = append(specs, spec)
			}
		}
	}
	return specs
}

func extractQuickCoverSlotsFromDocXML(docXML string) roleclassify.CoverMetadata {
	var meta roleclassify.CoverMetadata
	rowPat := regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	cellPat := regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	majorLinePat := regexp.MustCompile(`^专业\s*[:：]\s*(.+)$`)
	collegeLinePat := regexp.MustCompile(`^(?:学院|院系)\s*[:：]\s*(.+)$`)
	titleLinePat := regexp.MustCompile(`^(?:毕业论文|毕业设计|论文)?题目\s*[:：]\s*(.+)$`)
	dateLinePat := regexp.MustCompile(`20\d{2}\s*[年届]`)
	cleanVal := func(s string) string {
		s = strings.TrimSpace(s)
		return strings.Trim(s, "_＿ \t\u3000")
	}

	firstElems := templateProfileDocElementPattern.FindAllString(docXML, 45)
	for _, el := range firstElems {
		if strings.HasPrefix(el, "<w:tbl") {
			for _, row := range rowPat.FindAllString(el, -1) {
				cells := cellPat.FindAllString(row, -1)
				if len(cells) < 2 {
					continue
				}
				lbl := strings.Join(strings.Fields(paragraphPlainText(cells[0])), "")
				val := cleanVal(paragraphPlainText(cells[len(cells)-1]))
				if val == "" {
					continue
				}
				switch {
				case strings.Contains(lbl, "专业"):
					if meta.Major == "" {
						meta.Major = val
					}
				case strings.Contains(lbl, "学院") || strings.Contains(lbl, "院系"):
					if meta.College == "" {
						meta.College = val
					}
				case strings.Contains(lbl, "题目"):
					if meta.FullTitle == "" {
						meta.FullTitle = val
					}
				}
			}
			continue
		}
		txt := strings.TrimSpace(paragraphPlainText(el))
		if txt == "" {
			continue
		}
		compactLabel := strings.Join(strings.Fields(txt), "")
		if meta.Major == "" {
			if m := majorLinePat.FindStringSubmatch(compactLabel); len(m) == 2 {
				meta.Major = cleanVal(m[1])
			}
		}
		if meta.College == "" {
			if m := collegeLinePat.FindStringSubmatch(compactLabel); len(m) == 2 {
				meta.College = cleanVal(m[1])
			}
		}
		if meta.FullTitle == "" {
			if m := titleLinePat.FindStringSubmatch(txt); len(m) == 2 {
				meta.FullTitle = cleanVal(m[1])
			}
		}
		if meta.DateText == "" && dateLinePat.MatchString(txt) {
			meta.DateText = txt
		}
	}
	return meta
}

var (
	headerCJKGapPat       = regexp.MustCompile(`([\x{4e00}-\x{9fff}])[ \t]+([\x{4e00}-\x{9fff}])`)
	headerYearSlotPat     = regexp.MustCompile(`(?i)(?:202x|20xx|x{2,4}|_{2,})届`)
	headerMajorSlotPat    = regexp.MustCompile(`(?i)(?:x{2,4}|_{2,}|[（(]?专业名称[）)]?)专业`)
	headerCollegeSlotPat  = regexp.MustCompile(`(?i)(?:x{2,4}|_{2,}|某某)学院`)
	headerTitleSlotPat    = regexp.MustCompile(`(?:【\s*论文题目\s*】|\[\s*论文题目\s*\]|毕业论文题目|论文题目|题目名称)`)
	headerYearExtractPat  = regexp.MustCompile(`(20\d{2})`)
	headerYearInHeaderPat = regexp.MustCompile(`(20\d{2})届`)
)

func collapseCJKSpacesKeepLatin(s string) string {
	prev := s
	for {
		next := headerCJKGapPat.ReplaceAllString(prev, "$1$2")
		if next == prev {
			return next
		}
		prev = next
	}
}

func resolveStaticTemplateHeaderText(templateRaw string, cover roleclassify.CoverMetadata) string {
	txt := strings.TrimSpace(strings.Join(strings.Fields(templateRaw), " "))
	if txt == "" {
		return ""
	}
	// 处理“或”连接的论文/设计双示例页眉，优先保留“本科毕业论文”分支
	if idx := strings.Index(txt, " 或 "); idx > 0 && strings.Contains(txt[:idx], "本科毕业论文") {
		txt = strings.TrimSpace(txt[:idx])
	}
	txt = strings.ReplaceAll(txt, "本科毕业论文/设计", "本科毕业论文")
	txt = strings.ReplaceAll(txt, "本科毕业论文 / 设计", "本科毕业论文")
	txt = collapseCJKSpacesKeepLatin(txt)

	year := ""
	if m := headerYearExtractPat.FindStringSubmatch(cover.DateText); len(m) == 2 {
		year = m[1]
	} else if m := headerYearInHeaderPat.FindStringSubmatch(txt); len(m) == 2 {
		year = m[1]
	}
	if year != "" {
		txt = headerYearSlotPat.ReplaceAllString(txt, year+"届")
	}
	if major := strings.TrimSpace(cover.Major); major != "" {
		major = strings.TrimSuffix(major, "专业")
		txt = headerMajorSlotPat.ReplaceAllString(txt, major+"专业")
	}
	if college := strings.TrimSpace(cover.College); college != "" {
		if !strings.HasSuffix(college, "学院") {
			college += "学院"
		}
		txt = headerCollegeSlotPat.ReplaceAllString(txt, college)
	}
	if title := strings.TrimSpace(cover.FullTitle); title != "" {
		txt = headerTitleSlotPat.ReplaceAllString(txt, title)
	}
	return txt
}

func collapseTrailingBodySectionsWithPageBreak(docXML string, kinds []sectionRoleKind) (string, bool) {
	// 至少在原文档具备 Cover+Abstract+TOC+2个Body节 (>=5节) 时合并尾部正文分节符，确保至少保留4节且正文共用同一个 SECTIONPAGES
	if len(kinds) < 5 {
		return docXML, false
	}
	bodyIndices := []int{}
	for i, k := range kinds {
		if k == sectionKindBody {
			bodyIndices = append(bodyIndices, i)
		}
	}
	if len(bodyIndices) < 2 {
		return docXML, false
	}
	dropSet := map[int]bool{}
	for i := 0; i < len(bodyIndices)-1; i++ {
		dropSet[bodyIndices[i]] = true
	}
	locs := docSectPrPattern.FindAllStringIndex(docXML, -1)
	if len(locs) != len(kinds) {
		return docXML, false
	}
	var out strings.Builder
	out.Grow(len(docXML))
	cursor := 0
	for secIdx, loc := range locs {
		if !dropSet[secIdx] {
			continue
		}
		if loc[0] > cursor {
			out.WriteString(docXML[cursor:loc[0]])
		}
		cursor = loc[1]
	}
	if cursor == 0 {
		return docXML, false
	}
	if cursor < len(docXML) {
		rest := docXML[cursor:]
		// 确保被合并分节符之后的第一个标题段保留 <w:pageBreakBefore/> 另页起特性
		nextPOpen := strings.Index(rest, "<w:p")
		if nextPOpen >= 0 {
			nextPEnd := strings.Index(rest[nextPOpen:], "</w:p>")
			if nextPEnd > 0 {
				nextPara := rest[nextPOpen : nextPOpen+nextPEnd+len("</w:p>")]
				if strings.TrimSpace(paragraphPlainText(nextPara)) != "" && !strings.Contains(nextPara, "<w:pageBreakBefore") {
					patchedPara := nextPara
					if pPrLoc := paragraphPropertiesPattern.FindStringIndex(nextPara); pPrLoc != nil {
						inner := elementInnerBody(nextPara[pPrLoc[0]:pPrLoc[1]], "w:pPr")
						patchedPara = nextPara[:pPrLoc[0]] + `<w:pPr><w:pageBreakBefore/>` + inner + `</w:pPr>` + nextPara[pPrLoc[1]:]
					} else if openEnd := strings.Index(nextPara, ">"); openEnd >= 0 {
						patchedPara = nextPara[:openEnd+1] + `<w:pPr><w:pageBreakBefore/></w:pPr>` + nextPara[openEnd+1:]
					}
					rest = rest[:nextPOpen] + patchedPara + rest[nextPOpen+nextPEnd+len("</w:p>"):]
				}
			}
		}
		out.WriteString(rest)
	}
	return out.String(), true
}

// ensureTemplateDrivenSectionsForSingleSectionDoc 保留兼容包装，实际由泛化后的 ensureTemplateDrivenSections 执行。
func ensureTemplateDrivenSectionsForSingleSectionDoc(docXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, bool) {
	return ensureTemplateDrivenSections(docXML, profile, assignments)
}

// ensureTemplateDrivenSections 严格依据用户上传模板对封面/摘要/目录/正文的页眉与页码差异需求，
// 在单节文档或混乱多节文档（如仅末尾有分节符、封面/摘要/正文仍挤在同一节）中，
// 仅对尚未分节的前置语义边界自动补充 <w:sectPr><w:type w:val="nextPage"/></w:sectPr>；
// 只增不删已有分节符，确保通过结构保全校验且不重复插入多余分节。
func ensureTemplateDrivenSections(docXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, bool) {
	if profile == nil {
		return docXML, false
	}
	frontFmt := detectFrontPageFormat(profile)
	bodyFmt := detectBodyPageFormat(profile)
	headerSpec := buildHeaderPolicySpec(profile)
	wantBodyHeader := headerSpec.Policy != "" || profile.Header.Exists || strings.TrimSpace(profile.RulePack.StaticHeaderText) != ""
	if wantBodyHeader {
		oddText := firstNonEmptyTrimmed(profile.RulePack.StaticHeaderText, headerSpec.OddText, profile.Header.Text)
		if oddText == "" {
			wantBodyHeader = false
		}
	}
	wantBodyFooter := bodyFmt != "" || profile.RulePack.PageNumbering != "" || profile.RulePack.BodyPageWrapper != "" || profile.Footer.Exists

	// 若模板本身不要求任何页眉或页码配置，保持原节结构不变
	if !wantBodyHeader && !wantBodyFooter && frontFmt == "" && !profile.RulePack.TOCNoFooter {
		return docXML, false
	}

	spans := templateProfileDocElementPattern.FindAllStringIndex(docXML, -1)
	if len(spans) < 2 {
		return docXML, false
	}
	// 计算每个顶层元素当前所属的分节索引（包含 <w:sectPr> 的元素属于当前闭合分节）
	elemSecIdx := make([]int, len(spans))
	curSec := 0
	for idx, span := range spans {
		elemSecIdx[idx] = curSec
		if docSectPrPattern.MatchString(docXML[span[0]:span[1]]) {
			curSec++
		}
	}

	remapped := remapRoleAssignments(docXML, assignments)
	roleByElem := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if a.Index >= 0 && a.Role != "" {
			roleByElem[a.Index] = a.Role
		}
	}

	// 追踪前置各区边界（严格只取正文开始前的最后一个元素，避免破坏正文）
	const (
		phaseNone  = 0
		phaseCover = 1
		phaseFront = 2
		phaseTOC   = 3
		phaseBody  = 4
	)
	phase := phaseNone
	lastCoverIdx := -1
	firstFrontIdx := -1
	lastFrontIdx := -1
	firstTOCIdx := -1
	lastTOCIdx := -1
	firstBodyIdx := -1

	for idx, span := range spans {
		elem := docXML[span[0]:span[1]]
		if docSectPrPattern.MatchString(elem) && !strings.Contains(elem, "<w:t") && !strings.Contains(elem, "<w:tbl") {
			// 孤立节属性占位段不作为内容节点
			continue
		}
		role := roleByElem[idx]
		txt := strings.Join(strings.Fields(paragraphPlainText(elem)), "")

		elemPhase := classifySingleSectionElemPhase(elem, role, txt)
		// 封面节已经闭合后，位于新节中的内封/摘要页题目（title/subtitle）应归入前置摘要区，避免被误归入封面而多插分节符
		if phase == phaseCover && lastCoverIdx >= 0 && elemSecIdx[idx] != elemSecIdx[lastCoverIdx] &&
			(role == "title" || role == "subtitle") {
			elemPhase = phaseFront
		}
		if elemPhase == phaseBody {
			if firstBodyIdx < 0 {
				firstBodyIdx = idx
			}
			phase = phaseBody
			break
		}
		switch elemPhase {
		case phaseCover:
			if phase <= phaseCover {
				phase = phaseCover
				lastCoverIdx = idx
			}
		case phaseFront:
			if phase <= phaseFront {
				phase = phaseFront
				if firstFrontIdx < 0 {
					firstFrontIdx = idx
				}
				lastFrontIdx = idx
			}
		case phaseTOC:
			if phase <= phaseTOC {
				phase = phaseTOC
				if firstTOCIdx < 0 {
					firstTOCIdx = idx
				}
				lastTOCIdx = idx
			}
		default:
			// 无特定角色的过渡段仅在当前语义阶段所处分节内延伸，严禁跨过已有 <w:sectPr> 边界
			switch phase {
			case phaseCover:
				if lastCoverIdx < 0 || elemSecIdx[idx] == elemSecIdx[lastCoverIdx] {
					lastCoverIdx = idx
				}
			case phaseFront:
				if lastFrontIdx < 0 || elemSecIdx[idx] == elemSecIdx[lastFrontIdx] {
					lastFrontIdx = idx
				}
			case phaseTOC:
				if lastTOCIdx < 0 || elemSecIdx[idx] == elemSecIdx[lastTOCIdx] {
					lastTOCIdx = idx
				}
			}
		}
	}

	if firstBodyIdx < 0 {
		return docXML, false
	}
	hasCover := lastCoverIdx >= 0 && lastCoverIdx < firstBodyIdx
	hasFront := lastFrontIdx > lastCoverIdx && lastFrontIdx < firstBodyIdx
	hasTOC := lastTOCIdx > lastCoverIdx && lastTOCIdx > lastFrontIdx && lastTOCIdx < firstBodyIdx

	var splitIndices []int
	// 1. 封面后分节：对比封面末段与下一语义阶段首段的分节号，避免紧邻空 <w:sectPr> 占位段引发重复插节
	afterCoverIdx := -1
	for _, cand := range []int{firstFrontIdx, firstTOCIdx, firstBodyIdx} {
		if cand > lastCoverIdx {
			afterCoverIdx = cand
			break
		}
	}
	if hasCover && (wantBodyHeader || wantBodyFooter || frontFmt != "") &&
		afterCoverIdx >= 0 && elemSecIdx[lastCoverIdx] == elemSecIdx[afterCoverIdx] {
		splitIndices = append(splitIndices, lastCoverIdx)
	}
	// 2. 摘要与目录之间分节：仅当模板要求“目录页无页脚”且摘要末段与目录首段仍处同一节
	if hasFront && hasTOC && firstTOCIdx >= 0 && profile.RulePack.TOCNoFooter &&
		elemSecIdx[lastFrontIdx] == elemSecIdx[firstTOCIdx] {
		splitIndices = append(splitIndices, lastFrontIdx)
	}
	// 3. 前置区（摘要/目录）与正文之间分节：仅当前置末段与正文首段尚处同一节时补齐
	preBodyEndIdx := lastTOCIdx
	if preBodyEndIdx < lastFrontIdx {
		preBodyEndIdx = lastFrontIdx
	}
	needPreBodyToBodySplit := (frontFmt != "" && frontFmt != bodyFmt) ||
		(frontFmt != "" && profile.RulePack.BodyPageStart > 0) ||
		(!profile.RulePack.HeaderStartsAtAbstract && wantBodyHeader) ||
		profile.RulePack.TOCNoFooter ||
		(wantBodyFooter && frontFmt == "")
	if (hasFront || hasTOC) && preBodyEndIdx >= 0 && preBodyEndIdx < firstBodyIdx && needPreBodyToBodySplit &&
		elemSecIdx[preBodyEndIdx] == elemSecIdx[firstBodyIdx] {
		splitIndices = append(splitIndices, preBodyEndIdx)
	}

	if len(splitIndices) == 0 {
		return docXML, false
	}

	// 去重并按升序排序，再从后往前插入，避免字节偏移错位
	sort.Ints(splitIndices)
	deduped := splitIndices[:0]
	for _, idx := range splitIndices {
		if len(deduped) == 0 || deduped[len(deduped)-1] != idx {
			deduped = append(deduped, idx)
		}
	}
	splitIndices = deduped

	updated := docXML
	inserted := 0
	for i := len(splitIndices) - 1; i >= 0; i-- {
		idx := splitIndices[i]
		if idx < 0 || idx >= len(spans) {
			continue
		}
		start, end := spans[idx][0], spans[idx][1]
		elem := updated[start:end]
		if docSectPrPattern.MatchString(elem) {
			continue
		}
		var replacement string
		if strings.HasPrefix(elem, "<w:tbl") {
			replacement = elem + `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`
		} else {
			replacement = injectNextPageSectPrIntoParagraph(elem)
		}
		if replacement != elem {
			updated = updated[:start] + replacement + updated[end:]
			inserted++
		}
	}
	if inserted == 0 {
		return docXML, false
	}
	return updated, true
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func classifySingleSectionElemPhase(elem, role, compactText string) int {
	switch {
	case role == "cover" || role == "cover_title" || role == "cover_field" || role == "declaration" ||
		role == "title_cn" || role == "title_en" || strings.HasPrefix(role, "cover_"):
		return 1
	case role == "abstract_title" || role == "abstract_body" || role == "abstract_en_title" ||
		role == "abstract_en_body" || role == "abstract_en" || role == "keywords_cn" || role == "keywords_en":
		return 2
	case role == "toc_title" || role == "toc_entry" || strings.HasPrefix(role, "toc_"):
		return 3
	case role == "heading_1" || role == "heading_2" || role == "heading_3" || role == "heading_4" ||
		role == "body" || role == "body_list" || role == "references_title" || role == "references" ||
		role == "acknowledgements_title" || role == "acknowledgements" || role == "appendix_title" || role == "appendix":
		return 4
	}
	if strings.Contains(elem, "TOC \\o") || compactText == "目录" || compactText == "目次" {
		return 3
	}
	if strings.Contains(compactText, "原创性声明") || strings.Contains(compactText, "授权书") ||
		strings.Contains(compactText, "指导教师") || strings.Contains(compactText, "学号") {
		return 1
	}
	if compactText == "摘要" || strings.HasPrefix(compactText, "摘要：") || strings.HasPrefix(compactText, "摘要:") ||
		strings.EqualFold(compactText, "Abstract") || strings.HasPrefix(strings.ToLower(compactText), "abstract:") ||
		strings.HasPrefix(compactText, "关键词") || strings.HasPrefix(strings.ToLower(compactText), "keywords") || strings.HasPrefix(strings.ToLower(compactText), "key words") {
		return 2
	}
	if regexp.MustCompile(`^(?:第[一二三四五六七八九十百零]+章|[1-9]\d*(?:\.\d+)*\s*\S+)`).MatchString(compactText) {
		return 4
	}
	return 0
}

func injectNextPageSectPrIntoParagraph(paraXML string) string {
	sectTag := `<w:sectPr><w:type w:val="nextPage"/></w:sectPr>`
	if pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML); pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		if strings.Contains(pPr, "</w:pPr>") {
			return paraXML[:pPrLoc[1]-len("</w:pPr>")] + sectTag + `</w:pPr>` + paraXML[pPrLoc[1]:]
		}
		if strings.HasSuffix(pPr, "/>") {
			return paraXML[:pPrLoc[0]] + `<w:pPr>` + sectTag + `</w:pPr>` + paraXML[pPrLoc[1]:]
		}
	}
	if openEnd := strings.Index(paraXML, ">"); openEnd >= 0 {
		return paraXML[:openEnd+1] + `<w:pPr>` + sectTag + `</w:pPr>` + paraXML[openEnd+1:]
	}
	return paraXML
}

func detectFrontPageFormat(profile *templateprofile.Profile) string {
	if fmtVal := strings.TrimSpace(profile.RulePack.FrontPageFormat); fmtVal != "" {
		return fmtVal
	}
	switch strings.TrimSpace(profile.RulePack.PageNumbering) {
	case "front_roman_body_arabic_center", "front_upper_roman_body_arabic":
		return "upperRoman"
	case "front_lower_roman_body_arabic":
		return "lowerRoman"
	}
	// 兜底检查模板 Sections 里是否已记录前节罗马格式
	for _, sec := range profile.Sections {
		if m := pgNumFmtPattern.FindStringSubmatch(sec.SectionBreakType); len(m) == 2 {
			if m[1] == "upperRoman" || m[1] == "lowerRoman" {
				return m[1]
			}
		}
	}
	return ""
}

func detectBodyPageFormat(profile *templateprofile.Profile) string {
	if fmtVal := strings.TrimSpace(profile.RulePack.BodyPageFormat); fmtVal != "" {
		return fmtVal
	}
	if strings.TrimSpace(profile.RulePack.PageNumbering) != "" || profile.Footer.HasPageField {
		return "decimal"
	}
	return ""
}

func buildHeaderPolicySpec(profile *templateprofile.Profile) ooxmlpatch.HeaderFooterPolicySpec {
	sizeHalf := 18
	if parsed := parseTemplateProfileTwips(profile.Header.FontSizeHalfPt); parsed > 0 {
		sizeHalf = parsed
	}
	font := strings.TrimSpace(profile.Header.FontEastAsia)
	if font == "" {
		font = "宋体"
	}
	line := strings.TrimSpace(profile.RulePack.HeaderLine)
	if line == "" && profile.Header.HasDoubleLine {
		line = "double"
	} else if line == "" && profile.Header.HasUnderline {
		line = "single"
	}
	return ooxmlpatch.HeaderFooterPolicySpec{
		Policy:       strings.TrimSpace(profile.RulePack.HeaderPolicy),
		OddText:      strings.TrimSpace(profile.RulePack.OddHeaderText),
		EvenText:     strings.TrimSpace(profile.RulePack.EvenHeaderText),
		HeaderLine:   line,
		FontEastAsia: font,
		FontASCII:    strings.TrimSpace(profile.Header.FontAscii),
		FontSizeHalf: sizeHalf,
	}
}
