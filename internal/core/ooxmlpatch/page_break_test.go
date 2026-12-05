package ooxmlpatch

import "testing"

func TestParagraphPageBreakBeforeOnOff(t *testing.T) {
	for _, tc := range []struct {
		xml  string
		want bool
	}{
		{`<w:p><w:pPr><w:pageBreakBefore/></w:pPr></w:p>`, true},
		{`<w:p><w:pPr><w:pageBreakBefore w:val="false"/></w:pPr></w:p>`, false},
		{`<w:p><w:pPr><w:pageBreakBefore w:val="0"/></w:pPr></w:p>`, false},
		{`<w:p><w:pPr><w:pageBreakBefore w:val="off"></w:pageBreakBefore></w:pPr></w:p>`, false},
		{`<w:p><w:pPr><w:pageBreakBefore w:val="1"/></w:pPr></w:p>`, true},
		{`<w:p><w:pPr><w:pPrChange><w:pPr><w:pageBreakBefore/></w:pPr></w:pPrChange></w:pPr></w:p>`, false},
	} {
		if got := ParagraphPageBreakBefore(tc.xml); got != tc.want {
			t.Errorf("ParagraphPageBreakBefore(%s) = %t, want %t", tc.xml, got, tc.want)
		}
	}
}
