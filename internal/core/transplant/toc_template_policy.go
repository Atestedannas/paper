package transplant

import (
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

var (
	tocEntryTrailingPageRegex = regexp.MustCompile(`(?:[.\s·…．\-\t]+|[.\s·…．\-\t]*\d+)\s*$`)
	tocEntryCalloutNoteRegex  = regexp.MustCompile(`(?:\(|（)[^)）]*(?:可删除|无[^)）]*内容|必填|可选|注：)[^)）]*(?:\)|）)`)
	tocDocParaPattern         = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	tocTextRunPattern         = regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
)

// NormalizeUnnumberedTOCHeadingDisplay 清理模板目录或正文无编号标题中的说明括号与尾部页码/前导点，返回规范展示文本。
func NormalizeUnnumberedTOCHeadingDisplay(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	trimmed = tocEntryCalloutNoteRegex.ReplaceAllString(trimmed, "")
	for {
		next := strings.TrimSpace(tocEntryTrailingPageRegex.ReplaceAllString(trimmed, ""))
		if next == trimmed || next == "" {
			break
		}
		trimmed = next
	}
	return strings.TrimSpace(trimmed)
}

// CanonicalUnnumberedTOCCategory 将无编号顶级结构标题归一化为标准类别键；不属于无编号结构标题则返回空串。
func CanonicalUnnumberedTOCCategory(text string) string {
	cleaned := NormalizeUnnumberedTOCHeadingDisplay(text)
	if cleaned == "" {
		return ""
	}
	compact := strings.ToLower(strings.Join(strings.Fields(cleaned), ""))
	if compact == "" || compact == "目录" || compact == "目次" || compact == "contents" || compact == "tableofcontents" {
		return ""
	}
	// 带阿拉伯数字前缀的章节（如 "1绪论"、"2.1研究背景"）由数字编号通道收录，避免与无编号类别混淆
	if isNumberedHeadingText(cleaned) {
		return ""
	}
	switch compact {
	case "绪论", "引言", "前言", "introduction":
		return "intro"
	case "结论", "总结", "结语", "结论/总结", "结论与展望", "结束语", "conclusion", "conclusions":
		return "conclusion"
	case "注释", "注解", "notes":
		return "notes"
	case "参考文献", "references", "bibliography":
		return "references"
	case "致谢", "谢辞", "鸣谢", "acknowledgements", "acknowledgement", "acknowledgments":
		return "acknowledgements"
	}
	if strings.HasPrefix(compact, "附录") || strings.HasPrefix(compact, "appendix") {
		return "appendix"
	}
	return ""
}

// ExtractTemplateTOCUnnumberedCategories 扫描模板目录区域各条目的文本，抽取该模板实际允许收录的无编号标题类别。
func ExtractTemplateTOCUnnumberedCategories(tocParagraphTexts []string) map[string]bool {
	allowed := make(map[string]bool)
	for _, raw := range tocParagraphTexts {
		for _, line := range strings.Split(raw, "\n") {
			if cat := CanonicalUnnumberedTOCCategory(line); cat != "" {
				allowed[cat] = true
			}
		}
	}
	return allowed
}

// MatchAllowedUnnumberedTOCHeading 判断标题是否属于模板目录允许收录的无编号结构标题。
func MatchAllowedUnnumberedTOCHeading(text string, allowed map[string]bool) bool {
	if len(allowed) == 0 {
		return false
	}
	cat := CanonicalUnnumberedTOCCategory(text)
	return cat != "" && allowed[cat]
}

// ExtractTemplateTOCUnnumberedFromPackage 从模板 DOCX 包的目录区域提取模板实际收录的无编号标题类别集合。
func ExtractTemplateTOCUnnumberedFromPackage(pkg *ooxmlpkg.DocxPackage) map[string]bool {
	if pkg == nil {
		return nil
	}
	rawDoc, ok := pkg.Get(defaultPatchTarget)
	if !ok {
		return nil
	}
	return extractTemplateTOCUnnumberedFromDocXML(string(rawDoc))
}

func extractTemplateTOCUnnumberedFromDocXML(docXML string) map[string]bool {
	if strings.TrimSpace(docXML) == "" {
		return nil
	}
	paras := tocDocParaPattern.FindAllString(docXML, -1)
	inTOC := false
	tocEntriesSeen := 0
	var lines []string
	for _, p := range paras {
		plain := strings.TrimSpace(extractPlainTextFromTOCPara(p))
		compact := strings.ToLower(strings.Join(strings.Fields(plain), ""))
		if !inTOC {
			if compact == "目录" || compact == "目次" || compact == "contents" || compact == "tableofcontents" {
				inTOC = true
			}
			continue
		}
		if compact == "正文格式范例" || strings.HasPrefix(compact, "正文详细格式要求") {
			break
		}
		if plain != "" {
			hasTOCStyle := strings.Contains(p, `pStyle w:val="TOC`) || strings.Contains(p, `<w:instrText`) || strings.Contains(p, `<w:tab`)
			hasDotsOrPage := tocEntryTrailingPageRegex.MatchString(plain) && regexp.MustCompile(`\d+\s*$`).MatchString(plain)
			isEntryLike := hasTOCStyle || hasDotsOrPage || CanonicalUnnumberedTOCCategory(plain) != ""
			if tocEntriesSeen > 0 && !isEntryLike && (isNumberedHeadingText(plain) || strings.Contains(compact, "章")) {
				break
			}
			if isEntryLike {
				lines = append(lines, plain)
				tocEntriesSeen++
			}
		}
		if tocEntriesSeen > 0 && strings.Contains(p, "<w:sectPr") {
			break
		}
		if len(lines) >= 120 {
			break
		}
	}
	return ExtractTemplateTOCUnnumberedCategories(lines)
}

func extractPlainTextFromTOCPara(paraXML string) string {
	var b strings.Builder
	for _, m := range tocTextRunPattern.FindAllStringSubmatch(paraXML, -1) {
		if len(m) == 2 {
			b.WriteString(m[1])
		}
	}
	return b.String()
}
