package templateapply

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNumericOnlyHeadingUsesSourcePrefixFont(t *testing.T) {
	const sample = `<w:p><w:pPr><w:jc w:val="left"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>1.3.3</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="黑体" w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t> Nd:YAG标题</w:t></w:r></w:p>`
	templatePath := writeNumericHeadingFontDocx(t, sample)
	profile, err := templateprofile.Extract(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	if got := profile.Styles["heading_3"].FontASCII; got != "" {
		t.Errorf("Extract(mixed heading) base ASCII = %q, want unresolved", got)
	}
	for _, tc := range []struct {
		name, text, wantKey, wantFont string
	}{
		{"numeric prefix and Chinese title", "2.3.5 用户用例图", "heading_3_numeric_ascii", "Times New Roman"},
		{"Latin title keeps review", "2.3.5 Nd:YAG用户用例图", "heading_3", "Arial"},
		{"extra ASCII digit keeps review", "2.3.5 用户2用例图", "heading_3", "Arial"},
		{"ASCII punctuation keeps review", "2.3.5 用户(图)", "heading_3", "Arial"},
		{"native label absent from text", "用户用例图", "heading_3", "Arial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeNumericHeadingFontDocx(t, `<w:p w14:paraId="ABCDEF12"><w:r><w:rPr><w:rFonts w:ascii="Arial"/></w:rPr><w:t>`+tc.text+`</w:t></w:r></w:p>`)
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			roles := []roleclassify.Assignment{{NodeID: "p:ABCDEF12", Role: "heading_3", Text: tc.text, Index: 0, Confidence: 1, Trusted: true}}
			plan := BuildRoleFormatPlan(profile, roles)
			if len(plan) != 1 || plan[0].RuleKey != tc.wantKey {
				t.Errorf("BuildRoleFormatPlan(%q) = %+v, want key %q", tc.text, plan, tc.wantKey)
			}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
				t.Fatal(err)
			}
			actual, err := templateprofile.ResolveDocumentEffectiveStylesIncludingLabels(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, run := range actual[0].RunStyles {
				if !strings.EqualFold(run.Style.FontASCII, tc.wantFont) {
					t.Errorf("ApplyRoleFormatPlan(%q) font = %q, want %q", tc.text, run.Style.FontASCII, tc.wantFont)
				}
			}
			if tc.wantKey != "heading_3" {
				if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
					t.Errorf("ValidateRoleFormatPlan(%q) = %v, %v, want no issues", tc.text, issues, err)
				}
				if err := os.WriteFile(path, original, 0600); err != nil {
					t.Fatal(err)
				}
				issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles)
				found := false
				for _, issue := range issues {
					found = found || issue.Property == "font.ascii"
				}
				if err != nil || !found {
					t.Errorf("ValidateRoleFormatPlan(restored Arial for %q) = %v, %v, want numeric FontASCII issue", tc.text, issues, err)
				}
			}
		})
	}
}

func writeNumericHeadingFontDocx(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "heading.docx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	entries := map[string]string{
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `</w:body></w:document>`,
		"word/styles.xml":     `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`,
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
	}
	for name, text := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNumericHeadingRejectsNonASCIILatinTitle(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"heading_3":               {PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontASCII": {State: "unresolved", Source: "template_samples"}}},
		"heading_3_numeric_ascii": {FontASCII: "Times New Roman"},
	}}
	roles := []roleclassify.Assignment{{Role: "heading_3", Text: "2.3.5 é", Confidence: 1, Trusted: true}}
	plan := BuildRoleFormatPlan(profile, roles)
	if len(plan) != 1 || plan[0].RuleKey != "heading_3" {
		t.Errorf("BuildRoleFormatPlan(non-ASCII Latin title) = %+v, want original heading_3 review", plan)
	}
}
