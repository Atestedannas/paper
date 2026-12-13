package templateapply

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
)

var (
	circledNoteCharPattern = regexp.MustCompile(`[\x{2460}-\x{2473}]+`)
	singleRunXMLPattern    = regexp.MustCompile(`(?s)<w:r(?:\s[^>]*)?>.*?</w:r>`)
	runOpenTagPattern      = regexp.MustCompile(`^<w:r(?:\s[^>]*)?>`)
	runPrXMLPattern        = regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>|<w:rPr\b[^>]*/>`)
	runTextTagPattern      = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
)

// ApplyInlineCircledNoteSuperscripts 为正文（body / body_list）段落中尚未设置上标的带圈注释序号 ①–⑳
// 自动拆分 run 并补齐 <w:vertAlign w:val="superscript"/>，跳过公式、域代码、已有上标与注释行首条目。
func ApplyInlineCircledNoteSuperscripts(ctx context.Context, path string, assignments []roleclassify.Assignment) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	rawDoc, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, changed := ApplyInlineCircledNoteSuperscriptsInDocumentXML(string(rawDoc), assignments)
	if changed == 0 || updated == string(rawDoc) {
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

// ApplyInlineCircledNoteSuperscriptsInDocumentXML 对内存 document.xml 执行正文带圈注释序号自动上标。
func ApplyInlineCircledNoteSuperscriptsInDocumentXML(docXML string, assignments []roleclassify.Assignment) (string, int) {
	if strings.TrimSpace(docXML) == "" || !circledNoteCharPattern.MatchString(docXML) {
		return docXML, 0
	}
	remapped := remapRoleAssignments(docXML, assignments)
	roleByParaID := make(map[string]string, len(remapped))
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if id := strings.ToUpper(extractAssignmentParaID(a.NodeID)); id != "" {
			roleByParaID[id] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	changedParas := 0
	elemIdx := -1
	inField := false
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(docXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		role := ""
		if pid := ooxmlpkg.ParagraphParaID(elem); pid != "" {
			role = roleByParaID[strings.ToUpper(pid)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}
		if role != "body" && role != "body_list" {
			return elem
		}
		// 跳过注释条目前导（如段落一开头即为 ① 王氏所言...）或整段不含带圈字符
		plainTrimmed := strings.TrimSpace(paragraphPlainText(elem))
		if plainTrimmed == "" || !circledNoteCharPattern.MatchString(plainTrimmed) {
			return elem
		}
		if loc := circledNoteCharPattern.FindStringIndex(plainTrimmed); loc != nil && loc[0] == 0 {
			return elem
		}

		// 若段落位于域代码块或包含公式，跳过含域指令的 run
		nextPara, paraChanged := applyCircledSuperscriptToParagraph(elem, &inField)
		if paraChanged {
			changedParas++
		}
		return nextPara
	})
	return updated, changedParas
}

func extractAssignmentParaID(nodeID string) string {
	trimmed := strings.TrimSpace(nodeID)
	if len(trimmed) > 2 && (strings.HasPrefix(trimmed, "p:") || strings.HasPrefix(trimmed, "P:")) {
		return trimmed[2:]
	}
	return trimmed
}

func applyCircledSuperscriptToParagraph(paraXML string, inField *bool) (string, bool) {
	changed := false
	next := singleRunXMLPattern.ReplaceAllStringFunc(paraXML, func(runXML string) string {
		if strings.Contains(runXML, `<w:fldChar`) {
			if strings.Contains(runXML, `fldCharType="begin"`) {
				*inField = true
			}
			if strings.Contains(runXML, `fldCharType="end"`) {
				*inField = false
			}
			return runXML
		}
		if *inField || strings.Contains(runXML, `<w:instrText`) || strings.Contains(runXML, `<m:oMath`) ||
			strings.Contains(runXML, `<w:drawing`) || strings.Contains(runXML, `<w:pict`) || strings.Contains(runXML, `<v:`) {
			return runXML
		}
		// 已经设置 vertAlign（例如 superscript/subscript）则不重复改造
		if strings.Contains(runXML, `<w:vertAlign`) {
			return runXML
		}
		tMatches := runTextTagPattern.FindAllStringSubmatchIndex(runXML, -1)
		if len(tMatches) != 1 {
			return runXML
		}
		innerEscaped := runXML[tMatches[0][2]:tMatches[0][3]]
		text := html.UnescapeString(innerEscaped)
		locs := circledNoteCharPattern.FindAllStringIndex(text, -1)
		if len(locs) == 0 {
			return runXML
		}

		openMatch := runOpenTagPattern.FindString(runXML)
		if openMatch == "" {
			openMatch = "<w:r>"
		}
		rPr := runPrXMLPattern.FindString(runXML)

		var builder strings.Builder
		cursor := 0
		for _, loc := range locs {
			if loc[0] > cursor {
				builder.WriteString(buildSplitTextRun(openMatch, rPr, text[cursor:loc[0]], false))
			}
			supRun := buildSplitTextRun(openMatch, rPr, text[loc[0]:loc[1]], true)
			builder.WriteString(supRun)
			cursor = loc[1]
		}
		if cursor < len(text) {
			builder.WriteString(buildSplitTextRun(openMatch, rPr, text[cursor:], false))
		}
		changed = true
		return builder.String()
	})
	return next, changed
}

func buildSplitTextRun(openTag, rPr, segment string, superscript bool) string {
	escaped := html.EscapeString(segment)
	tTag := `<w:t>` + escaped + `</w:t>`
	if strings.HasPrefix(segment, " ") || strings.HasSuffix(segment, " ") || strings.Contains(segment, "  ") {
		tTag = `<w:t xml:space="preserve">` + escaped + `</w:t>`
	}
	rawRun := openTag + rPr + tTag + `</w:r>`
	if !superscript {
		return rawRun
	}
	if patched, ok := ooxmlpatch.ApplyRunProperties(rawRun, ooxmlpatch.RunPropertiesSpec{VerticalAlign: "superscript"}); ok {
		return patched
	}
	return rawRun
}
