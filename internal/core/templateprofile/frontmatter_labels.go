package templateprofile

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Front matter labels can be split into runs or contain nonbreaking spaces.
// Return the original byte boundary so formatting still comes from its run.
func frontmatterLabelPrefix(text string) (role string, end int) {
	for _, label := range []struct{ text, role string }{
		{"中文摘要", "abstract_cn"}, {"摘要", "abstract_cn"},
		{"关键词", "keywords_cn"}, {"关键字", "keywords_cn"},
		{"abstract", "abstract_en"}, {"keywords", "keywords_en"},
	} {
		wanted, matched := []rune(label.text), 0
		for pos, ch := range text {
			if unicode.IsSpace(ch) {
				continue
			}
			if unicode.ToLower(ch) != wanted[matched] {
				break
			}
			matched++
			if matched == len(wanted) {
				end := pos + utf8.RuneLen(ch)
				if end < len(text) {
					next, _ := utf8.DecodeRuneInString(text[end:])
					if unicode.IsLetter(next) || unicode.IsDigit(next) {
						break
					}
				}
				return label.role, end
			}
		}
	}
	return "", 0
}

func frontmatterContentOffset(text, role string) int {
	want := strings.TrimSuffix(role, "_body")
	if role == "abstract_body" {
		want = "abstract_cn"
	}
	got, offset := frontmatterLabelPrefix(text)
	if got == "" || got != want {
		return -1
	}
	trimSpace := func() { offset = len(text) - len(strings.TrimLeftFunc(text[offset:], unicode.IsSpace)) }
	trimSpace()
	if offset < len(text) && strings.ContainsRune("（(", []rune(text[offset:])[0]) {
		// A note between the label and its separator describes the label's
		// formatting; it is never an abstract/keyword content sample.
		depth, closed := 0, false
		for pos, ch := range text[offset:] {
			switch ch {
			case '（', '(':
				depth++
			case '）', ')':
				depth--
				if depth == 0 {
					offset += pos + utf8.RuneLen(ch)
					closed = true
				}
			}
			if closed {
				break
			}
		}
		if !closed {
			return -1
		}
	}
	offset = len(text) - len(strings.TrimLeftFunc(text[offset:], func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune("：:；;，,。", ch)
	}))
	if offset == len(text) {
		return -1
	}
	return offset
}
