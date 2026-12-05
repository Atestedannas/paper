package paperast

import (
	"html"
	"strings"
	"testing"
)

func TestTCFieldsJoinSplitInstructionsAndTrackOverlappingBookmark(t *testing.T) {
	raw := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TC "</w:instrText></w:r><w:bookmarkStart w:id="5" w:name="english"/><w:r><w:instrText>1.</w:instrText></w:r><w:r><w:instrText>5 Conclusion</w:instrText></w:r><w:bookmarkEnd w:id="5"/><w:r><w:instrText>" \f C \l "2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	got := ParseTCEntries(raw)
	if len(got) != 1 || got[0].Label != "1.5 Conclusion" || got[0].Identifier != "C" || got[0].Level != 2 || len(got[0].Bookmarks) != 1 || got[0].Bookmarks[0] != "english" {
		t.Fatalf("ParseTCEntries=%+v, want complete split level2 alias at english bookmark", got)
	}
	var joined strings.Builder
	for _, span := range got[0].Spans {
		if html.UnescapeString(raw[span.Start:span.End]) != span.Text {
			t.Errorf("span %+v does not identify its original instruction text", span)
		}
		joined.WriteString(span.Text)
	}
	if joined.String() != got[0].Instruction {
		t.Errorf("joined spans=%q, want %q", joined.String(), got[0].Instruction)
	}
}

func TestTCInstructionGrammarDoesNotGuessMalformedOrUnknownSwitches(t *testing.T) {
	for _, code := range []string{`TC "Missing close`, `TC Unquoted \f C`, `TC "Title" \l 0`, `TC "Title" \l 10`, `TC "Title" \f C \f D`, `TC "Title" \unknown 3`, `TC "Title" "\f" C`, `"TC" "Title" \f C`} {
		if got, ok := parseTCInstruction(code); ok {
			t.Errorf("parseTCInstruction(%q)=%+v, want unsupported", code, got)
		}
	}
	got, ok := parseTCInstruction(` TC "A \"quoted\" title" \F C \L "2" \n `)
	if !ok || got.Label != `A "quoted" title` || got.Level != 2 || !got.NoPage {
		t.Errorf("parseTCInstruction(escaped)=%+v, %v, want valid quoted label with no page", got, ok)
	}
}

func TestTCFieldsRejectUnclosedNestedAndRevisionContexts(t *testing.T) {
	field := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TC "Title" \f C </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	for _, raw := range []string{
		`<w:p>` + strings.Replace(field, `<w:r><w:fldChar w:fldCharType="end"/></w:r>`, "", 1) + `</w:p>`,
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> IF 1 </w:instrText></w:r>` + field + `<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`,
		`<w:p><w:ins>` + field + `</w:ins></w:p>`,
		`<w:p><w:txbxContent>` + field + `</w:txbxContent></w:p>`,
	} {
		if got := ParseTCEntries(raw); len(got) != 0 {
			t.Errorf("ParseTCEntries(unsafe)=%+v, want no authority", got)
		}
	}
}

func TestTOCTCIdentifierDistinguishesAllFieldsFromNoTCSelector(t *testing.T) {
	for _, tc := range []struct {
		code, want string
	}{
		{code: `TOC \f`, want: "*"},
		{code: `TOC \f \h`, want: "*"},
		{code: `TOC \f \o "1-3"`, want: "*"},
		{code: `TOC \f C \h`, want: "C"},
		{code: `TOC \f "C"`, want: "C"},
		{code: `TOC \o "1-3" \h`, want: ""},
		{code: `TOC \f C \f D`, want: ""},
		{code: `TOC \f \f C`, want: ""},
		{code: `TOC \f ""`, want: ""},
		{code: `TOC \f Invalid`, want: ""},
	} {
		if got := tocTCIdentifier(tc.code); got != tc.want {
			t.Errorf("tocTCIdentifier(%q)=%q, want %q", tc.code, got, tc.want)
		}
	}
}
