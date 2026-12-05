package templateapply

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	dirtyFirstTextElementPattern = regexp.MustCompile(`(?s)<w:t(?:\s+[^>]*)?>(.*?)</w:t>`)
	dirtyCodeLineStartPattern    = regexp.MustCompile(`^(?:(?://|/\*|\*|#include\b|import\b|package\b|func\b|public\b|private\b|protected\b|class\b|def\b|if\s*\(|for\s*\(|while\s*\(|return\b|SELECT\b|INSERT\b|CREATE\b)|[\{\}\[\];<>])`)
)

// CleanDirtyFormatting 在应用模板首行缩进前清洗学生原稿正文/摘要/致谢段落首部的手敲全角/连续半角空格伪缩进，
// 防止套用模板 firstLineChars="200" 后产生“4 字符双倍缩进”的高频排版缺陷，同时严格跳过代码段落与表格段落。
func CleanDirtyFormatting(ctx context.Context, path string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil || len(assignments) == 0 {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, count := CleanDirtyFormattingInDocumentXML(string(content), profile, assignments)
	if count == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return count, nil
}

// CleanDirtyFormattingInDocumentXML 对 document.xml 执行段首伪缩进空格清洗并返回修改段落数。
func CleanDirtyFormattingInDocumentXML(documentXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, int) {
	if profile == nil || strings.TrimSpace(documentXML) == "" || len(assignments) == 0 {
		return documentXML, 0
	}
	remapped := remapRoleAssignments(documentXML, assignments)
	roleByParaID := map[string]string{}
	roleByIndex := map[int]string{}
	for _, a := range remapped {
		if strings.HasPrefix(strings.ToUpper(a.NodeID), "P:") {
			roleByParaID[strings.ToUpper(a.NodeID)] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	changes := 0
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") {
			return elem
		}
		role := ""
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			role = roleByParaID["P:"+strings.ToUpper(id)]
		}
		if role == "" {
			role = roleByIndex[elemIdx]
		}
		if !roleRequiresCleanLeadingSpaces(role, profile) || looksLikeCodeParagraph(elem) {
			return elem
		}
		cleaned, changed := stripParagraphLeadingManualIndentSpaces(elem)
		if changed {
			changes++
			return cleaned
		}
		return elem
	})
	return updated, changes
}

func roleRequiresCleanLeadingSpaces(role string, profile *templateprofile.Profile) bool {
	switch role {
	case "body", "abstract_body", "abstract_en_body", "acknowledgements":
	default:
		return false
	}
	styleKey := role
	if role == "abstract_body" {
		if _, ok := profile.Styles["abstract_body"]; !ok {
			styleKey = "body"
		}
	}
	rule, ok := profile.Styles[styleKey]
	if !ok {
		return false
	}
	return (rule.FirstLineChars != "" && rule.FirstLineChars != "0") || (rule.FirstLineTwips != "" && rule.FirstLineTwips != "0")
}

func looksLikeCodeParagraph(paraXML string) bool {
	lower := strings.ToLower(paraXML)
	for _, font := range []string{"consolas", "courier", "menlo", "monaco", "fira code", "jetbrains mono"} {
		if strings.Contains(lower, font) {
			return true
		}
	}
	plain := strings.TrimSpace(paragraphPlainText(paraXML))
	return dirtyCodeLineStartPattern.MatchString(plain)
}

func stripParagraphLeadingManualIndentSpaces(paraXML string) (string, bool) {
	if strings.Contains(paraXML, "<w:fldChar") || strings.Contains(paraXML, "<w:instrText") {
		return paraXML, false
	}
	locs := dirtyFirstTextElementPattern.FindAllStringSubmatchIndex(paraXML, -1)
	if len(locs) == 0 {
		return paraXML, false
	}

	var out strings.Builder
	cursor := 0
	changed := false
	strippedDone := false

	for _, loc := range locs {
		out.WriteString(paraXML[cursor:loc[0]])
		fullTag := paraXML[loc[0]:loc[1]]
		innerRaw := paraXML[loc[2]:loc[3]]
		decoded := html.UnescapeString(innerRaw)

		if !strippedDone {
			if decoded == "" {
				out.WriteString(fullTag)
				cursor = loc[1]
				continue
			}
			// 检查前导空白：至少 1 个全角空格(\u3000)/制表符，或至少 2 个连续半角空格
			leadingRunes := 0
			hasFullWidthOrTab := false
			spaceCount := 0
			for _, r := range decoded {
				if r == '\u3000' || r == '\t' {
					hasFullWidthOrTab = true
					leadingRunes++
				} else if r == ' ' || r == '\u00a0' {
					spaceCount++
					leadingRunes++
				} else if unicode.IsSpace(r) {
					leadingRunes++
				} else {
					break
				}
			}
			if leadingRunes > 0 && (hasFullWidthOrTab || spaceCount >= 2) {
				runes := []rune(decoded)
				rest := string(runes[leadingRunes:])
				if rest == "" && len(locs) > 1 {
					// 该首个 <w:t> 全是手工缩进空格，清空它并继续检查紧邻的下一个 <w:t>
					out.WriteString("<w:t></w:t>")
					changed = true
					cursor = loc[1]
					continue
				}
				if rest != "" {
					escaped := html.EscapeString(rest)
					if strings.HasPrefix(rest, " ") || strings.HasSuffix(rest, " ") {
						out.WriteString(`<w:t xml:space="preserve">` + escaped + `</w:t>`)
					} else {
						out.WriteString(`<w:t>` + escaped + `</w:t>`)
					}
					changed = true
				} else {
					out.WriteString(fullTag)
				}
			} else {
				out.WriteString(fullTag)
			}
			strippedDone = true
		} else {
			out.WriteString(fullTag)
		}
		cursor = loc[1]
	}
	out.WriteString(paraXML[cursor:])
	return out.String(), changed
}
