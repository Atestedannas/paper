package templateapply

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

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
	if tocBreakXML, tocBroken := ensureTOCTitlePageBreakBefore(docXML, assignments); tocBroken {
		docXML = tocBreakXML
	}
	if backKeepXML, backKept := ensureBackmatterTitlesKeepNext(docXML, assignments); backKept {
		docXML = backKeepXML
	}
	coverMeta := extractQuickCoverSlotsFromDocXML(docXML)
	styleRefTarget := detectHeading1StyleRefTargetForDoc(pkg, docXML, assignments)
	specs := buildSectionHeaderFooterSpecsWithStyleRef(profile, sectionKinds, coverMeta, styleRefTarget)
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

// ensureBackmatterTitlesKeepNext 确保“参考文献”、“致谢”、“附录”等一级后置大节标题与紧随条目同页，
// 防止即使模板未单独提取对应标题样式规则时，标题仍孤立落在页底（如 XJAU p17 / ZJU p19）。
func ensureBackmatterTitlesKeepNext(documentXML string, assignments []roleclassify.Assignment) (string, bool) {
	if strings.TrimSpace(documentXML) == "" {
		return documentXML, false
	}
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) < 2 {
		return documentXML, false
	}
	remapped := remapRoleAssignments(documentXML, assignments)
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if a.Index >= 0 && a.Role != "" {
			roleByIndex[a.Index] = a.Role
		}
	}
	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	changed := false
	for i, loc := range locs {
		out.WriteString(documentXML[cursor:loc[0]])
		elem := documentXML[loc[0]:loc[1]]
		if strings.HasPrefix(elem, "<w:p") &&
			!strings.Contains(elem, "<w:sectPr") &&
			!strings.Contains(elem, "PAGEREF") &&
			!strings.Contains(elem, "TOC ") &&
			!strings.Contains(elem, "<w:keepNext") {
			txt := strings.Join(strings.Fields(paragraphPlainText(elem)), "")
			role := roleByIndex[i]
			isBackTitle := role == "references_title" || role == "acknowledgements_title" || role == "appendix_title" ||
				txt == "参考文献" || txt == "致谢" || txt == "附录" || strings.EqualFold(txt, "References") || strings.EqualFold(txt, "Acknowledgements")
			if isBackTitle && i+1 < len(locs) {
				patched, _ := applyLegacyParagraphSpec(elem, ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
				if patched != elem {
					elem = patched
					changed = true
				}
			}
		}
		out.WriteString(elem)
		cursor = loc[1]
	}
	if !changed {
		return documentXML, false
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), true
}

// ensureTOCTitlePageBreakBefore 确保“目录”/“目次”标题在前文无分节符隔开时自动另起新页，
// 防止摘要/Keywords 末尾直接紧接目录标题。
func ensureTOCTitlePageBreakBefore(documentXML string, assignments []roleclassify.Assignment) (string, bool) {
	if strings.TrimSpace(documentXML) == "" {
		return documentXML, false
	}
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) < 2 {
		return documentXML, false
	}
	remapped := remapRoleAssignments(documentXML, assignments)
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if a.Index >= 0 && a.Role != "" {
			roleByIndex[a.Index] = a.Role
		}
	}
	seenPrevNonEmpty := false
	prevHasSectPr := false
	for i, loc := range locs {
		elem := documentXML[loc[0]:loc[1]]
		if !strings.HasPrefix(elem, "<w:p") {
			if strings.HasPrefix(elem, "<w:tbl") {
				seenPrevNonEmpty = true
				prevHasSectPr = false
			}
			continue
		}
		txt := strings.Join(strings.Fields(paragraphPlainText(elem)), "")
		isTOCTitle := roleByIndex[i] == "toc_title" || txt == "目录" || txt == "目次"
		if isTOCTitle && (txt == "目录" || txt == "目次") {
			if !seenPrevNonEmpty || prevHasSectPr ||
				strings.Contains(elem, "<w:pageBreakBefore") ||
				strings.Contains(elem, `<w:br w:type="page"`) {
				return documentXML, false
			}
			patched, _ := applyLegacyParagraphSpec(elem, ooxmlpatch.ParagraphPropertiesSpec{PageBreakBefore: true})
			if patched == elem {
				return documentXML, false
			}
			return documentXML[:loc[0]] + patched + documentXML[loc[1]:], true
		}
		if strings.Contains(elem, "<w:sectPr") {
			prevHasSectPr = true
			if txt != "" {
				seenPrevNonEmpty = true
			}
			continue
		}
		if txt != "" || strings.Contains(elem, "<w:drawing") || strings.Contains(elem, "<w:pict") {
			seenPrevNonEmpty = true
			prevHasSectPr = false
		}
	}
	return documentXML, false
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

	type secFlags struct {
		hasCover       bool
		hasAbstract    bool
		hasTOC         bool
		hasBody        bool
		hasBodyHeading bool
		rawText        string
	}
	flags := make([]secFlags, sectCount)
	lastPreBodySec := -1
	seenPureBodyHeading := false
	for secIdx := 0; secIdx < sectCount; secIdx++ {
		var f secFlags
		var textBuf strings.Builder
		for _, elemIdx := range elemSections[secIdx] {
			role := roleByElem[elemIdx]
			switch {
			case role == "cover" || role == "cover_title" || role == "cover_field" || role == "declaration" || role == "title_cn" || role == "title_en" || strings.HasPrefix(role, "cover_"):
				f.hasCover = true
			case role == "toc_title" || role == "toc_entry" || strings.HasPrefix(role, "toc_"):
				f.hasTOC = true
			case role == "abstract_title" || role == "abstract_body" || role == "abstract_en_title" || role == "abstract_en_body" || role == "abstract_en" || role == "keywords_cn" || role == "keywords_en":
				f.hasAbstract = true
			case role == "heading_1" || role == "body_start" || role == "references_title" || role == "acknowledgements_title" || role == "appendix_title":
				f.hasBody = true
				f.hasBodyHeading = true
			case role == "heading_2" || role == "heading_3" || role == "body" || role == "body_list" || role == "references" || role == "acknowledgements" || role == "appendix":
				f.hasBody = true
			}
			if elemIdx < len(elements) {
				txt := strings.Join(strings.Fields(paragraphPlainText(elements[elemIdx])), "")
				textBuf.WriteString(txt)
				if !f.hasTOC && (txt == "目录" || txt == "目次") {
					f.hasTOC = true
				}
			}
		}
		f.rawText = textBuf.String()
		if !f.hasAbstract && !f.hasTOC && isFrontCoverOrManualText(f.rawText) {
			f.hasCover = true
		}
		if !f.hasBody && (strings.Contains(f.rawText, "绪论") || strings.Contains(f.rawText, "引言")) && !f.hasAbstract && !f.hasTOC && !f.hasCover {
			f.hasBody = true
			f.hasBodyHeading = true
		}
		flags[secIdx] = f
		if !seenPureBodyHeading {
			if f.hasBodyHeading && !f.hasCover && !f.hasTOC {
				seenPureBodyHeading = true
			} else if f.hasAbstract || f.hasTOC {
				lastPreBodySec = secIdx
			}
		}
	}

	kinds := make([]sectionRoleKind, sectCount)
	seenFront := false
	seenBody := false
	for secIdx := 0; secIdx < sectCount; secIdx++ {
		f := flags[secIdx]
		inPreBodyZone := secIdx <= lastPreBodySec
		if !inPreBodyZone && seenBody {
			kinds[secIdx] = sectionKindBody
			continue
		}
		if !seenFront && !f.hasAbstract && !f.hasTOC && (f.hasCover || (!f.hasBodyHeading && isFrontCoverOrManualText(f.rawText))) {
			kinds[secIdx] = sectionKindCover
			continue
		}
		if !inPreBodyZone && f.hasBodyHeading && !f.hasTOC {
			kinds[secIdx] = sectionKindBody
			seenBody = true
			continue
		}
		if f.hasTOC && !f.hasAbstract {
			kinds[secIdx] = sectionKindTOC
			seenFront = true
			continue
		}
		if f.hasAbstract || f.hasTOC {
			kinds[secIdx] = sectionKindFrontmatter
			seenFront = true
			continue
		}
		if !inPreBodyZone && f.hasBody && !f.hasTOC && !f.hasAbstract {
			kinds[secIdx] = sectionKindBody
			seenBody = true
			continue
		}
		if inPreBodyZone {
			if !seenFront {
				kinds[secIdx] = sectionKindCover
			} else {
				kinds[secIdx] = sectionKindFrontmatter
			}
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

// isFrontCoverOrManualText 判断节文本是否属于前置封面、声明、承诺书、授权书或过程手册表单（任务书/评阅书/答辩表）。
func isFrontCoverOrManualText(rawText string) bool {
	for _, kw := range []string{
		"原创性声明", "诚信承诺", "使用授权声明", "授权书", "评阅教师", "答辩情况", "答辩及综合成绩",
		"任务书", "学位论文", "学号", "指导教师", "本科生毕业设计", "本科毕业设计", "本科毕业论文",
	} {
		if strings.Contains(rawText, kw) {
			return true
		}
	}
	return false
}

func buildSectionHeaderFooterSpecs(profile *templateprofile.Profile, kinds []sectionRoleKind, coverMeta roleclassify.CoverMetadata) []ooxmlpatch.SectionHeaderFooterSpec {
	return buildSectionHeaderFooterSpecsWithStyleRef(profile, kinds, coverMeta, "")
}

func buildSectionHeaderFooterSpecsWithStyleRef(profile *templateprofile.Profile, kinds []sectionRoleKind, coverMeta roleclassify.CoverMetadata, styleRefTarget string) []ooxmlpatch.SectionHeaderFooterSpec {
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
	canEmitStyleRef := styleRefTarget != noSafeHeading1StyleRef
	if canEmitStyleRef && strings.TrimSpace(styleRefTarget) != "" {
		headerSpec.StyleRefTarget = styleRefTarget
	}
	wantBodyHeader := headerSpec.Policy != "" || profile.Header.Exists || strings.TrimSpace(profile.RulePack.StaticHeaderText) != ""
	wantBodyFooter := bodyFmt != "" || profile.RulePack.PageNumbering != "" || profile.RulePack.BodyPageWrapper != "" || profile.Footer.Exists

	var bodyDefaultHeaderXML, bodyEvenHeaderXML string
	if wantBodyHeader {
		var oddText string
		if headerSpec.Policy == "odd_even" {
			oddText = strings.TrimSpace(headerSpec.OddText)
			if oddText == "" {
				oddText = strings.TrimSpace(profile.Header.Text)
			}
			if oddText == "" {
				oddText = strings.TrimSpace(profile.RulePack.StaticHeaderText)
			}
		} else {
			oddText = strings.TrimSpace(profile.RulePack.StaticHeaderText)
			if oddText == "" {
				oddText = strings.TrimSpace(headerSpec.OddText)
			}
			if oddText == "" {
				oddText = strings.TrimSpace(profile.Header.Text)
			}
		}
		if headerSpec.Policy == "odd_even" || profile.HeaderEven.Exists {
			evenText := headerSpec.EvenText
			if strings.TrimSpace(evenText) == "" {
				evenText = profile.HeaderEven.Text
			}
			if strings.TrimSpace(evenText) != "" {
				evenText = resolveStaticTemplateHeaderText(evenText, coverMeta)
				if isTemplateSampleChapterHeaderText(evenText) {
					evenText = "chapter"
				}
				if strings.EqualFold(evenText, "chapter") && !canEmitStyleRef {
					evenText = ""
				}
				if evenText != "" {
					bodyEvenHeaderXML = ooxmlpatch.BuildHeaderXML(evenText, headerSpec)
				}
			}
		}
		if oddText == "" {
			if headerSpec.Policy == "odd_even" && bodyEvenHeaderXML != "" {
				bodyDefaultHeaderXML = bodyEvenHeaderXML
			} else {
				wantBodyHeader = false
			}
		} else {
			if !strings.EqualFold(oddText, "chapter") {
				oddText = resolveStaticTemplateHeaderText(oddText, coverMeta)
				if isTemplateSampleChapterHeaderText(oddText) {
					oddText = "chapter"
				}
			}
			if strings.EqualFold(oddText, "chapter") && !canEmitStyleRef {
				fallback := resolveStaticTemplateHeaderText(profile.RulePack.StaticHeaderText, coverMeta)
				if isTemplateSampleChapterHeaderText(fallback) {
					fallback = ""
				}
				if fallback == "" {
					fallback = strings.TrimSpace(coverMeta.FullTitle)
				}
				oddText = fallback
			}
			if oddText == "" {
				if headerSpec.Policy == "odd_even" && bodyEvenHeaderXML != "" {
					bodyDefaultHeaderXML = bodyEvenHeaderXML
				} else {
					wantBodyHeader = false
				}
			} else {
				bodyDefaultHeaderXML = ooxmlpatch.BuildHeaderXML(oddText, headerSpec)
			}
		}
	}

	footerSizeHalf := parseTemplateProfileTwips(profile.RulePack.FooterFontSizeHalfPt)
	if footerSizeHalf <= 0 {
		footerSizeHalf = parseTemplateProfileTwips(profile.Footer.FontSizeHalfPt)
	}
	footerEastAsia := strings.TrimSpace(profile.Footer.FontEastAsia)
	footerASCII := strings.TrimSpace(profile.Footer.FontAscii)
	var bodyFooterXML, frontFooterXML string
	if wantBodyFooter {
		bodyFooterXML = ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
			Policy:       profile.RulePack.PageNumbering,
			BodyFormat:   bodyFmt,
			BodyStart:    bodyStart,
			BodyWrapper:  profile.RulePack.BodyPageWrapper,
			FontSizeHalf: footerSizeHalf,
			FontEastAsia: footerEastAsia,
			FontASCII:    footerASCII,
		})
	}
	if frontFmt != "" {
		// 前置罗马页码使用独立简洁居中 PAGE 域页脚
		frontFooterXML = ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
			Policy:       "body_arabic_footer_center",
			BodyFormat:   frontFmt,
			BodyStart:    1,
			FontSizeHalf: footerSizeHalf,
			FontEastAsia: footerEastAsia,
			FontASCII:    footerASCII,
		})
	}

	useOddEven := bodyEvenHeaderXML != "" || profile.FooterEven.Exists
	emptyFooterXML := `<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p/></w:ftr>`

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
				if useOddEven && spec.EvenFooterXML == "" {
					spec.EvenFooterXML = frontFooterXML
					spec.ClearEvenFooter = false
				}
				if !firstFrontAssigned {
					spec.PageNumberStart = 1
					firstFrontAssigned = true
				}
			}
			if spec.ClearHeader || spec.DefaultHeaderXML != "" || spec.DefaultFooterXML != "" || spec.EvenFooterXML != "" || spec.PageNumberFormat != "" || spec.ClearEvenFooter || spec.ClearFirstFooter {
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
				spec.ClearEvenFooter = !useOddEven
				spec.ClearFirstFooter = true
				spec.ClearPageNumber = true
				spec.DefaultFooterXML = emptyFooterXML
				if useOddEven {
					spec.EvenFooterXML = emptyFooterXML
				}
			} else if frontFmt != "" {
				spec.DefaultFooterXML = frontFooterXML
				spec.PageNumberFormat = frontFmt
				if useOddEven {
					spec.EvenFooterXML = frontFooterXML
					spec.ClearEvenFooter = false
				}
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
			if bodyFooterXML != "" && useOddEven && spec.EvenFooterXML == "" {
				spec.EvenFooterXML = bodyFooterXML
				spec.ClearEvenFooter = false
			}
			if bodyFmt != "" && !firstBodyAssigned {
				spec.PageNumberStart = bodyStart
				firstBodyAssigned = true
			}
			if spec.ClearHeader || spec.ClearEvenHeader || spec.ClearFirstHeader || spec.ClearEvenFooter || spec.ClearFirstFooter ||
				spec.DefaultHeaderXML != "" || spec.EvenHeaderXML != "" || spec.DefaultFooterXML != "" || spec.EvenFooterXML != "" || spec.PageNumberFormat != "" {
				specs = append(specs, spec)
			}
		}
	}
	return specs
}

var (
	coverStopSectionPat       = regexp.MustCompile(`^(?:摘要|abstract|目[ \t\x{3000}]*录|contents|1\s+绪论|1\s+引言|第[一1]章)`)
	coverChineseYearPat       = regexp.MustCompile(`([二２][零〇0oO][一二三四五六七八九零〇０１２３４５６７８９]{2})\s*年`)
	coverArabicDatePat        = regexp.MustCompile(`20\d{2}\s*[年届]`)
	coverTitleBoundaryMarker  = regexp.MustCompile(`(?:毕业论文|毕业设计|学位论文)`)
	coverHeaderCJKInlineAnnot = regexp.MustCompile(`(?:宋体|黑体|楷体|仿宋|微软雅黑|小[一二三四五]|居中|左对齐|右对齐|磅|行距|号字|号)`)
)

func convertChineseYearToDigits(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch r {
		case '零', '〇', '0', '０', 'o', 'O':
			b.WriteByte('0')
		case '一', '1', '１':
			b.WriteByte('1')
		case '二', '2', '２':
			b.WriteByte('2')
		case '三', '3', '３':
			b.WriteByte('3')
		case '四', '4', '４':
			b.WriteByte('4')
		case '五', '5', '５':
			b.WriteByte('5')
		case '六', '6', '６':
			b.WriteByte('6')
		case '七', '7', '７':
			b.WriteByte('7')
		case '八', '8', '８':
			b.WriteByte('8')
		case '九', '9', '９':
			b.WriteByte('9')
		}
	}
	if b.Len() == 4 {
		return b.String() + "年"
	}
	return ""
}

// extractLeafTableRows 递归解析 <w:tbl>（兼容外框嵌套内表），仅收集不包含子表格的叶子 <w:tr> 行文本。
func extractLeafTableRows(tblXML string) [][]string {
	type cellState struct {
		hasNestedTable bool
		text           strings.Builder
	}
	type rowState struct {
		hasNestedTable bool
		cells          []cellState
	}
	type tableState struct {
		rows []rowState
	}

	var (
		tables    []*tableState
		curRows   []*rowState
		curCells  []*cellState
		inText    bool
		inIgnore  int
		topResult [][]string
	)

	decoder := xml.NewDecoder(strings.NewReader(tblXML))
	for {
		tok, err := decoder.Token()
		if err != nil {
			if err != io.EOF {
				break
			}
			break
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "tbl":
				if len(curCells) > 0 {
					curCells[len(curCells)-1].hasNestedTable = true
				}
				if len(curRows) > 0 {
					curRows[len(curRows)-1].hasNestedTable = true
				}
				tables = append(tables, &tableState{})
			case "tr":
				r := &rowState{}
				curRows = append(curRows, r)
			case "tc":
				c := &cellState{}
				curCells = append(curCells, c)
			case "instrText", "delText":
				inIgnore++
			case "t":
				if inIgnore == 0 {
					inText = true
				}
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "t":
				inText = false
			case "instrText", "delText":
				if inIgnore > 0 {
					inIgnore--
				}
			case "tc":
				if len(curCells) > 0 {
					c := curCells[len(curCells)-1]
					curCells = curCells[:len(curCells)-1]
					if len(curRows) > 0 {
						curRows[len(curRows)-1].cells = append(curRows[len(curRows)-1].cells, *c)
					}
				}
			case "tr":
				if len(curRows) > 0 {
					r := curRows[len(curRows)-1]
					curRows = curRows[:len(curRows)-1]
					if len(tables) > 0 {
						tables[len(tables)-1].rows = append(tables[len(tables)-1].rows, *r)
					}
				}
			case "tbl":
				if len(tables) > 0 {
					tb := tables[len(tables)-1]
					tables = tables[:len(tables)-1]
					var leafRows [][]string
					for _, r := range tb.rows {
						if r.hasNestedTable {
							continue
						}
						vals := make([]string, 0, len(r.cells))
						for _, c := range r.cells {
							vals = append(vals, strings.TrimSpace(c.text.String()))
						}
						if len(vals) > 0 {
							leafRows = append(leafRows, vals)
						}
					}
					if len(tables) == 0 {
						topResult = append(topResult, leafRows...)
					} else {
						topResult = append(topResult, leafRows...)
					}
				}
			}
		case xml.CharData:
			if inText && inIgnore == 0 && len(curCells) > 0 {
				curCells[len(curCells)-1].text.Write(el)
			}
		}
	}
	return topResult
}

func isCoverPairLabel(lbl string) bool {
	compact := strings.Join(strings.Fields(lbl), "")
	compact = strings.TrimRight(compact, ":：")
	if compact == "" || len([]rune(compact)) > 12 {
		return false
	}
	for _, kw := range []string{"学院", "院系", "系别", "专业", "题目", "课题", "论文名称", "设计名称", "姓名", "学号", "导师", "指导教师", "职称", "班级", "日期", "时间"} {
		if strings.Contains(compact, kw) {
			return true
		}
	}
	return false
}

func appendCoverTitleFragment(existing, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return existing
	}
	if existing == "" {
		return next
	}
	if strings.HasPrefix(next, "——") || strings.HasPrefix(next, "--") {
		return existing + next
	}
	return existing + next
}

func extractQuickCoverSlotsFromDocXML(docXML string) roleclassify.CoverMetadata {
	var meta roleclassify.CoverMetadata
	majorLinePat := regexp.MustCompile(`^专业\s*[:：]\s*(.+)$`)
	collegeLinePat := regexp.MustCompile(`^(?:学院|院系|系别)\s*[:：]\s*(.+)$`)
	titleLinePat := regexp.MustCompile(`^(?:毕业论文|毕业设计|论文|课题)?(?:题目|名称)\s*[:：]\s*(.+)$`)
	cleanVal := func(s string) string {
		s = strings.TrimSpace(s)
		return strings.Trim(s, "_＿ \t\u3000")
	}
	assignKV := func(rawLbl, rawVal string) string {
		lbl := strings.Join(strings.Fields(rawLbl), "")
		lbl = strings.TrimRight(lbl, ":：")
		val := cleanVal(rawVal)
		if lbl == "" {
			return ""
		}
		if strings.Contains(lbl, "英文") || strings.Contains(lbl, "外文") {
			return ""
		}
		switch {
		case strings.Contains(lbl, "题目") || strings.Contains(lbl, "课题名称") || strings.Contains(lbl, "论文名称") || strings.Contains(lbl, "设计名称"):
			if val != "" && meta.FullTitle == "" {
				meta.FullTitle = val
			}
			return "title"
		case strings.Contains(lbl, "专业"):
			if val != "" && (meta.Major == "" || !strings.Contains(lbl, "方向")) {
				if meta.Major == "" {
					meta.Major = val
				}
			}
			return "major"
		case strings.Contains(lbl, "学院") || strings.Contains(lbl, "院系") || strings.Contains(lbl, "系别"):
			if val != "" && meta.College == "" {
				meta.College = val
			}
			return "college"
		case strings.Contains(lbl, "日期") || strings.Contains(lbl, "时间"):
			if val != "" && meta.DateText == "" {
				if coverArabicDatePat.MatchString(val) {
					meta.DateText = val
				} else if m := coverChineseYearPat.FindStringSubmatch(val); len(m) == 2 {
					meta.DateText = convertChineseYearToDigits(m[1])
				}
			}
			return "date"
		}
		if val != "" && meta.DateText == "" {
			if m := coverChineseYearPat.FindStringSubmatch(val); len(m) == 2 {
				meta.DateText = convertChineseYearToDigits(m[1])
			}
		}
		return "other"
	}

	var (
		seenCoverBanner    bool
		fallbackTitleCands []string
	)
	firstElems := templateProfileDocElementPattern.FindAllString(docXML, 80)
	for _, el := range firstElems {
		if strings.HasPrefix(el, "<w:tbl") {
			rows := extractLeafTableRows(el)
			prevField := ""
			for _, cells := range rows {
				if len(cells) >= 4 && len(cells)%2 == 0 {
					allEvenLabels := true
					for ci := 0; ci < len(cells); ci += 2 {
						if !isCoverPairLabel(cells[ci]) {
							allEvenLabels = false
							break
						}
					}
					if allEvenLabels {
						for ci := 0; ci < len(cells); ci += 2 {
							prevField = assignKV(cells[ci], cells[ci+1])
						}
						continue
					}
				}
				if len(cells) >= 2 {
					lblRaw := cleanVal(cells[0])
					var rightParts []string
					for ci := 1; ci < len(cells); ci++ {
						part := cleanVal(cells[ci])
						if part == "" || part == ":" || part == "：" {
							continue
						}
						rightParts = append(rightParts, part)
					}
					val := strings.Join(rightParts, "")
					if lblRaw == "" {
						if prevField == "title" && val != "" {
							meta.FullTitle = appendCoverTitleFragment(meta.FullTitle, val)
						}
						continue
					}
					if val == "" {
						continue
					}
					prevField = assignKV(lblRaw, val)
				} else if len(cells) == 1 && meta.DateText == "" {
					if m := coverChineseYearPat.FindStringSubmatch(cells[0]); len(m) == 2 {
						meta.DateText = convertChineseYearToDigits(m[1])
					} else if coverArabicDatePat.MatchString(cells[0]) {
						meta.DateText = strings.TrimSpace(cells[0])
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
		lowerCompact := strings.ToLower(compactLabel)
		if coverStopSectionPat.MatchString(lowerCompact) && !coverArabicDatePat.MatchString(compactLabel) {
			break
		}
		if coverTitleBoundaryMarker.MatchString(compactLabel) {
			seenCoverBanner = true
		}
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
		if meta.DateText == "" {
			if coverArabicDatePat.MatchString(txt) {
				meta.DateText = txt
			} else if m := coverChineseYearPat.FindStringSubmatch(txt); len(m) == 2 {
				meta.DateText = convertChineseYearToDigits(m[1])
			}
		}
		if seenCoverBanner && meta.FullTitle == "" {
			rc := len([]rune(txt))
			hasHan := false
			for _, r := range txt {
				if unicode.Is(unicode.Han, r) {
					hasHan = true
					break
				}
			}
			if rc >= 6 && rc <= 60 && hasHan && !strings.ContainsAny(txt, ":：") {
				excluded := false
				for _, bad := range []string{"毕业论文", "毕业设计", "学位论文", "原创性", "声明", "承诺", "授权", "签字", "签名", "学号", "导师", "指导教师", "学院", "大学", "年月", "年"} {
					if strings.Contains(compactLabel, bad) {
						excluded = true
						break
					}
				}
				if !excluded {
					fallbackTitleCands = append(fallbackTitleCands, txt)
				}
			}
		}
	}
	if meta.FullTitle == "" && len(fallbackTitleCands) > 0 {
		meta.FullTitle = fallbackTitleCands[0]
	}
	return meta
}

var (
	headerCJKGapPat                  = regexp.MustCompile(`([\x{4e00}-\x{9fff}])[ \t]+([\x{4e00}-\x{9fff}])`)
	headerYearSlotPat                = regexp.MustCompile(`(?i)(?:202[x×]|20[x×]{2}|[x×]{2,4}|_{2,})届`)
	headerMajorSlotPat               = regexp.MustCompile(`(?i)(?:[x×]{2,4}|_{2,}|[（(]?专业名称[）)]?)专业`)
	headerCollegeSlotPat             = regexp.MustCompile(`(?i)(?:[x×]{2,4}|_{2,}|某某|[（(]?学院名称[）)]?)学院`)
	headerTitleSlotPat               = regexp.MustCompile(`(?:【\s*论文题目\s*】|\[\s*论文题目\s*\]|毕业论文[（(]设计[）)]题目|毕业设计[（(]论文[）)]题目|毕业论文[/／]设计题目|毕业设计[/／]论文题目|毕业论文题目|毕业设计题目|论文题目|题目名称)`)
	headerYearExtractPat             = regexp.MustCompile(`(20\d{2})`)
	headerYearInHeaderPat            = regexp.MustCompile(`(20\d{2})届`)
	headerLeadingFormatHintPat       = regexp.MustCompile(`^(?:(?:居中|左对齐|右对齐)\s*)*(?:宋体|黑体|楷体|仿宋|微软雅黑|新宋体)\s*(?:小?\s*[初一二三四五六0-9](?:\.[0-9]+)?\s*(?:号|磅|pt)?)\s*(?:(?:居中|左对齐|右对齐)\s*)*`)
	headerInteractiveHintPat         = regexp.MustCompile(`(?:第\s*[一二三四五六七八九十\d]+\s*章\s*)?(?:双击页眉|双击此处|点击此处|此处)?(?:修改|编辑|填写|输入)(?:此处)?(?:章节名称|章标题|页眉内容|论文题目|标题).*$`)
	headerTrailingIsolatedChapterPat = regexp.MustCompile(`\s*第\s*[一二三四五六七八九十\d]+\s*章\s*$`)
	headerTrailingSectionLabelPat    = regexp.MustCompile(`(?i)\s+(?:abstract|contents|摘\s*要|目\s*录|目\s*次|致\s*谢|参\s*考\s*文\s*献|符号和缩略语说明|在读期间取得的科研成果|(?:第\s*[一二三四五六七八九十百\d]+\s*章|[1-9]\d*\s+|[一二三四五六七八九十]+\s+)(?:绪论|引言|结语|结论|总结|\S{2,16}))\s*$`)
	headerSampleChapterPat           = regexp.MustCompile(`^第\s*[一二三四五六七八九十百\d]+\s*章\s*\S+`)
)

var templateSampleStandaloneHeaders = map[string]bool{
	"符号和缩略语说明":    true,
	"主要符号对照表":     true,
	"附表清单":        true,
	"插图清单":        true,
	"缩略语表":        true,
	"abstract":    true,
	"摘要":          true,
	"目录":          true,
	"目次":          true,
	"contents":    true,
	"在读期间取得的科研成果": true,
	"攻读学位期间发表的学术论文": true,
	"致谢":   true,
	"参考文献": true,
}

// isTemplateSampleChapterHeaderText 判断清洗后的模板页眉文本是否为静态示例章名或非学校前置栏目标签，
// 命中后应转换为 STYLEREF 动态章页眉，避免模板占位章节名（如 USTC 的“符号和缩略语说明”“在读期间取得的科研成果”、南开“Abstract”）泄漏到学生论文。
func isTemplateSampleChapterHeaderText(txt string) bool {
	compact := strings.TrimSpace(strings.Join(strings.Fields(collapseCJKSpacesKeepLatin(txt)), " "))
	if compact == "" {
		return false
	}
	noSpace := strings.ReplaceAll(compact, " ", "")
	if templateSampleStandaloneHeaders[strings.ToLower(noSpace)] {
		return true
	}
	if !headerSampleChapterPat.MatchString(compact) {
		return false
	}
	for _, keep := range []string{"大学", "学院", "论文", "设计"} {
		if strings.Contains(noSpace, keep) {
			return false
		}
	}
	return true
}

func stripHeaderInlineFormatHint(txt string) string {
	cleaned := strings.TrimSpace(txt)
	if cleaned == "" {
		return ""
	}
	// 剥离开头前置字体字号/对齐提示（如“楷体小5河北师范大学本科生毕业论文（设计）”）
	for cleaned != "" {
		next := strings.TrimSpace(headerLeadingFormatHintPat.ReplaceAllString(cleaned, ""))
		if next == cleaned {
			break
		}
		cleaned = next
	}
	for cleaned != "" {
		var openRune rune
		switch {
		case strings.HasSuffix(cleaned, "）"):
			openRune = '（'
		case strings.HasSuffix(cleaned, ")"):
			openRune = '('
		default:
			return cleaned
		}
		runes := []rune(cleaned)
		closeRune := runes[len(runes)-1]
		depth, openIdx := 0, -1
		for i := len(runes) - 1; i >= 0; i-- {
			if runes[i] == closeRune {
				depth++
			} else if runes[i] == openRune {
				depth--
				if depth == 0 {
					openIdx = i
					break
				}
			}
		}
		if openIdx < 0 {
			return cleaned
		}
		inner := strings.TrimSpace(string(runes[openIdx+1 : len(runes)-1]))
		if !coverHeaderCJKInlineAnnot.MatchString(inner) ||
			strings.Contains(inner, "论文") || strings.Contains(inner, "设计") ||
			strings.Contains(inner, "本科") || strings.Contains(inner, "硕士") || strings.Contains(inner, "博士") {
			return cleaned
		}
		cleaned = strings.TrimSpace(string(runes[:openIdx]))
	}
	return cleaned
}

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
	txt = stripHeaderInlineFormatHint(txt)
	if txt == "" {
		return ""
	}
	// 处理“或”连接的论文/设计双示例页眉，优先保留“本科毕业论文”分支
	if idx := strings.Index(txt, " 或 "); idx > 0 && strings.Contains(txt[:idx], "本科毕业论文") {
		txt = strings.TrimSpace(txt[:idx])
	}
	txt = strings.ReplaceAll(txt, "本科毕业论文/设计", "本科毕业论文")
	txt = strings.ReplaceAll(txt, "本科毕业论文 / 设计", "本科毕业论文")
	txt = strings.ReplaceAll(txt, "博士/硕士学位论文", "学位论文")
	txt = strings.ReplaceAll(txt, "硕士/博士学位论文", "学位论文")
	// 剥离“校名 + 空白 + 尾部静态栏目标签”（如 CQIE 的 "重庆工程学院本科生毕业设计（论文） ABSTRACT" / "… 1 绪论"）
	if strings.ContainsAny(txt, " \t") {
		if stripped := strings.TrimSpace(headerTrailingSectionLabelPat.ReplaceAllString(txt, "")); stripped != "" && stripped != txt {
			if strings.Contains(stripped, "大学") || strings.Contains(stripped, "学院") || strings.Contains(stripped, "论文") || strings.Contains(stripped, "设计") {
				txt = stripped
			}
		}
	}
	txt = collapseCJKSpacesKeepLatin(txt)
	txt = strings.TrimSpace(headerInteractiveHintPat.ReplaceAllString(txt, ""))
	txt = strings.TrimSpace(headerTrailingIsolatedChapterPat.ReplaceAllString(txt, ""))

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

var (
	sectionColsNumPattern   = regexp.MustCompile(`<w:cols\b[^>]*\bw:num="(\d+)"`)
	sectionColTagPattern    = regexp.MustCompile(`<w:col\b`)
	sectionLandscapePattern = regexp.MustCompile(`<w:pgSz\b[^>]*\bw:orient="landscape"`)
	sectionContinuousPat    = regexp.MustCompile(`<w:type\b[^>]*\bw:val="continuous"`)
)

func sectionLayoutSignature(sectPrXML string) string {
	cols := 1
	if m := sectionColsNumPattern.FindStringSubmatch(sectPrXML); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 1 {
			cols = n
		}
	} else if cnt := len(sectionColTagPattern.FindAllStringIndex(sectPrXML, -1)); cnt > 1 {
		cols = cnt
	}
	orient := "portrait"
	if sectionLandscapePattern.MatchString(sectPrXML) {
		orient = "landscape"
	}
	return fmt.Sprintf("cols=%d|orient=%s", cols, orient)
}

func isContinuousSection(sectPrXML string) bool {
	return sectionContinuousPat.MatchString(sectPrXML)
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
	locs := docSectPrPattern.FindAllStringIndex(docXML, -1)
	if len(locs) != len(kinds) {
		return docXML, false
	}
	sectXMLs := make([]string, len(locs))
	for i, loc := range locs {
		sectXMLs[i] = docXML[loc[0]:loc[1]]
	}
	dropSet := map[int]bool{}
	for i := 0; i < len(bodyIndices)-1; i++ {
		cur := bodyIndices[i]
		next := bodyIndices[i+1]
		// 仅合并物理相邻、非 continuous、且双方均为单栏纵向（cols=1|orient=portrait）的正文分节，
		// 避免把中文单栏正文吞并进末尾双栏外文文献/横向宽表终结节。
		if next != cur+1 {
			continue
		}
		if isContinuousSection(sectXMLs[cur]) || isContinuousSection(sectXMLs[next]) {
			continue
		}
		if sectionLayoutSignature(sectXMLs[cur]) != "cols=1|orient=portrait" ||
			sectionLayoutSignature(sectXMLs[next]) != "cols=1|orient=portrait" {
			continue
		}
		dropSet[cur] = true
	}
	if len(dropSet) == 0 {
		return docXML, false
	}
	var droppedRanges [][2]int
	for secIdx, loc := range locs {
		if dropSet[secIdx] {
			droppedRanges = append(droppedRanges, [2]int{loc[0], loc[1]})
		}
	}
	if len(droppedRanges) == 0 {
		return docXML, false
	}
	var out strings.Builder
	out.Grow(len(docXML) + len(droppedRanges)*24)
	cursor := 0
	for i, r := range droppedRanges {
		if r[0] > cursor {
			seg := docXML[cursor:r[0]]
			if i > 0 {
				// 确保前一个被合并分节符之后的第一个非空段落（跳过紧邻空段）保留 <w:pageBreakBefore/> 另页起特性
				seg = ensureFirstNonEmptyParagraphPageBreakBefore(seg)
			}
			out.WriteString(seg)
		}
		cursor = r[1]
	}
	if cursor < len(docXML) {
		rest := ensureFirstNonEmptyParagraphPageBreakBefore(docXML[cursor:])
		out.WriteString(rest)
	}
	return out.String(), true
}

func ensureFirstNonEmptyParagraphPageBreakBefore(segment string) string {
	offset := 0
	for offset < len(segment) {
		relOpen := strings.Index(segment[offset:], "<w:p")
		if relOpen < 0 {
			return segment
		}
		pStart := offset + relOpen
		afterTag := pStart + len("<w:p")
		if afterTag >= len(segment) {
			return segment
		}
		nextCh := segment[afterTag]
		if nextCh != '>' && nextCh != ' ' && nextCh != '\t' && nextCh != '\n' && nextCh != '\r' {
			offset = afterTag
			continue
		}
		relClose := strings.Index(segment[pStart:], "</w:p>")
		if relClose < 0 {
			return segment
		}
		pEnd := pStart + relClose + len("</w:p>")
		para := segment[pStart:pEnd]
		hasVisualContent := strings.TrimSpace(paragraphPlainText(para)) != "" ||
			strings.Contains(para, "<w:drawing") ||
			strings.Contains(para, "<w:pict") ||
			strings.Contains(para, "<w:object") ||
			strings.Contains(para, "<m:oMath")
		if !hasVisualContent {
			offset = pEnd
			continue
		}
		if strings.Contains(para, "<w:pageBreakBefore") || strings.Contains(para, `<w:br w:type="page"`) {
			return segment
		}
		patchedPara, _ := applyLegacyParagraphSpec(para, ooxmlpatch.ParagraphPropertiesSpec{PageBreakBefore: true})
		return segment[:pStart] + patchedPara + segment[pEnd:]
	}
	return segment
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
	candidateFirstBodyIdx := -1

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
		// 仅遇到明确的正文一级章标题才立即锁定正文起点并结束扫描（防止末尾外文翻译区 Abstract 干扰）；
		// 摘要内常夹杂被标为 body/body_list 的条目（如 "1）..."），先暂存候选并继续扫描。
		if role == "heading_1" || role == "body_start" ||
			((txt == "绪论" || txt == "引言") && (firstFrontIdx >= 0 || firstTOCIdx >= 0)) {
			firstBodyIdx = idx
			phase = phaseBody
			break
		}
		if elemPhase == phaseBody {
			if candidateFirstBodyIdx < 0 {
				candidateFirstBodyIdx = idx
			}
			continue
		}
		switch elemPhase {
		case phaseCover:
			if phase <= phaseCover {
				phase = phaseCover
				lastCoverIdx = idx
			}
		case phaseFront:
			candidateFirstBodyIdx = -1
			if phase <= phaseFront {
				phase = phaseFront
				if firstFrontIdx < 0 {
					firstFrontIdx = idx
				}
				lastFrontIdx = idx
			}
		case phaseTOC:
			candidateFirstBodyIdx = -1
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

	if firstBodyIdx < 0 && candidateFirstBodyIdx > lastCoverIdx && candidateFirstBodyIdx > lastFrontIdx && candidateFirstBodyIdx > lastTOCIdx {
		firstBodyIdx = candidateFirstBodyIdx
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
	rawPlain := strings.TrimSpace(paragraphPlainText(elem))
	if regexp.MustCompile(`^\d+\s*[)）]`).MatchString(rawPlain) {
		return 0
	}
	if regexp.MustCompile(`^第[一二三四五六七八九十百零]+章`).MatchString(compactText) ||
		regexp.MustCompile(`^[1-9]\d*(?:\.\d+)+\s*\S+`).MatchString(rawPlain) ||
		(len([]rune(rawPlain)) <= 40 && !strings.ContainsAny(rawPlain, "。；;！!？?") &&
			regexp.MustCompile(`^[1-9]\d*\s+[\p{Han}A-Za-z]`).MatchString(rawPlain)) {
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

var (
	styleDefBlockPat    = regexp.MustCompile(`(?s)<w:style\b([^>]*)>.*?</w:style>`)
	styleDefIDAttrPat   = regexp.MustCompile(`\bw:styleId="([^"]+)"`)
	styleDefNameValPat  = regexp.MustCompile(`<w:name\b[^>]*\bw:val="([^"]+)"`)
	styleDefOutline0Pat = regexp.MustCompile(`<w:outlineLvl\b[^>]*\bw:val="0"`)
)

const noSafeHeading1StyleRef = "\x00none"

var pPrStyleValPat = regexp.MustCompile(`<w:pStyle\b[^>]*\bw:val="([^"]+)"`)

// detectHeading1StyleRefTarget 探测文档 word/styles.xml 中实际用于一级标题的样式名，
// 防止 STYLEREF 1 在自定义样式文档中渲染出“错误！文档中没有指定样式的文字”。
func detectHeading1StyleRefTarget(pkg *ooxmlpkg.DocxPackage) string {
	return detectHeading1StyleRefTargetForDoc(pkg, "", nil)
}

// detectHeading1StyleRefTargetForDoc 优先统计当前文档中实际挂载在 heading_1 段落上的 pStyle 频次，
// 避免 styles.xml 中存在未使用的内置 Heading1 时误发 STYLEREF 1（导致 LibreOffice 报 Error: Reference source not found）。
func detectHeading1StyleRefTargetForDoc(pkg *ooxmlpkg.DocxPackage, docXML string, assignments []roleclassify.Assignment) string {
	if pkg == nil {
		return "1"
	}
	styleNameByID := map[string]string{}
	isBuiltinH1 := map[string]bool{}
	fallbackName := ""
	hasBuiltinInStyles := false
	if raw, ok := pkg.Get("word/styles.xml"); ok && len(raw) > 0 {
		for _, block := range styleDefBlockPat.FindAllString(string(raw), -1) {
			openEnd := strings.Index(block, ">")
			if openEnd < 0 {
				continue
			}
			attrs := block[:openEnd]
			if !strings.Contains(attrs, `w:type="paragraph"`) {
				continue
			}
			id := ""
			if m := styleDefIDAttrPat.FindStringSubmatch(attrs); len(m) == 2 {
				id = strings.TrimSpace(m[1])
			}
			name := ""
			if m := styleDefNameValPat.FindStringSubmatch(block); len(m) == 2 {
				name = strings.TrimSpace(m[1])
			}
			if id != "" && name != "" {
				styleNameByID[id] = name
			}
			if strings.EqualFold(name, "heading 1") || strings.EqualFold(id, "Heading1") || id == "1" {
				if id != "" {
					isBuiltinH1[id] = true
				}
				hasBuiltinInStyles = true
			}
			if fallbackName == "" && styleDefOutline0Pat.MatchString(block) && name != "" {
				fallbackName = name
			}
		}
	}

	if strings.TrimSpace(docXML) != "" && len(assignments) > 0 {
		remapped := remapRoleAssignments(docXML, assignments)
		roleByElem := make(map[int]string, len(remapped))
		for _, a := range remapped {
			if a.Index >= 0 && a.Role == "heading_1" {
				roleByElem[a.Index] = a.Role
			}
		}
		if len(roleByElem) > 0 {
			elements := templateProfileDocElementPattern.FindAllString(docXML, -1)
			styleCounts := map[string]int{}
			for elemIdx := range roleByElem {
				if elemIdx >= len(elements) {
					continue
				}
				pPr := paragraphPropertiesPattern.FindString(elements[elemIdx])
				if m := pPrStyleValPat.FindStringSubmatch(pPr); len(m) == 2 {
					sid := strings.TrimSpace(m[1])
					if sid != "" {
						styleCounts[sid]++
					}
				}
			}
			if len(styleCounts) == 0 {
				return noSafeHeading1StyleRef
			}
			bestID, bestCount := "", -1
			for sid, cnt := range styleCounts {
				if cnt > bestCount || (cnt == bestCount && sid < bestID) {
					bestID = sid
					bestCount = cnt
				}
			}
			if isBuiltinH1[bestID] || strings.EqualFold(bestID, "Heading1") || bestID == "1" {
				return "1"
			}
			if name := styleNameByID[bestID]; name != "" {
				return name
			}
			return bestID
		}
	}

	if hasBuiltinInStyles {
		return "1"
	}
	if fallbackName != "" {
		return fallbackName
	}
	return "1"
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
