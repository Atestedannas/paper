package ooxmlpatch

import (
	"strings"
	"testing"
)

func TestExplicitZeroFirstLineClearsBothUnits(t *testing.T) {
	p := `<w:p><w:pPr><w:ind w:firstLine="480" w:firstLineChars="200"/></w:pPr><w:r><w:t>88</w:t></w:r></w:p>`
	got, _ := ApplyParagraphProperties(p, ParagraphPropertiesSpec{FirstLineCharsSet: true})
	if !strings.Contains(got, `w:firstLine="0"`) || !strings.Contains(got, `w:firstLineChars="0"`) {
		t.Fatalf("zero indent left stale unit: %s", got)
	}
}
