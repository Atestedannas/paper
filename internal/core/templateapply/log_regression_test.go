package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestLoggedCaptionLengthIndentIsWrittenAndChecked(t *testing.T) {
	for _, want := range []string{"420", "0"} {
		t.Run(want, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:pPr><w:ind w:firstLine="480" w:firstLineChars="200"/></w:pPr><w:r><w:t>表1 测试</w:t></w:r></w:p>`)
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"table_caption": {FirstLineTwips: want, FontHint: "eastAsia"}}}
			roles := []roleclassify.Assignment{{NodeID: "P:ABC123", Role: "table_caption", Trusted: true}}
			issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles)
			if err != nil || len(issues) == 0 {
				t.Fatalf("before write: issues=%v err=%v, want mismatch", issues, err)
			}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
				t.Fatal(err)
			}
			xml := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(xml, `w:firstLine="`+want+`"`) || strings.Contains(xml, `w:firstLineChars=`) || !strings.Contains(xml, `w:hint="eastAsia"`) {
				t.Fatalf("incorrect written properties: %s", xml)
			}
			issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, roles)
			if err != nil || len(issues) != 0 {
				t.Fatalf("after write: issues=%v err=%v", issues, err)
			}
			if count, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 0 {
				t.Fatalf("second write=%d %v, want 0", count, err)
			}
		})
	}
}

func TestInlineAbstractSingleRunDoesNotStyleBodyAsTitle(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"abstract_en":      {FontSizeHalfPt: "32", Bold: true, BoldSet: true},
		"abstract_en_body": {FontSizeHalfPt: "24", Bold: false, BoldSet: true},
	}}
	input := `<w:p><w:r><w:t>Abstract: Body text.</w:t></w:r></w:p>`
	got, _ := splitEnglishAbstractLabel(input, profile, "abstract_en")
	if paragraphPlainText(got) != "Abstract: Body text." || strings.Count(got, "<w:r>") != 2 {
		t.Fatalf("inline split changed text or runs: %s", got)
	}
	runs := runPattern.FindAllString(got, -1)
	if !strings.Contains(runs[0], `w:val="32"`) || !strings.Contains(runs[1], `w:val="24"`) {
		t.Fatalf("label/body styles=%s", got)
	}
	if again, changed := splitEnglishAbstractLabel(got, profile, "abstract_en"); changed || again != got {
		t.Fatalf("inline formatting not idempotent: %s", again)
	}
}
