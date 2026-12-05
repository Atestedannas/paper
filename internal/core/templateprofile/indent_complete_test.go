package templateprofile

import "testing"

func TestIndentDeclarationEvidence(t *testing.T) {
	s, ok := declaredFormatting(`<w:p><w:pPr><w:ind w:left="0720" w:right="-120" w:hangingChars="100"/></w:pPr></w:p>`, "direct")
	if !ok || s.LeftTwips != "720" || s.RightTwips != "-120" || s.HangingChars != "100" {
		t.Fatalf("native indent parse=%+v", s)
	}
	invalid, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:left="bad" w:hanging="-1"/></w:pPr></w:p>`, "direct")
	if invalid.PropertyEvidence["LeftTwips"].State != "unresolved" || invalid.PropertyEvidence["HangingTwips"].State != "unresolved" {
		t.Fatal("invalid indent must remain unresolved")
	}
	a := StyleRule{LeftTwips: "720", FontSizeHalfPt: "24"}
	b := StyleRule{LeftTwips: "1440", FontSizeHalfPt: "24"}
	rule, blocked := ExecutableStyle(aggregateStyleRules("toc_entry_2", []StyleRule{a, b}))
	if rule.LeftTwips != "" || rule.FontSizeHalfPt != "24" || len(blocked) == 0 {
		t.Fatalf("partial conflict rule=%+v blocked=%v", rule, blocked)
	}
}
