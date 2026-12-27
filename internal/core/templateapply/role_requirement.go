package templateapply

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var chineseFigureCaptionPrefix = regexp.MustCompile(`^图[0-9]`)
var englishFigureCaptionPrefix = regexp.MustCompile(`(?i)^(?:figure|fig\.?)[ \t]+[0-9]`)
var tocChapterEntry = regexp.MustCompile(`(?i)^(?:第[一二三四五六七八九十百零0-9]+章|Chapter[ \t]+(?:[1-9][0-9]*|[IVXLCDM]+)[ \t]+\S|[一二三四五六七八九十百]+、|[1-9][0-9]*[、．.]?[ \t\x{3000}]+[^0-9.]|[1-9][0-9]*[、．.]?[\p{Han}]|(?:绪论|引言|Introduction)[ \t\x{3000}]*[0-9IVXLCDM]*$)`)
var inlineLabelBookmarks = regexp.MustCompile(`<w:bookmark(?:Start|End)\b[^>]*/>`)

func roleStyleKeyForProfile(profile *templateprofile.Profile, role, text string, level ...int) string {
	if key := templateprofile.NumericHeadingFontStyleKey(profile, role, text); key != "" {
		return key
	}
	if profile != nil && role == "toc_entry" && len(level) > 0 && level[0] == 1 && tocChapterEntry.MatchString(strings.TrimSpace(text)) {
		if _, exists := profile.Styles["toc_entry_chapter"]; exists {
			return "toc_entry_chapter"
		}
	}
	return RoleStyleKey(role, text, level...)
}

// RoleStyleKey distinguishes an inline abstract body from a standalone title.
func RoleStyleKey(role, text string, level ...int) string {
	if role == "figure_caption" {
		trimmed := strings.TrimSpace(text)
		if chineseFigureCaptionPrefix.MatchString(strings.Join(strings.Fields(trimmed), "")) {
			return preferStyleKey("figure_caption_cn", role)
		}
		if englishFigureCaptionPrefix.MatchString(trimmed) {
			return preferStyleKey("figure_caption_en", role)
		}
	}
	if role == "toc_title" {
		normalized := strings.ToLower(strings.Join(strings.Fields(text), ""))
		if normalized == "contents" || normalized == "tableofcontents" {
			return "toc_title_en"
		}
	}
	if role == "toc_entry" && len(level) > 0 && level[0] > 1 {
		return fmt.Sprintf("toc_entry_%d", level[0])
	}
	if role == "abstract_en" {
		if _, _, ok := matchEnglishAbstractInlineLabel(text); ok {
			return "abstract_en_body"
		}
	}
	return roleToProfileKey(role)
}

// RoleStyleRequirementForText is shared by planning and final verification.
func RoleStyleRequirementForText(profile *templateprofile.Profile, role, text string, level ...int) (templateprofile.StyleRule, bool) {
	if profile == nil {
		return templateprofile.StyleRule{}, false
	}
	return RoleStyleRequirementForKey(profile, roleStyleKeyForProfile(profile, role, text, level...))
}

// RoleStyleRequirementForKey resolves the exact rule selected by the repair plan.
func RoleStyleRequirementForKey(profile *templateprofile.Profile, key string) (templateprofile.StyleRule, bool) {
	if profile == nil {
		return templateprofile.StyleRule{}, false
	}
	return resolveTemplateProfileStyle(profile.Styles, key)
}

// applyInlineLabel restores a paragraph-prefix label across adjacent text runs.
// Semantic boundaries are never crossed, and only a plain boundary run is split.
func applyInlineLabel(paragraph string, profile *templateprofile.Profile, key, prefix string) string {
	if profile == nil || prefix == "" {
		return paragraph
	}
	rule, ok := profile.Styles[key]
	if !ok && key == "abstract_cn" {
		rule, ok = profile.Styles["abstract_title"]
	}
	if !ok {
		return paragraph
	}
	style, ok := paragraphStyleFromTemplateProfile(rule)
	if !ok {
		return paragraph
	}
	fragments, labelEnd := inlineLabelPrefix(paragraph, prefix)
	if labelEnd == 0 {
		return paragraph
	}
	var updated strings.Builder
	last, offset := 0, 0
	for _, part := range fragments {
		updated.WriteString(paragraph[last:part.start])
		run := paragraph[part.start:part.end]
		end := labelEnd - offset
		if part.text == "" {
			updated.WriteString(run)
		} else if end >= len(part.text) {
			updated.WriteString(applyRunProperties(run, style))
		} else {
			left := strings.Replace(run, part.node, `<w:t xml:space="preserve">`+html.EscapeString(part.text[:end])+`</w:t>`, 1)
			right := strings.Replace(run, part.node, `<w:t xml:space="preserve">`+html.EscapeString(part.text[end:])+`</w:t>`, 1)
			updated.WriteString(applyRunProperties(left, style))
			updated.WriteString(right)
		}
		last, offset = part.end, offset+len(part.text)
	}
	updated.WriteString(paragraph[last:])
	return updated.String()
}

type inlineLabelFragment struct {
	start, end int
	text, node string
}

// inlineLabelPrefix is shared by the writer and its saved-output verifier.
func inlineLabelPrefix(paragraph, prefix string) ([]inlineLabelFragment, int) {
	indexes := runPattern.FindAllStringIndex(paragraph, -1)
	if prefix == "" || len(indexes) == 0 {
		return nil, 0
	}
	open := strings.Index(paragraph, ">")
	if open < 0 || open >= indexes[0][0] {
		return nil, 0
	}
	leading := strings.TrimSpace(paragraph[open+1 : indexes[0][0]])
	if properties := paragraphPropertiesPattern.FindString(leading); properties != "" && strings.HasPrefix(leading, properties) {
		leading = strings.TrimSpace(strings.TrimPrefix(leading, properties))
	} else {
		leading = strings.TrimSpace(strings.TrimPrefix(leading, "<w:pPr/>"))
	}
	// A bookmark around a complete label remains opaque; never cross one
	// between unfinished label fragments below.
	if strings.TrimSpace(inlineLabelBookmarks.ReplaceAllString(leading, "")) != "" {
		return nil, 0
	}
	var fragments []inlineLabelFragment
	joined := ""
	last := indexes[0][0]
	labelEnd := 0
	for _, index := range indexes {
		if strings.TrimSpace(paragraph[last:index[0]]) != "" {
			return nil, 0
		}
		run := paragraph[index[0]:index[1]]
		matches := rolePlanRunTextPattern.FindAllStringSubmatch(run, -1)
		if len(matches) != 1 || !isPlainTextRun(strings.ReplaceAll(run, "<w:rPr/>", "")) || strings.Contains(run, "<w:rPrChange") {
			return nil, 0
		}
		text := html.UnescapeString(matches[0][1])
		fragments = append(fragments, inlineLabelFragment{index[0], index[1], text, matches[0][0]})
		joined += text
		trimmed := strings.TrimLeftFunc(joined, unicode.IsSpace)
		if len(trimmed) < len(prefix) {
			if !strings.HasPrefix(prefix, trimmed) {
				return nil, 0
			}
			last = index[1]
			continue
		}
		if !strings.HasPrefix(trimmed, prefix) {
			return nil, 0
		}
		labelEnd = len(joined) - len(trimmed) + len(prefix)
		break
	}
	return fragments, labelEnd
}
