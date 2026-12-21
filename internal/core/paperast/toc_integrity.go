package paperast

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// TOCIntegrityIssue identifies a broken link or stale title in a linked TOC.
// It does not claim to verify printed page numbers or unlinked manual entries.
type TOCIntegrityIssue struct {
	NodeID  string `json:"node_id"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

var tocTitleNumber = regexp.MustCompile(`^(?:\d+(?:[.．]\d+)*[.．、]?\s+|第[一二三四五六七八九十百千万\d]+章\s*)`)
var tocBilingualTitle = regexp.MustCompile(`^(.+)[（(]([^（）()]+)[）)]$`)
var tocCachedNumericPrefix = regexp.MustCompile(`^[0-9]+(?:[.,．][0-9]+)*[.．、]?\s+`)
var tocDecimalLabel = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)

// ValidateLinkedTOC checks the final document, independently of template rules.
// Separate TOC fields or titles delimit independent lists, including bilingual lists.
func ValidateLinkedTOC(nodes []Node) []TOCIntegrityIssue {
	targets := map[string][]Node{}
	for _, node := range nodes {
		if node.SourcePart != "" && node.SourcePart != "word/document.xml" {
			continue
		}
		if node.NodeType != "" && node.NodeType != "paragraph" {
			continue
		}
		for _, name := range node.BookmarkNames {
			targets[name] = append(targets[name], node)
		}
	}
	var issues []TOCIntegrityIssue
	seen := map[string]string{}
	type tcLabelHost struct{ cache, target Node }
	labelsInField := map[string]tcLabelHost{}
	currentField := 0
	targetNumbers := map[string]string{}
	inTOC := false
	for _, node := range nodes {
		if node.SourcePart != "" && node.SourcePart != "word/document.xml" {
			continue
		}
		if node.SectionID != "toc" {
			inTOC = false
			continue
		}
		if !inTOC || node.SemanticRole == "toc_title" {
			seen = map[string]string{}
			labelsInField = map[string]tcLabelHost{}
		}
		inTOC = true
		if node.SemanticRole != "toc_entry" || len(node.HyperlinkAnchors) == 0 {
			continue
		}
		add := func(kind, message string) {
			issues = append(issues, TOCIntegrityIssue{NodeID: node.NodeID, Kind: kind, Message: message})
		}
		if len(node.HyperlinkAnchors) != 1 {
			add("toc_target_ambiguous", "TOC entry contains multiple internal link targets")
			continue
		}
		if node.TOCFieldID != 0 && node.TOCFieldID != currentField {
			currentField = node.TOCFieldID
			seen = map[string]string{}
			labelsInField = map[string]tcLabelHost{}
		}
		anchor := node.HyperlinkAnchors[0]
		if previous, ok := seen[anchor]; ok {
			add("toc_duplicate_target", fmt.Sprintf("TOC target %q repeats within one list; previous node=%s", anchor, previous))
		} else {
			seen[anchor] = node.NodeID
		}
		matches := targets[anchor]
		if len(matches) != 1 {
			add("toc_target_missing_or_ambiguous", fmt.Sprintf("TOC target %q has %d bookmark hosts; expected 1", anchor, len(matches)))
			continue
		}
		target := matches[0]
		tcField, _, tcCount := matchingTCScope(node, target)
		if tcCount > 1 {
			add("toc_tc_source_ambiguous", fmt.Sprintf("TOC entry matches %d source TC fields at bookmark %q; labels cannot establish a unique source", tcCount, anchor))
			continue
		}
		if tcCount == 1 && tcLabelText(tcField.Label) != tcLabelText(node.TOCLinkText) {
			add("toc_tc_source_label_mismatch", fmt.Sprintf("source TC label %q differs from cached TOC label %q at bookmark %q", tcField.Label, node.TOCLinkText, anchor))
			continue
		}
		tcMatched := tcCount == 1
		tcExact := tcMatched && strings.Join(strings.Fields(tcField.Label), " ") == strings.Join(strings.Fields(node.TOCLinkText), " ")
		if tcExact && target.SectionID == "body" && tocCachedNumericPrefix.MatchString(node.TOCLinkText) {
			key := strings.ToLower(strings.Join(strings.Fields(node.TOCLinkText), " "))
			if previous, exists := labelsInField[key]; exists && previous.target.NodeID != target.NodeID {
				trusted := func(n Node) bool {
					return n.SemanticRole == "heading" && n.Confidence >= .9 && n.Numbering != nil && n.Numbering.State == "resolved"
				}
				if trusted(previous.target) != trusted(target) {
					add("toc_duplicate_tc_heading_label", fmt.Sprintf("TC entries %s and %s repeat a numbered label on different hosts; one is a native heading and one is a manual TC marker", previous.cache.NodeID, node.NodeID))
				}
			} else {
				labelsInField[key] = tcLabelHost{cache: node, target: target}
			}
		}
		nativeNumberKnown := false
		if target.Numbering != nil && target.Numbering.State == "resolved" {
			expected := strings.TrimRight(strings.ReplaceAll(target.Numbering.Value, "．", "."), ".、")
			actual := strings.TrimRight(strings.TrimSpace(tocCachedNumericPrefix.FindString(strings.TrimSpace(node.TOCLinkText))), ".．、")
			actual = strings.ReplaceAll(actual, "．", ".")
			if tocDecimalLabel.MatchString(expected) && actual != "" {
				nativeNumberKnown = true
				if actual != expected {
					add("toc_number_target_mismatch", fmt.Sprintf("TOC number %q differs from source numbering %q at %s (numId=%d level=%d)", actual, expected, target.NodeID, target.Numbering.NumID, target.Numbering.Level))
				}
				if tcMatched && target.SemanticRole == "heading" && tcField.Level == target.LogicalLevel {
					sourceNumber := strings.TrimRight(strings.TrimSpace(tocCachedNumericPrefix.FindString(tcField.Label)), ".．、")
					sourceNumber = strings.ReplaceAll(sourceNumber, "．", ".")
					if sourceNumber != "" && sourceNumber != expected {
						add("toc_tc_number_source_mismatch", fmt.Sprintf("source TC number %q differs from native heading %q at %s; rebuilding this TOC would restore stale numbering", sourceNumber, expected, target.NodeID))
					}
				}
			}
		}
		number := strings.TrimSpace(tocTitleNumber.FindString(strings.TrimSpace(node.TOCLinkText)))
		if !nativeNumberKnown && number != "" && number[0] >= '0' && number[0] <= '9' && target.NodeID != "" {
			number = strings.TrimRight(number, ".．、")
			if previous, ok := targetNumbers[target.NodeID]; ok && previous != number {
				add("toc_number_conflict", fmt.Sprintf("TOC entries for the same bookmark host %s use conflicting numbers %q and %q", target.NodeID, previous, number))
			} else {
				targetNumbers[target.NodeID] = number
			}
		}
		if target.SectionID == "toc" {
			// A table of contents can deliberately include its own title.
			if target.SemanticRole != "toc_title" {
				add("toc_target_inside_cache", "TOC entry points into another cached entry")
				continue
			}
		}
		linkTitle := strings.Join(strings.Fields(node.TOCLinkText), " ")
		targetTitle := strings.Join(strings.Fields(target.Text), " ")
		if linkTitle == "" || targetTitle == "" {
			continue
		}
		if matchingTOCTitle(linkTitle, targetTitle) {
			continue
		}
		if tcExact {
			continue
		}
		kind := "toc_title_target_mismatch"
		if hasHan(linkTitle) != hasHan(targetTitle) && target.SemanticRole != "body_paragraph" {
			kind = "toc_title_translation_unverified"
		}
		add(kind, fmt.Sprintf("TOC title %q could not be matched to bookmark %q title %q", linkTitle, anchor, targetTitle))
	}
	return issues
}

func hasHan(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

func matchingTOCTitle(link, target string) bool {
	variants := []string{target}
	// Only an explicitly bilingual label supplies an alternate title. Ordinary
	// parenthetical qualifiers (e.g. Methods (Part I)) remain significant.
	if parts := tocBilingualTitle.FindStringSubmatch(target); len(parts) == 3 && hasHan(parts[1]) != hasHan(parts[2]) && strings.ContainsFunc(parts[1], unicode.IsLetter) && strings.ContainsFunc(parts[2], unicode.IsLetter) {
		variants = append(variants, strings.TrimSpace(parts[1]), tocTitleNumber.FindString(parts[1])+strings.TrimSpace(parts[2]))
	}
	for _, title := range variants {
		if link == title {
			return true
		}
		if c1, c2 := compactChineseTwoCharTitle(link), compactChineseTwoCharTitle(title); c1 != "" && c1 == c2 {
			return true
		}
		// Automatic numbering is absent from ordinary w:t on the heading.
		// Only allow a prefix on one side; differing explicit numbers are stale.
		linkNumber, targetNumber := tocTitleNumber.FindString(link), tocTitleNumber.FindString(title)
		linkRest, targetRest := strings.TrimPrefix(link, linkNumber), strings.TrimPrefix(title, targetNumber)
		if (linkNumber == "") != (targetNumber == "") {
			if linkRest == targetRest {
				return true
			}
			if c1, c2 := compactChineseTwoCharTitle(linkRest), compactChineseTwoCharTitle(targetRest); c1 != "" && c1 == c2 {
				return true
			}
		} else if strings.TrimSpace(linkNumber) == strings.TrimSpace(targetNumber) {
			if c1, c2 := compactChineseTwoCharTitle(linkRest), compactChineseTwoCharTitle(targetRest); c1 != "" && c1 == c2 {
				return true
			}
		}
	}
	return false
}

// compactChineseTwoCharTitle 仅针对标准双字中文标题（去空白后恰好为 2 个汉字且无任何标点或附加字符）
// 归一化模板“两字间加空格”的排版空格差异（如“摘要”↔“摘 要”、“目录”↔“目 录”、“致谢”↔“致 谢”），
// 绝不放宽任意多字标题、标点或编号差异。
func compactChineseTwoCharTitle(s string) string {
	var runes []rune
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if !unicode.Is(unicode.Han, r) {
			return ""
		}
		runes = append(runes, r)
		if len(runes) > 2 {
			return ""
		}
	}
	if len(runes) == 2 {
		return string(runes)
	}
	return ""
}
