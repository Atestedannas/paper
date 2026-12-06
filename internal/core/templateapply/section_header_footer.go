package templateapply

import (
	"context"
	"fmt"
	"regexp"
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

	sectionKinds := classifyDocumentSections(docXML, sectCount, assignments)
	specs := buildSectionHeaderFooterSpecs(profile, sectionKinds)
	if len(specs) == 0 {
		return 0, nil
	}
	if docXML != string(rawDoc) {
		pkg.Set(documentTarget, []byte(docXML))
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
		hasCover, hasFront, hasBody := false, false, false
		var textBuf strings.Builder
		for _, elemIdx := range elemSections[secIdx] {
			role := roleByElem[elemIdx]
			switch {
			case role == "cover" || role == "cover_title" || role == "cover_field" || role == "declaration" || role == "title_cn" || role == "title_en" || strings.HasPrefix(role, "cover_"):
				hasCover = true
			case role == "abstract_title" || role == "abstract_body" || role == "abstract_en_title" || role == "abstract_en_body" || role == "abstract_en" || role == "keywords_cn" || role == "keywords_en" || role == "toc_title" || role == "toc_entry":
				hasFront = true
			case role == "heading_1" || role == "heading_2" || role == "heading_3" || role == "body" || role == "body_list" || role == "references_title" || role == "references" || role == "acknowledgements_title" || role == "acknowledgements" || role == "appendix_title" || role == "appendix":
				hasBody = true
			}
			if elemIdx < len(elements) {
				textBuf.WriteString(paragraphPlainText(elements[elemIdx]))
			}
		}
		rawText := textBuf.String()
		if !hasBody && (strings.Contains(rawText, "绪论") || strings.Contains(rawText, "引言")) && (hasFront == false && !hasCover) {
			hasBody = true
		}
		if hasBody {
			kinds[secIdx] = sectionKindBody
			seenBody = true
			continue
		}
		if hasFront {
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

func buildSectionHeaderFooterSpecs(profile *templateprofile.Profile, kinds []sectionRoleKind) []ooxmlpatch.SectionHeaderFooterSpec {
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
	wantBodyHeader := headerSpec.Policy != "" || profile.Header.Exists
	wantBodyFooter := bodyFmt != "" || profile.RulePack.PageNumbering != "" || profile.RulePack.BodyPageWrapper != "" || profile.Footer.Exists

	var bodyDefaultHeaderXML, bodyEvenHeaderXML string
	if wantBodyHeader {
		oddText := headerSpec.OddText
		if strings.TrimSpace(oddText) == "" {
			oddText = profile.Header.Text
		}
		if strings.TrimSpace(oddText) == "" {
			oddText = "chapter"
		}
		bodyDefaultHeaderXML = ooxmlpatch.BuildHeaderXML(oddText, headerSpec)
		if headerSpec.Policy == "odd_even" || profile.HeaderEven.Exists {
			evenText := headerSpec.EvenText
			if strings.TrimSpace(evenText) == "" {
				evenText = profile.HeaderEven.Text
			}
			if strings.TrimSpace(evenText) != "" {
				bodyEvenHeaderXML = ooxmlpatch.BuildHeaderXML(evenText, headerSpec)
			}
		}
	}

	var bodyFooterXML, frontFooterXML string
	if wantBodyFooter {
		bodyFooterXML = ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
			Policy:      profile.RulePack.PageNumbering,
			BodyFormat:  bodyFmt,
			BodyStart:   bodyStart,
			BodyWrapper: profile.RulePack.BodyPageWrapper,
		})
	}
	if frontFmt != "" {
		// 前置罗马页码使用独立简洁居中 PAGE 域页脚
		frontFooterXML = ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
			Policy:     "body_arabic_footer_center",
			BodyFormat: frontFmt,
			BodyStart:  1,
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
				ClearHeader:      true,
				ClearEvenFooter:  !profile.FooterEven.Exists,
				ClearFirstFooter: !profile.FooterFirst.Exists,
			}
			if frontFmt != "" {
				spec.DefaultFooterXML = frontFooterXML
				spec.PageNumberFormat = frontFmt
				if !firstFrontAssigned {
					spec.PageNumberStart = 1
					firstFrontAssigned = true
				}
			}
			if spec.ClearHeader || spec.DefaultFooterXML != "" || spec.PageNumberFormat != "" || spec.ClearEvenFooter || spec.ClearFirstFooter {
				specs = append(specs, spec)
			}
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
		FontSizeHalf: sizeHalf,
	}
}
