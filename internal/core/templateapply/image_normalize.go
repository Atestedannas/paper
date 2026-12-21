package templateapply

import (
	"regexp"
	"strings"
)

var (
	wpAnchorBlockPattern       = regexp.MustCompile(`(?s)<wp:anchor\b[^>]*>.*?</wp:anchor>`)
	wpExtentTagPattern         = regexp.MustCompile(`(?s)<wp:extent\b[^>]*/>|<wp:extent\b[^>]*>.*?</wp:extent>`)
	wpEffectExtentTagPattern   = regexp.MustCompile(`(?s)<wp:effectExtent\b[^>]*/>|<wp:effectExtent\b[^>]*>.*?</wp:effectExtent>`)
	wpDocPrTagPattern          = regexp.MustCompile(`(?s)<wp:docPr\b[^>]*/>|<wp:docPr\b[^>]*>.*?</wp:docPr>`)
	wpCNvGraphicFrameTagPat    = regexp.MustCompile(`(?s)<wp:cNvGraphicFramePr\b[^>]*/>|<wp:cNvGraphicFramePr\b[^>]*>.*?</wp:cNvGraphicFramePr>`)
	aGraphicBlockPattern       = regexp.MustCompile(`(?s)<a:graphic\b[^>]*>.*?</a:graphic>`)
	bodyH1StartDetectPattern   = regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|[1-9]\d?\s+(?:绪\s*论|引\s*言|[^\d.\s年月日])|[1-9]\d?(?:绪论|引言))`)
	trailingDigitsGuardPattern = regexp.MustCompile(`\d+$`)
)

// normalizeBodyFloatingBitmapAnchors 将正文一级章之后的纯位图浮动锚点（<wp:anchor>）
// 安全归一化为嵌入式（<wp:inline>），防止正文中“四周型/浮于文字上方”图片漂移盖字；
// 封面与声明页之前的元素、含文本框（txbxContent）与组合图形（wpg:wgp）均 100% 原样保留。
func normalizeBodyFloatingBitmapAnchors(documentXML string) (string, int) {
	if !strings.Contains(documentXML, "<wp:anchor") {
		return documentXML, 0
	}
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) == 0 {
		return documentXML, 0
	}

	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	changes := 0
	bodyStarted := false
	inTOC := false

	for _, loc := range locs {
		elem := documentXML[loc[0]:loc[1]]
		if strings.HasPrefix(elem, "<w:tbl") {
			continue
		}
		if strings.Contains(elem, `TOC \o`) || strings.Contains(elem, " TOC ") {
			inTOC = true
			continue
		}
		if inTOC {
			if strings.Contains(elem, `w:fldCharType="end"`) {
				inTOC = false
			}
			continue
		}

		if !bodyStarted {
			plain := strings.TrimSpace(paragraphPlainText(elem))
			compact := strings.Join(strings.Fields(plain), "")
			lower := strings.ToLower(strings.Join(strings.Fields(plain), " "))
			if plain != "" && len([]rune(plain)) <= 45 && !strings.ContainsAny(plain, "。！？；") && !trailingDigitsGuardPattern.MatchString(compact) {
				if strings.HasPrefix(compact, "1绪论") ||
					strings.HasPrefix(compact, "1引言") ||
					strings.HasPrefix(lower, "1 introduction") ||
					strings.HasPrefix(lower, "chapter 1") ||
					bodyH1StartDetectPattern.MatchString(plain) {
					bodyStarted = true
				}
			}
		}
		if !bodyStarted || !strings.Contains(elem, "<w:drawing") || !strings.Contains(elem, "<wp:anchor") {
			continue
		}

		updatedPara, paraChanges := convertParaBitmapAnchorsToInline(elem)
		if paraChanges == 0 || updatedPara == elem {
			continue
		}
		if loc[0] > cursor {
			out.WriteString(documentXML[cursor:loc[0]])
		}
		out.WriteString(updatedPara)
		cursor = loc[1]
		changes += paraChanges
	}

	if changes == 0 {
		return documentXML, 0
	}
	if cursor < len(documentXML) {
		out.WriteString(documentXML[cursor:])
	}
	return out.String(), changes
}

func convertParaBitmapAnchorsToInline(paraXML string) (string, int) {
	converted := 0
	updated := wpAnchorBlockPattern.ReplaceAllStringFunc(paraXML, func(anchor string) string {
		// 仅转换纯位图锚点，绝不动含文本框、批注框或组合图形的 DrawingML
		if !strings.Contains(anchor, "<pic:pic") || !strings.Contains(anchor, "<a:blip") {
			return anchor
		}
		if strings.Contains(anchor, "txbxContent") || strings.Contains(anchor, "wps:txbx") ||
			strings.Contains(anchor, "wpg:wgp") || strings.Contains(anchor, "v:textbox") {
			return anchor
		}
		extent := wpExtentTagPattern.FindString(anchor)
		docPr := wpDocPrTagPattern.FindString(anchor)
		graphic := aGraphicBlockPattern.FindString(anchor)
		if extent == "" || docPr == "" || graphic == "" {
			return anchor
		}
		effectExtent := wpEffectExtentTagPattern.FindString(anchor)
		cNvFramePr := wpCNvGraphicFrameTagPat.FindString(anchor)

		var inline strings.Builder
		inline.Grow(len(anchor))
		inline.WriteString(`<wp:inline distT="0" distB="0" distL="0" distR="0">`)
		inline.WriteString(extent)
		if effectExtent != "" {
			inline.WriteString(effectExtent)
		}
		inline.WriteString(docPr)
		if cNvFramePr != "" {
			inline.WriteString(cNvFramePr)
		}
		inline.WriteString(graphic)
		inline.WriteString(`</wp:inline>`)
		converted++
		return inline.String()
	})
	return updated, converted
}
