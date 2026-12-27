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

func TestInlineAbstractLabelVariantsAlignedWithTemplate(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"abstract_en":      {FontSizeHalfPt: "32", Bold: true, BoldSet: true, Alignment: "center"},
		"abstract_en_body": {FontSizeHalfPt: "24", Bold: false, BoldSet: true, Alignment: "both"},
	}}
	cases := []struct {
		name      string
		text      string
		wantSplit bool
		wantLabel string
	}{
		{"halfwidth_colon", "Abstract: Body text.", true, "Abstract:"},
		{"fullwidth_colon", "Abstract：Body text.", true, "Abstract："},
		{"space_before_colon", "Abstract : Body text.", true, "Abstract :"},
		{"upper_colon", "ABSTRACT: With the rapid development.", true, "ABSTRACT:"},
		{"upper_single_space", "ABSTRACT With the rapid development.", true, "ABSTRACT"},
		{"upper_multi_space", "ABSTRACT  With the rapid development.", true, "ABSTRACT"},
		{"title_multi_space", "Abstract  With the rapid development.", true, "Abstract"},
		{"title_tab", "Abstract\tWith the rapid development.", true, "Abstract"},
		{"leading_spaces_fullwidth", "  Abstract：Leading spaces body.", true, "Abstract："},
		{"standalone_title", "Abstract", false, ""},
		{"standalone_upper", "ABSTRACT", false, ""},
		{"standalone_colon", "Abstract:", false, ""},
		{"plain_sentence_excluded", "Abstract classes in Java are useful.", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLabel, _, gotOK := matchEnglishAbstractInlineLabel(tc.text)
			if gotOK != tc.wantSplit || gotLabel != tc.wantLabel {
				t.Fatalf("matchEnglishAbstractInlineLabel(%q) = (%q, %v), want (%q, %v)", tc.text, gotLabel, gotOK, tc.wantLabel, tc.wantSplit)
			}
			input := `<w:p><w:r><w:t xml:space="preserve">` + tc.text + `</w:t></w:r></w:p>`
			got, changed := splitEnglishAbstractLabel(input, profile, "abstract_en")
			if !tc.wantSplit {
				if changed || got != input {
					t.Fatalf("expected unchanged paragraph for %q, got %s", tc.text, got)
				}
				return
			}
			if !changed {
				t.Fatalf("expected split change for %q, got %s", tc.text, got)
			}
			if extractParagraphText(got) != tc.text {
				t.Fatalf("text mutated for %q: got %q", tc.text, extractParagraphText(got))
			}
			runs := runPattern.FindAllString(got, -1)
			if len(runs) != 2 {
				t.Fatalf("expected 2 runs for %q, got %d: %s", tc.text, len(runs), got)
			}
			if !strings.Contains(runs[0], `w:val="32"`) || !strings.Contains(runs[1], `w:val="24"`) {
				t.Fatalf("wrong label/body sizes for %q: %s", tc.text, got)
			}
			if strings.TrimLeftFunc(extractParagraphText(runs[0]), func(r rune) bool { return r == ' ' || r == '\t' }) != tc.wantLabel {
				t.Fatalf("label run text mismatch for %q: %s", tc.text, runs[0])
			}
			if again, secondChanged := splitEnglishAbstractLabel(got, profile, "abstract_en"); secondChanged || again != got {
				t.Fatalf("split not idempotent for %q: %s", tc.text, again)
			}
			if roleKey := RoleStyleKey("abstract_en", tc.text); roleKey != "abstract_en_body" {
				t.Fatalf("RoleStyleKey(%q) = %q, want abstract_en_body", tc.text, roleKey)
			}
		})
	}
}
