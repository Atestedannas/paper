package paperast

import (
	"encoding/xml"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FieldTextSpan preserves the original instruction text ranges for narrow edits.
type FieldTextSpan struct {
	Start, End int
	Text       string
}

// TCEntry is one complete, non-nested source TC field, not visible heading text.
type TCEntry struct {
	Instruction string          `json:"instruction"`
	Label       string          `json:"label"`
	Identifier  string          `json:"identifier,omitempty"`
	Level       int             `json:"level"`
	NoPage      bool            `json:"no_page,omitempty"`
	Bookmarks   []string        `json:"bookmarks,omitempty"`
	LabelStart  int             `json:"-"`
	Spans       []FieldTextSpan `json:"-"`
}

type fieldToken struct {
	value      string
	start, end int
	quoted     bool
}

func validTCIdentifier(value string) bool {
	return len(value) == 1 && (value[0] >= 'A' && value[0] <= 'Z' || value[0] >= 'a' && value[0] <= 'z')
}

func fieldTokens(code string) ([]fieldToken, bool) {
	var tokens []fieldToken
	for i := 0; i < len(code); {
		r, size := utf8.DecodeRuneInString(code[i:])
		if unicode.IsSpace(r) {
			i += size
			continue
		}
		token := fieldToken{start: i}
		var value strings.Builder
		if code[i] == '"' {
			token.quoted = true
			i++
			token.start = i
			closed := false
			for i < len(code) {
				if code[i] == '"' {
					closed = true
					token.end = i
					i++
					break
				}
				if code[i] == '\\' && i+1 < len(code) && (code[i+1] == '"' || code[i+1] == '\\') {
					i++
					value.WriteByte(code[i])
					i++
					continue
				}
				r, size = utf8.DecodeRuneInString(code[i:])
				value.WriteRune(r)
				i += size
			}
			if !closed {
				return nil, false
			}
			if i < len(code) {
				r, _ := utf8.DecodeRuneInString(code[i:])
				if !unicode.IsSpace(r) {
					return nil, false
				}
			}
		} else {
			for i < len(code) {
				r, size = utf8.DecodeRuneInString(code[i:])
				if unicode.IsSpace(r) {
					break
				}
				value.WriteRune(r)
				i += size
			}
			token.end = i
		}
		token.value = value.String()
		tokens = append(tokens, token)
	}
	return tokens, true
}

func parseTCInstruction(code string) (TCEntry, bool) {
	tokens, ok := fieldTokens(code)
	if !ok || len(tokens) < 2 || tokens[0].quoted || !strings.EqualFold(tokens[0].value, "TC") || !tokens[1].quoted {
		return TCEntry{}, false
	}
	entry := TCEntry{Instruction: code, Label: tokens[1].value, LabelStart: tokens[1].start, Level: 1}
	seen := map[string]bool{}
	for i := 2; i < len(tokens); i++ {
		flag := strings.ToLower(tokens[i].value)
		if tokens[i].quoted {
			return TCEntry{}, false
		}
		if seen[flag] {
			return TCEntry{}, false
		}
		seen[flag] = true
		switch flag {
		case `\f`, `\l`:
			i++
			if i >= len(tokens) {
				return TCEntry{}, false
			}
			if flag == `\f` {
				entry.Identifier = tokens[i].value
				if !validTCIdentifier(entry.Identifier) {
					return TCEntry{}, false
				}
			} else {
				n, err := strconv.Atoi(tokens[i].value)
				if err != nil || n < 1 || n > 9 {
					return TCEntry{}, false
				}
				entry.Level = n
			}
		case `\n`:
			entry.NoPage = true
		default:
			return TCEntry{}, false
		}
	}
	return entry, true
}

func tocTCIdentifier(code string) string {
	tokens, ok := fieldTokens(code)
	if !ok || len(tokens) == 0 || tokens[0].quoted || !strings.EqualFold(tokens[0].value, "TOC") {
		return ""
	}
	identifier := ""
	seen := false
	for i, token := range tokens {
		if !token.quoted && strings.EqualFold(token.value, `\f`) {
			if seen {
				return ""
			}
			seen = true
			if i+1 >= len(tokens) || !tokens[i+1].quoted && strings.HasPrefix(tokens[i+1].value, `\`) {
				// A bare TOC \f collects all TC identifiers. Keep it distinct from
				// an absent or unsupported selector, which remains empty.
				identifier = "*"
				continue
			}
			if !validTCIdentifier(tokens[i+1].value) {
				return ""
			}
			identifier = tokens[i+1].value
		}
	}
	return identifier
}

var tcUnsupportedContext = regexp.MustCompile(`<w:(?:del|ins|moveFrom|moveTo|txbxContent|fldSimple|rPrChange|pPrChange)\b`)

// ParseTCEntries assembles split instructions and records bookmarks overlapping
// the field. Unclosed, conditional/nested and revision-scoped fields are excluded.
func ParseTCEntries(raw string) []TCEntry {
	if !strings.Contains(raw, "<w:instrText") || tcUnsupportedContext.MatchString(raw) {
		return nil
	}
	prefix := `<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`
	d := xml.NewDecoder(strings.NewReader(prefix + raw + "</root>"))
	type field struct {
		code                     strings.Builder
		spans                    []FieldTextSpan
		bookmarks                map[string]bool
		result, nested, embedded bool
	}
	var stack []*field
	active := map[string]string{}
	entries := []TCEntry{}
	var instruction *field
	spanStart := 0
	var text strings.Builder
	attribute := func(attrs []xml.Attr, name string) string {
		for _, a := range attrs {
			if a.Name.Local == name {
				return a.Value
			}
		}
		return ""
	}
	for {
		offset := int(d.InputOffset()) - len(prefix)
		token, err := d.Token()
		if err == io.EOF {
			return entries
		}
		if err != nil {
			return nil
		}
		switch v := token.(type) {
		case xml.StartElement:
			if instruction != nil {
				return nil
			}
			if v.Name.Space != "w" && v.Name.Space != "http://schemas.openxmlformats.org/wordprocessingml/2006/main" {
				continue
			}
			switch v.Name.Local {
			case "bookmarkStart":
				id, name := attribute(v.Attr, "id"), attribute(v.Attr, "name")
				if id == "" || name == "" {
					return nil
				}
				if _, exists := active[id]; exists {
					return nil
				}
				active[id] = name
				for _, f := range stack {
					if !f.result {
						f.bookmarks[name] = true
					}
				}
			case "bookmarkEnd":
				delete(active, attribute(v.Attr, "id"))
			case "fldChar":
				switch attribute(v.Attr, "fldCharType") {
				case "begin":
					f := &field{bookmarks: map[string]bool{}, embedded: len(stack) > 0}
					for _, name := range active {
						f.bookmarks[name] = true
					}
					if len(stack) > 0 && !stack[len(stack)-1].result {
						stack[len(stack)-1].nested = true
					}
					stack = append(stack, f)
				case "separate":
					if len(stack) > 0 {
						stack[len(stack)-1].result = true
					}
				case "end":
					if len(stack) == 0 {
						continue
					}
					f := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					if entry, ok := parseTCInstruction(f.code.String()); ok && !f.nested && !f.embedded {
						entry.Spans = f.spans
						for name := range f.bookmarks {
							entry.Bookmarks = append(entry.Bookmarks, name)
						}
						sort.Strings(entry.Bookmarks)
						entries = append(entries, entry)
					}
				}
			case "instrText":
				if len(stack) > 0 && !stack[len(stack)-1].result {
					instruction = stack[len(stack)-1]
					spanStart = int(d.InputOffset()) - len(prefix)
					text.Reset()
				}
			}
		case xml.CharData:
			if instruction != nil {
				text.Write([]byte(v))
			}
		case xml.EndElement:
			if v.Name.Local == "instrText" && instruction != nil {
				instruction.code.WriteString(text.String())
				instruction.spans = append(instruction.spans, FieldTextSpan{Start: spanStart, End: offset, Text: text.String()})
				instruction = nil
			}
		}
	}
}
