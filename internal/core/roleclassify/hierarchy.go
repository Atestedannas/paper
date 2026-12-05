package roleclassify

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

var explicitHeadingNumber = regexp.MustCompile(`^([0-9]+(?:[.．][0-9]+){0,3})[ \t　]+(.+)$`)
var compactHeadingNumber = regexp.MustCompile(`^([0-9]+[.．][0-9]+(?:[.．][0-9]+){0,2})[ \t　]*([^\d\s].*)$`)
var chineseChapterHeading = regexp.MustCompile(`^第([一二三四五六七八九十百零〇两\d]+)章[ \t　]*(.*)$`)
var parenthesizedHeadingNumber = regexp.MustCompile(`^（([0-9]+)）[ \t　]*(.+)$`)

func headingNumber(node paperast.Node) []string {
	// Only an already recognized heading can supply numbering constraints.
	// Ordinary list items and numbers inside body sentences cannot create roles.
	if node.SemanticRole != "heading" {
		return nil
	}
	text := strings.TrimSpace(node.Text)
	if text == "" {
		return nil
	}

	// Try standard spaced Arabic numbering: 1.1 Title
	if m := explicitHeadingNumber.FindStringSubmatch(text); len(m) == 3 {
		if !isPlausibleHeadingTitle(m[2]) {
			return nil
		}
		return strings.Split(strings.ReplaceAll(m[1], "．", "."), ".")
	}

	// Try compact Arabic numbering: 1.1Title (no space, for level 2+)
	if m := compactHeadingNumber.FindStringSubmatch(text); len(m) == 3 {
		if !isPlausibleHeadingTitle(m[2]) {
			return nil
		}
		parts := strings.Split(strings.ReplaceAll(m[1], "．", "."), ".")
		if len(parts) >= 2 && len(parts) <= 4 {
			return parts
		}
	}

	// Try Chinese chapter heading: 第一章
	if m := chineseChapterHeading.FindStringSubmatch(text); len(m) == 3 {
		if !isPlausibleHeadingTitle(m[2]) {
			return nil
		}
		if num := chineseNumeralToInt(m[1]); num > 0 {
			return []string{strconv.Itoa(num)}
		}
	}

	// Parenthesized ordinals are local counters, not complete chapter paths.
	// Their parent is validated by the recognized logical level.

	return nil
}

// isPlausibleHeadingTitle filters out obvious false positives
func isPlausibleHeadingTitle(title string) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return false
	}
	// Reject titles containing sentence-ending punctuation
	if strings.ContainsAny(trimmed, "。！？；") {
		return false
	}
	// Reject titles that start with numbers or units (likely scientific expressions)
	first, _ := utf8.DecodeRuneInString(trimmed)
	if first >= '0' && first <= '9' {
		return false
	}
	if strings.ContainsRune("×+-=/％%°℃", first) {
		return false
	}
	// Reject very long titles (more likely body text)
	if utf8.RuneCountInString(trimmed) > 100 {
		return false
	}
	return true
}

// chineseNumeralToInt converts a Chinese numeral string to an integer.
// Returns 0 if the input is not a valid Chinese numeral.
func chineseNumeralToInt(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	// Try direct digit first
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	// Simple Chinese numeral mapping for 1-10
	numerals := map[rune]int{
		'一': 1, '二': 2, '三': 3, '四': 4, '五': 5,
		'六': 6, '七': 7, '八': 8, '九': 9, '十': 10,
		'零': 0, '〇': 0, '两': 2,
	}
	runes := []rune(s)
	if len(runes) == 1 {
		if n, ok := numerals[runes[0]]; ok {
			return n
		}
	}
	// Handle "十X" (11-19) and "X十" (X0) and "X十Y" (XY)
	if len(runes) == 2 && runes[1] == '十' {
		if n, ok := numerals[runes[0]]; ok && n > 0 && n < 10 {
			return n * 10
		}
	}
	if len(runes) == 2 && runes[0] == '十' {
		if n, ok := numerals[runes[1]]; ok && n > 0 && n < 10 {
			return 10 + n
		}
	}
	if len(runes) == 3 && runes[1] == '十' {
		if tens, ok := numerals[runes[0]]; ok && tens > 0 && tens < 10 {
			if ones, ok2 := numerals[runes[2]]; ok2 && ones > 0 && ones < 10 {
				return tens*10 + ones
			}
		}
	}
	// Unsupported numeral forms stay unresolved; never invent chapter 1.

	return 0
}

func matchingHeadingParent(parent, child paperast.Node) bool {
	p, c := headingNumber(parent), headingNumber(child)
	if len(p) == 0 || len(c) == 0 {
		return true
	}
	// Child should be exactly one level deeper than parent
	if len(c) != len(p)+1 {
		return false
	}
	// All parent number parts should match the child's prefix
	for i := range p {
		if p[i] != c[i] {
			return false
		}
	}
	return true
}
