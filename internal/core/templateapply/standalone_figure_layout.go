package templateapply

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	standaloneFigCaptionPat      = regexp.MustCompile(`(?i)^(?:(?:附)?图\s*[A-Za-z]?[-.．]?\d+|(?:figure|fig\.?)\s*\d+)`)
	standaloneFigSpacingLinePat  = regexp.MustCompile(`\s*w:line(?:Rule)?="[^"]*"`)
	standaloneFigBodyStartPat    = regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|[1-9]\d?\s+[^\d.\s年]|摘要|中文摘要|abstract|目录|目次)`)
	standaloneFigJCElementPat    = regexp.MustCompile(`<w:jc\b[^>]*/>`)
	standaloneFigIndElementPat   = regexp.MustCompile(`<w:ind\b[^>]*/>`)
	standaloneFigSpacingTagPat   = regexp.MustCompile(`<w:spacing\b([^>]*)/>`)
	standaloneFigInlineBlockPat  = regexp.MustCompile(`(?s)<wp:inline\b[^>]*>.*?</wp:inline>`)
	standaloneFigExtentValPat    = regexp.MustCompile(`<wp:extent\b[^>]*\bcx="(\d+)"[^>]*\bcy="(\d+)"`)
)

// NormalizeStandaloneFigureParagraphs 对正文区中的纯嵌入式图片段落执行防压扁与居中归一化：
// 1. 强制居中对齐并清零首行/左右缩进，确保与下方居中图题严格对齐；
// 2. 将行距归一为单倍行距（w:line="240" w:lineRule="auto"），彻底消除固定值行距裁切整张图片的问题；
// 3. 紧邻后段为图题时补齐 keepNext，防止图片与图题跨页分离；
// 严格跳过封面校徽、表格内部、分组画布/文本框（另有专用居中逻辑）、域代码段与图文混排长段落。
func NormalizeStandaloneFigureParagraphs(
	ctx context.Context,
	path string,
	assignments []roleclassify.Assignment,
	profiles ...*templateprofile.Profile,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	docBytes, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changed := NormalizeStandaloneFigureParagraphsInDocumentXML(string(docBytes), assignments, profiles...)
	if changed == 0 || updated == string(docBytes) {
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

// NormalizeStandaloneFigureParagraphsInDocumentXML 在内存 document.xml 上执行纯图片段落居中、清缩进、单倍行距与可选前置版心等比缩放。
func NormalizeStandaloneFigureParagraphsInDocumentXML(
	documentXML string,
	assignments []roleclassify.Assignment,
	profiles ...*templateprofile.Profile,
) (string, int) {
	if strings.TrimSpace(documentXML) == "" || (!strings.Contains(documentXML, "<w:drawing") && !strings.Contains(documentXML, "<w:pict")) {
		return documentXML, 0
	}
	var maxWidthEMU, maxHeightEMU int64
	if len(profiles) > 0 && profiles[0] != nil {
		maxWidthEMU = int64(tablePrintableWidthTwips(profiles[0].PageSetup)) * emuPerTwip
		maxHeightEMU = int64(float64(printableHeightTwips(profiles[0])*emuPerTwip) * 0.75)
	}
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) == 0 {
		return documentXML, 0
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

	elements := make([]string, len(locs))
	roles := make([]string, len(locs))
	for i, loc := range locs {
		elem := documentXML[loc[0]:loc[1]]
		elements[i] = elem
		if strings.HasPrefix(elem, "<w:p") {
			role := roleByIndex[i]
			if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
				if r, found := roleByParaID["P:"+strings.ToUpper(id)]; found {
					role = r
				}
			}
			roles[i] = role
		}
	}

	pastCover := false
	changes := 0
	for i, elem := range elements {
		if !strings.HasPrefix(elem, "<w:p") {
			continue
		}
		role := roles[i]
		plain := strings.TrimSpace(paragraphPlainText(elem))
		compact := strings.Join(strings.Fields(plain), "")
		lower := strings.ToLower(compact)

		if !pastCover {
			if isPastCoverSignal(role, lower) {
				pastCover = true
			}
		}
		if !pastCover || strings.HasPrefix(role, "cover") || role == "originality_declaration" || role == "authorization_declaration" {
			continue
		}
		if !isStandalonePictureParagraph(elem, compact) {
			continue
		}

		needKeepNext := nextNonEmptyElementIsFigureCaption(elements, roles, i)
		next := normalizeStandaloneFigureParaXML(elem, needKeepNext)
		if maxWidthEMU > 0 && maxHeightEMU > 0 {
			next = clampStandaloneInlinePictureExtents(next, maxWidthEMU, maxHeightEMU)
		}
		if next != elem {
			elements[i] = next
			changes++
		}
	}

	if changes == 0 {
		return documentXML, 0
	}
	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	for i, loc := range locs {
		out.WriteString(documentXML[cursor:loc[0]])
		out.WriteString(elements[i])
		cursor = loc[1]
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), changes
}

func isPastCoverSignal(role, lowerCompact string) bool {
	switch role {
	case "abstract_title", "abstract_cn", "abstract_body", "abstract_en", "abstract_en_title", "abstract_en_body",
		"toc_title", "toc_entry", "heading_1", "heading_2", "heading_3", "heading_4",
		"body", "body_list", "references_title", "references", "acknowledgements_title", "acknowledgements", "appendix_title", "appendix":
		return true
	}
	return standaloneFigBodyStartPat.MatchString(lowerCompact)
}

func isStandalonePictureParagraph(paraXML, compactPlain string) bool {
	if !strings.Contains(paraXML, "<w:drawing") && !strings.Contains(paraXML, "<w:pict") {
		return false
	}
	if strings.Contains(paraXML, "<w:txbxContent") || strings.Contains(paraXML, "<wps:wsp") ||
		strings.Contains(paraXML, "<mc:AlternateContent") || strings.Contains(paraXML, "<w:sectPr") ||
		strings.Contains(paraXML, "<w:fldChar") {
		return false
	}
	return len([]rune(compactPlain)) <= 2
}

func nextNonEmptyElementIsFigureCaption(elements, roles []string, index int) bool {
	for j := index + 1; j < len(elements); j++ {
		el := elements[j]
		if !strings.HasPrefix(el, "<w:p") {
			return false
		}
		if roles[j] == "figure_caption" {
			return true
		}
		plain := strings.TrimSpace(paragraphPlainText(el))
		if plain == "" && !strings.Contains(el, "<w:drawing") && !strings.Contains(el, "<w:pict") {
			continue
		}
		return standaloneFigCaptionPat.MatchString(plain)
	}
	return false
}

func normalizeStandaloneFigureParaXML(paraXML string, keepNext bool) string {
	const targetInd = `<w:ind w:firstLine="0" w:firstLineChars="0" w:left="0" w:leftChars="0"/>`
	const targetJC = `<w:jc w:val="center"/>`

	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	var next string
	if pPrLoc == nil {
		openEnd := strings.Index(paraXML, ">")
		if openEnd < 0 {
			return paraXML
		}
		newPPr := `<w:pPr><w:spacing w:line="240" w:lineRule="auto"/>` + targetInd + targetJC + `</w:pPr>`
		next = paraXML[:openEnd+1] + newPPr + paraXML[openEnd+1:]
	} else {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		updatedPPr := pPr
		if spMatch := standaloneFigSpacingTagPat.FindStringSubmatch(updatedPPr); len(spMatch) == 2 {
			cleanedAttrs := standaloneFigSpacingLinePat.ReplaceAllString(spMatch[1], "")
			newSp := `<w:spacing` + cleanedAttrs + ` w:line="240" w:lineRule="auto"/>`
			updatedPPr = strings.Replace(updatedPPr, spMatch[0], newSp, 1)
		} else {
			updatedPPr = strings.Replace(updatedPPr, "</w:pPr>", `<w:spacing w:line="240" w:lineRule="auto"/></w:pPr>`, 1)
		}
		if standaloneFigIndElementPat.MatchString(updatedPPr) {
			updatedPPr = standaloneFigIndElementPat.ReplaceAllString(updatedPPr, targetInd)
		} else {
			updatedPPr = strings.Replace(updatedPPr, "</w:pPr>", targetInd+"</w:pPr>", 1)
		}
		if standaloneFigJCElementPat.MatchString(updatedPPr) {
			updatedPPr = standaloneFigJCElementPat.ReplaceAllString(updatedPPr, targetJC)
		} else {
			updatedPPr = strings.Replace(updatedPPr, "</w:pPr>", targetJC+"</w:pPr>", 1)
		}
		next = paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:]
	}

	if keepNext && !strings.Contains(next, "<w:keepNext") {
		next, _ = applyLegacyParagraphSpec(next, ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
	}
	return next
}

// clampStandaloneInlinePictureExtents 对超出当前版心宽或 75% 版心高的纯嵌入式位图同步等比缩放 wp:extent 与 a:ext，
// 使用向下取整防止向上舍入超出上限 1 EMU 而破坏幂等性；跳过组合画布与文本框。
func clampStandaloneInlinePictureExtents(paraXML string, maxWidthEMU, maxHeightEMU int64) string {
	if !strings.Contains(paraXML, "<wp:inline") || !strings.Contains(paraXML, "<pic:pic") {
		return paraXML
	}
	if strings.Contains(paraXML, "<wpg:wgp") || strings.Contains(paraXML, "<wps:wsp") || strings.Contains(paraXML, "<w:txbxContent") {
		return paraXML
	}
	return standaloneFigInlineBlockPat.ReplaceAllStringFunc(paraXML, func(inline string) string {
		m := standaloneFigExtentValPat.FindStringSubmatch(inline)
		if len(m) != 3 {
			return inline
		}
		cx, err1 := strconv.ParseInt(m[1], 10, 64)
		cy, err2 := strconv.ParseInt(m[2], 10, 64)
		if err1 != nil || err2 != nil || cx <= 0 || cy <= 0 {
			return inline
		}
		if cx <= maxWidthEMU && cy <= maxHeightEMU {
			return inline
		}
		ratio := float64(maxWidthEMU) / float64(cx)
		if hRatio := float64(maxHeightEMU) / float64(cy); hRatio < ratio {
			ratio = hRatio
		}
		if ratio >= 1.0 || ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
			return inline
		}
		return targetedExtentTagPattern.ReplaceAllStringFunc(inline, func(match string) string {
			sub := targetedExtentTagPattern.FindStringSubmatch(match)
			if len(sub) != 6 {
				return match
			}
			w, e1 := strconv.ParseInt(sub[2], 10, 64)
			h, e2 := strconv.ParseInt(sub[4], 10, 64)
			if e1 != nil || e2 != nil || w <= 0 || h <= 0 {
				return match
			}
			newW := int64(math.Floor(float64(w) * ratio))
			newH := int64(math.Floor(float64(h) * ratio))
			if newW < 10000 && w >= 10000 {
				newW = 10000
			}
			if newH < 10000 && h >= 10000 {
				newH = 10000
			}
			if newW == w && newH == h {
				return match
			}
			return sub[1] + strconv.FormatInt(newW, 10) + sub[3] + strconv.FormatInt(newH, 10) + sub[5]
		})
	})
}
