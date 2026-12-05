package templateapply

import (
	"context"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"strings"
	"testing"
)

func TestNativeIndentRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		rule templateprofile.StyleRule
		want []string
	}{
		{"twips", templateprofile.StyleRule{LeftTwips: "720", RightTwips: "-120", HangingTwips: "360"}, []string{`w:left="720"`, `w:right="-120"`, `w:hanging="360"`}},
		{"chars and zero", templateprofile.StyleRule{LeftChars: "200", RightChars: "0", HangingChars: "100"}, []string{`w:leftChars="200"`, `w:rightChars="0"`, `w:hangingChars="100"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="AB12"><w:pPr><w:ind w:leftChars="300" w:rightChars="100" w:firstLine="480" w:firstLineChars="200" w:hangingChars="400"/></w:pPr><w:r><w:t>Methods unchanged</w:t></w:r></w:p>`)
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry_2": tc.rule}}
			assignments := []roleclassify.Assignment{{NodeID: "p:AB12", Role: "toc_entry", LogicalLevel: 2, Trusted: true, Text: "Methods unchanged"}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
				t.Fatal(err)
			}
			xml := readCQRWSTDocumentXML(t, path)
			for _, want := range tc.want {
				if !strings.Contains(xml, want) {
					t.Errorf("saved indent missing %s: %s", want, xml)
				}
			}
			if strings.Contains(xml, "w:firstLine=") || strings.Contains(xml, "w:firstLineChars=") {
				t.Error("hanging repair retained conflicting direct first-line indent")
			}
			issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
			if err != nil || len(issues) > 0 {
				t.Fatalf("indent validation=%v,%v", issues, err)
			}
			pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments)
			if err != nil || pending != 0 {
				t.Fatalf("second indent pass=%d,%v want 0,nil", pending, err)
			}
		})
	}
}
