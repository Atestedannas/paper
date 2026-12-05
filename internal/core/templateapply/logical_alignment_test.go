package templateapply

import "testing"

func TestPossibleRTLParagraph(t *testing.T) {
	for _, tc := range []struct {
		xml  string
		want bool
	}{
		{`<w:p/>`, false}, {`<w:bidi w:val="0"/>`, false}, {`<w:bidi w:val="false"></w:bidi>`, false},
		{`<w:bidi/>`, true}, {`<w:bidi w:val="1"/>`, true}, {`<w:bidi w:val="invalid"/>`, true},
	} {
		if got := possibleRTLParagraph(tc.xml); got != tc.want {
			t.Errorf("possibleRTLParagraph(%s)=%v, want %v", tc.xml, got, tc.want)
		}
	}
}
