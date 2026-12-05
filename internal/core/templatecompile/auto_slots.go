package templatecompile

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	autoSlotAnchorPattern      = regexp.MustCompile(`\{\{\s*[a-zA-Z0-9_]+\s*\}\}`)
	autoSlotBodyStartPattern   = regexp.MustCompile(`^第\s*[1一]\s*[章部分篇]|^1(?:\.0)?[\s　、.]*(?:绪\s*论|引\s*言|总\s*论|overview|introduction)|^一[\s　、.．]+\S+`)
	autoSlotAbstractCNPattern  = regexp.MustCompile(`^(?:中文)?摘\s*要$`)
	autoSlotKeywordsCNPattern  = regexp.MustCompile(`^关键词\s*[:：]`)
	autoSlotAbstractENPattern  = regexp.MustCompile(`(?i)^abstract$`)
	autoSlotTOCTriggerPattern  = regexp.MustCompile(`^(?:目\s*录|目\s*次)$`)
	autoSlotReferencesPattern  = regexp.MustCompile(`(?i)^(?:参考文献|references?)$`)
	autoSlotThanksPattern      = regexp.MustCompile(`(?i)^(?:致\s*谢|谢\s*辞|acknowledgements?)$`)
	autoSlotAppendixPattern    = regexp.MustCompile(`(?i)^(?:附\s*录|appendix)`)
	autoSlotPlaceholderPattern = regexp.MustCompile(`(?i)X{3,}|×××|xxx+|请在此|填写|示例|模板|范本|撰写要求|写作规范|格式规范`)
)

// IsPureCompletedThesisExemplar 判断上传的 .docx 是否为“无模板说明、无占位符的学长纯往届成稿论文”。
// 对于纯往届成稿论文，若学生原稿已具备封面与正文结构，应优先走“分区混合重构”链路以彻底杜绝混入他人封面姓名/题目。
func IsPureCompletedThesisExemplar(templatePath string) bool {
	if strings.TrimSpace(templatePath) == "" {
		return false
	}
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return false
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok {
		return false
	}
	docXML := string(raw)
	if autoSlotAnchorPattern.MatchString(docXML) {
		return false
	}
	_, removedCallouts := templateprofile.StripInstructionCalloutsFromXML(docXML)
	if removedCallouts > 0 {
		return false
	}
	spans := splitBodyDirectChildren(extractBodyInnerXML(docXML))
	longProseCount := 0
	for i, elem := range spans {
		txt := autoSlotPlainText(elem)
		if txt == "" {
			continue
		}
		if i < 40 && autoSlotPlaceholderPattern.MatchString(txt) {
			return false
		}
		if len([]rune(txt)) >= 60 && (strings.Contains(txt, "。") || strings.Contains(txt, "，")) {
			longProseCount++
		}
	}
	return longProseCount >= 12
}

// SupportsAutoSlotting 判断普通学校上传的 .docx 模板是否适合通过自动建槽生成装配骨架。
// 条件：可读 DOCX、含 word/document.xml、暂不要求手工 {{...}} 锚点，
// 且结构上具备论文样本边界或明确章节样式骨架。
func SupportsAutoSlotting(templatePath string) bool {
	if strings.TrimSpace(templatePath) == "" {
		return false
	}
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return false
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok {
		return false
	}
	docXML := string(raw)
	if autoSlotAnchorPattern.MatchString(docXML) {
		return true
	}
	elements := splitBodyDirectChildren(extractBodyInnerXML(docXML))
	if len(elements) == 0 {
		return false
	}
	structuralHits := 0
	for _, elem := range elements {
		txt := autoSlotPlainText(elem)
		if autoSlotAbstractCNPattern.MatchString(txt) ||
			autoSlotBodyStartPattern.MatchString(strings.ToLower(txt)) ||
			autoSlotReferencesPattern.MatchString(txt) ||
			autoSlotThanksPattern.MatchString(txt) {
			structuralHits++
		}
	}
	return structuralHits >= 1
}

// CompileAutoSlotted 对普通上传的学校 .docx 模板执行“自动建槽”编译：
// 先剥离前置撰写要求、非目标学科范本与教学批注框，保留目标范本的封面、声明、页眉页脚、styles.xml、numbering.xml、theme1.xml 与各分节设置，
// 在摘要、正文、参考文献、致谢区原地注入结构化占位槽位，返回可直接用于装配的 SkeletonPath。
func (c *Compiler) CompileAutoSlotted(ctx context.Context, templatePath string, opts CompileOptions) (*CompiledTemplatePackage, bool, error) {
	compiled, err := c.Compile(ctx, templatePath, opts)
	if err != nil {
		return nil, false, err
	}
	pkg, err := ooxmlpkg.Open(compiled.SkeletonPath)
	if err != nil {
		return compiled, false, nil
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok {
		return compiled, false, nil
	}
	docXML := string(raw)
	if autoSlotAnchorPattern.MatchString(docXML) {
		return compiled, false, nil
	}
	slottedXML, injected, changed := AnalyzeAndInjectAutoSlotsScoped(docXML, opts.PreferredSample)
	if !changed || len(injected) == 0 {
		return compiled, false, nil
	}
	// 同步剥离模板骨架内所有页眉页脚中的教学批注文本框
	for _, partName := range pkg.Names() {
		base := filepath.Base(partName)
		if (strings.HasPrefix(base, "header") || strings.HasPrefix(base, "footer")) && strings.HasSuffix(base, ".xml") {
			if hfRaw, exists := pkg.Get(partName); exists {
				if cleaned, n := templateprofile.StripInstructionCalloutsFromXML(string(hfRaw)); n > 0 {
					_ = pkg.Set(partName, []byte(cleaned))
				}
			}
		}
	}
	autoSkeleton := filepath.Join(filepath.Dir(compiled.SkeletonPath), "skeleton_autoslot.docx")
	if err := pkg.Set("word/document.xml", []byte(slottedXML)); err != nil {
		return compiled, false, fmt.Errorf("set auto-slotted document.xml: %w", err)
	}
	if err := pkg.Write(autoSkeleton); err != nil {
		return compiled, false, fmt.Errorf("write auto-slotted skeleton: %w", err)
	}
	if _, statErr := os.Stat(autoSkeleton); statErr == nil {
		compiled.SkeletonPath = autoSkeleton
	}
	return compiled, true, nil
}

// AnalyzeAndInjectAutoSlots 在学校模板 word/document.xml 中无损保留封面、页眉页脚与分节定义，
// 并将示例正文/摘要/参考文献/致谢占位段替换为标准 {{slot}} 容器（默认优先理工范本）。
func AnalyzeAndInjectAutoSlots(docXML string) (string, []string, bool) {
	return AnalyzeAndInjectAutoSlotsScoped(docXML, templateprofile.SampleScience)
}

// AnalyzeAndInjectAutoSlotsScoped 支持对混装“撰写要求 + 理工/文科双范本 + 浮动批注框”的学校模板
// 先执行目标范本裁剪与批注剥离，再注入标准 {{slot}} 容器。
func AnalyzeAndInjectAutoSlotsScoped(docXML string, preferredSample string) (string, []string, bool) {
	if strings.TrimSpace(docXML) == "" || autoSlotAnchorPattern.MatchString(docXML) {
		return docXML, nil, false
	}
	cleanedDocXML, _ := templateprofile.StripInstructionCalloutsFromXML(docXML)

	bodyOpenIdx := strings.Index(cleanedDocXML, "<w:body")
	if bodyOpenIdx < 0 {
		return docXML, nil, false
	}
	bodyTagEnd := strings.Index(cleanedDocXML[bodyOpenIdx:], ">")
	if bodyTagEnd < 0 {
		return docXML, nil, false
	}
	bodyContentStart := bodyOpenIdx + bodyTagEnd + 1
	bodyCloseIdx := strings.LastIndex(cleanedDocXML, "</w:body>")
	if bodyCloseIdx < bodyContentStart {
		return docXML, nil, false
	}

	prefix := cleanedDocXML[:bodyContentStart]
	bodyXML := cleanedDocXML[bodyContentStart:bodyCloseIdx]
	suffix := cleanedDocXML[bodyCloseIdx:]

	terminalSectPr := ""
	if loc := findTerminalBodySectPr(bodyXML); loc[0] >= 0 {
		terminalSectPr = bodyXML[loc[0]:loc[1]]
		bodyXML = bodyXML[:loc[0]]
	}

	elements := splitBodyDirectChildren(bodyXML)
	if len(elements) == 0 {
		return docXML, nil, false
	}

	// 裁剪前置撰写规范说明区与非目标学科范本（如 7-1 理工类范本 vs 7-2 文科类范本）
	elements, trimmedTrailingSampleSect := cropElementsToTargetSample(elements, preferredSample)
	if trimmedTrailingSampleSect != "" && terminalSectPr == "" {
		terminalSectPr = trimmedTrailingSampleSect
	}
	if len(elements) == 0 {
		return docXML, nil, false
	}

	absCNIdx, absENIdx, tocIdx, bodyStartIdx, refIdx, thanksIdx, appendixIdx := -1, -1, -1, -1, -1, -1, -1
	for i, elem := range elements {
		if strings.HasPrefix(strings.TrimSpace(elem), "<w:tbl") {
			continue
		}
		txt := autoSlotPlainText(elem)
		lower := strings.ToLower(txt)
		switch {
		case absCNIdx < 0 && autoSlotAbstractCNPattern.MatchString(txt):
			absCNIdx = i
		case absENIdx < 0 && autoSlotAbstractENPattern.MatchString(lower):
			absENIdx = i
		case tocIdx < 0 && autoSlotTOCTriggerPattern.MatchString(txt):
			tocIdx = i
		case bodyStartIdx < 0 && !strings.Contains(txt, "……") && !strings.Contains(txt, "...") && autoSlotBodyStartPattern.MatchString(lower):
			bodyStartIdx = i
		case refIdx < 0 && !strings.Contains(txt, "……") && !strings.Contains(txt, "...") && autoSlotReferencesPattern.MatchString(txt):
			refIdx = i
		case thanksIdx < 0 && !strings.Contains(txt, "……") && !strings.Contains(txt, "...") && autoSlotThanksPattern.MatchString(txt):
			thanksIdx = i
		case appendixIdx < 0 && !strings.Contains(txt, "……") && !strings.Contains(txt, "...") && autoSlotAppendixPattern.MatchString(txt):
			appendixIdx = i
		}
	}

	var out strings.Builder
	var injected []string
	for i := 0; i < len(elements); {
		elem := elements[i]
		switch {
		case i == absCNIdx:
			out.WriteString(elem)
			out.WriteString(makeSlotParagraph("{{abstract_cn_body}}"))
			injected = append(injected, "abstract_cn_body")
			nextStop := findNextSectionAnchor(i+1, len(elements), absENIdx, tocIdx, bodyStartIdx, refIdx, thanksIdx, appendixIdx)
			for j := i + 1; j < nextStop; j++ {
				if sect := extractInlineSectPr(elements[j]); sect != "" {
					out.WriteString(fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr></w:p>`, sect))
				}
			}
			if nextStop > i+1 {
				i = nextStop
			} else {
				i++
			}
		case i == absENIdx:
			out.WriteString(elem)
			out.WriteString(makeSlotParagraph("{{abstract_en_body}}"))
			injected = append(injected, "abstract_en_body")
			nextStop := findNextSectionAnchor(i+1, len(elements), tocIdx, bodyStartIdx, refIdx, thanksIdx, appendixIdx)
			for j := i + 1; j < nextStop; j++ {
				if sect := extractInlineSectPr(elements[j]); sect != "" {
					out.WriteString(fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr></w:p>`, sect))
				}
			}
			if nextStop > i+1 {
				i = nextStop
			} else {
				i++
			}
		case i == tocIdx:
			// 保留目录标题，清除手敲点线假目录条目，保留节尾分节符
			out.WriteString(elem)
			nextStop := findNextSectionAnchor(i+1, len(elements), bodyStartIdx, refIdx, thanksIdx, appendixIdx)
			for j := i + 1; j < nextStop; j++ {
				if sect := extractInlineSectPr(elements[j]); sect != "" {
					out.WriteString(fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr></w:p>`, sect))
				}
			}
			if nextStop > i+1 {
				i = nextStop
			} else {
				i++
			}
		case i == bodyStartIdx:
			out.WriteString(makeSlotParagraph("{{content_blocks}}"))
			injected = append(injected, "content_blocks")
			nextStop := findNextSectionAnchor(i+1, len(elements), refIdx, thanksIdx, appendixIdx)
			for j := i; j < nextStop; j++ {
				if sect := extractInlineSectPr(elements[j]); sect != "" {
					out.WriteString(fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr></w:p>`, sect))
				}
			}
			i = nextStop
		case i == refIdx:
			out.WriteString(elem)
			out.WriteString(makeSlotParagraph("{{references}}"))
			injected = append(injected, "references")
			nextStop := findNextSectionAnchor(i+1, len(elements), thanksIdx, appendixIdx)
			for j := i + 1; j < nextStop; j++ {
				if sect := extractInlineSectPr(elements[j]); sect != "" {
					out.WriteString(fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr></w:p>`, sect))
				}
			}
			if nextStop > i+1 {
				i = nextStop
			} else {
				i++
			}
		case i == thanksIdx:
			out.WriteString(elem)
			out.WriteString(makeSlotParagraph("{{acknowledgement}}"))
			injected = append(injected, "acknowledgement")
			nextStop := findNextSectionAnchor(i+1, len(elements), appendixIdx)
			for j := i + 1; j < nextStop; j++ {
				if sect := extractInlineSectPr(elements[j]); sect != "" {
					out.WriteString(fmt.Sprintf(`<w:p><w:pPr>%s</w:pPr></w:p>`, sect))
				}
			}
			if nextStop > i+1 {
				i = nextStop
			} else {
				i++
			}
		default:
			out.WriteString(elem)
			i++
		}
	}
	if !containsAutoSlot(injected, "content_blocks") {
		out.WriteString(makeSlotParagraph("{{content_blocks}}"))
		injected = append(injected, "content_blocks")
	}
	out.WriteString(terminalSectPr)
	return prefix + out.String() + suffix, injected, len(injected) > 0
}

func cropElementsToTargetSample(elements []string, preferredSample string) ([]string, string) {
	sciAnchor, artsAnchor := -1, -1
	for i, elem := range elements {
		txt := strings.ReplaceAll(autoSlotPlainText(elem), " ", "")
		if sciAnchor < 0 && strings.Contains(txt, "理工类") && (strings.Contains(txt, "范本") || strings.Contains(txt, "模板") || strings.Contains(txt, "示例")) {
			sciAnchor = i
		}
		if artsAnchor < 0 && (strings.Contains(txt, "文科类") || strings.Contains(txt, "经管类") || strings.Contains(txt, "人文社科")) && (strings.Contains(txt, "范本") || strings.Contains(txt, "模板") || strings.Contains(txt, "示例")) {
			artsAnchor = i
		}
	}
	if sciAnchor >= 0 {
		end := len(elements)
		if artsAnchor > sciAnchor {
			end = artsAnchor
		}
		if strings.EqualFold(strings.TrimSpace(preferredSample), templateprofile.SampleArts) && artsAnchor > sciAnchor && artsAnchor+1 < len(elements) {
			return elements[artsAnchor+1:], ""
		}
		if sciAnchor+1 < end {
			selected := elements[sciAnchor+1 : end]
			// 若被裁掉的尾部前最后一个元素携带该范本末节 sectPr，提取以维持分节闭合
			lastSect := ""
			if len(selected) > 0 {
				lastSect = extractInlineSectPr(selected[len(selected)-1])
			}
			return selected, lastSect
		}
	}
	// 检查是否为“前半部撰写规范 + 后半部单一内嵌封面范本”（如河北师大附件4）
	if len(elements) > 10 {
		firstNonEmpty := ""
		for _, elem := range elements {
			if t := strings.ReplaceAll(autoSlotPlainText(elem), " ", ""); t != "" {
				firstNonEmpty = t
				break
			}
		}
		if strings.Contains(firstNonEmpty, "撰写规范") || strings.Contains(firstNonEmpty, "写作规范") || strings.Contains(firstNonEmpty, "撰写要求") || strings.HasPrefix(firstNonEmpty, "附件") {
			for i := 3; i < len(elements); i++ {
				t := strings.ReplaceAll(autoSlotPlainText(elements[i]), " ", "")
				if t == "毕业论文（设计）" || t == "毕业设计（论文）" || t == "本科毕业论文（设计）" || t == "本科毕业设计（论文）" {
					start := i
					for j := i - 1; j >= 1 && j >= i-6; j-- {
						prev := strings.ReplaceAll(autoSlotPlainText(elements[j]), " ", "")
						if strings.HasPrefix(prev, "学号") || strings.HasPrefix(prev, "分类号") || strings.HasSuffix(prev, "大学") || strings.HasSuffix(prev, "学院") {
							start = j
						}
					}
					return elements[start:], ""
				}
			}
		}
	}
	return elements, ""
}

func extractBodyInnerXML(docXML string) string {
	bodyOpenIdx := strings.Index(docXML, "<w:body")
	if bodyOpenIdx < 0 {
		return ""
	}
	bodyTagEnd := strings.Index(docXML[bodyOpenIdx:], ">")
	if bodyTagEnd < 0 {
		return ""
	}
	bodyContentStart := bodyOpenIdx + bodyTagEnd + 1
	bodyCloseIdx := strings.LastIndex(docXML, "</w:body>")
	if bodyCloseIdx < bodyContentStart {
		return ""
	}
	inner := docXML[bodyContentStart:bodyCloseIdx]
	if loc := findTerminalBodySectPr(inner); loc[0] >= 0 {
		inner = inner[:loc[0]]
	}
	return inner
}

// splitBodyDirectChildren 深度平衡地切分 <w:body> 的直接子块（w:p / w:tbl / w:sdt），
// 避免正则在嵌套 <w:txbxContent><w:p> 或嵌套表格处提前截断破坏 XML。
func splitBodyDirectChildren(bodyXML string) []string {
	if strings.TrimSpace(bodyXML) == "" {
		return nil
	}
	wrapped := "<root>" + bodyXML + "</root>"
	const rootPrefixLen = len("<root>")
	decoder := xml.NewDecoder(strings.NewReader(wrapped))
	var (
		children  []string
		depth     int
		elemStart = -1
		elemTag   string
	)
	for {
		offsetBefore := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 && (el.Name.Local == "p" || el.Name.Local == "tbl" || el.Name.Local == "sdt") {
				elemStart = offsetBefore - rootPrefixLen
				elemTag = el.Name.Local
			}
		case xml.EndElement:
			if depth == 2 && elemStart >= 0 && el.Name.Local == elemTag {
				elemEnd := int(decoder.InputOffset()) - rootPrefixLen
				if elemStart >= 0 && elemEnd <= len(bodyXML) && elemEnd > elemStart {
					children = append(children, bodyXML[elemStart:elemEnd])
				}
				elemStart = -1
				elemTag = ""
			}
			depth--
		}
	}
	return children
}

func makeSlotParagraph(token string) string {
	return `<w:p><w:r><w:t>` + token + `</w:t></w:r></w:p>`
}

func containsAutoSlot(items []string, target string) bool {
	for _, it := range items {
		if it == target {
			return true
		}
	}
	return false
}

func findNextSectionAnchor(start, end int, anchors ...int) int {
	best := end
	for _, a := range anchors {
		if a >= start && a < best {
			best = a
		}
	}
	return best
}

func findTerminalBodySectPr(bodyXML string) [2]int {
	idx := strings.LastIndex(bodyXML, "<w:sectPr")
	if idx < 0 {
		return [2]int{-1, -1}
	}
	tail := bodyXML[idx:]
	if strings.Contains(tail, "</w:p>") || strings.Contains(tail, "</w:tbl>") || strings.Contains(tail, "</w:sdt>") {
		return [2]int{-1, -1}
	}
	return [2]int{idx, len(bodyXML)}
}

var autoSlotSectPrPattern = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>|<w:sectPr\b[^>]*/>`)

func extractInlineSectPr(elemXML string) string {
	if strings.HasPrefix(strings.TrimSpace(elemXML), "<w:tbl") {
		return ""
	}
	return autoSlotSectPrPattern.FindString(elemXML)
}

// autoSlotPlainText 提取段落/块的宿主可见纯文本，自动跳过 mc:Fallback、浮动文本框(txbxContent/textbox)、域指令与删除修订。
func autoSlotPlainText(rawXML string) string {
	host, _ := templateprofile.ExtractParagraphHostAndCallouts(rawXML)
	return strings.TrimSpace(strings.Join(strings.Fields(host), " "))
}
