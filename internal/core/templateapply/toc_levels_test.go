package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCLevelsSurviveRepairAndVerification(t *testing.T) {
	for _, id := range []string{"TOC2", "82"} {
		t.Run(id, func(t *testing.T) { testTOCLevels(t, id) })
	}
}

func testTOCLevels(t *testing.T, secondLevelID string) {
	t.Helper()
	body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:r><w:t>Introduction</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC2"/></w:pPr><w:hyperlink w:anchor="section"><w:r><w:rPr><w:b/><w:sz w:val="40"/></w:rPr><w:t>Methods</w:t></w:r></w:hyperlink><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGEREF section</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC3"/></w:pPr><w:r><w:t>Unspecified third level</w:t></w:r></w:p>`
	body = strings.ReplaceAll(body, "TOC2", secondLevelID)
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"toc_entry":   {FontASCII: "Arial", FontSizeHalfPt: "28", Bold: true, BoldSet: true, FirstLineChars: "200"},
		"toc_entry_2": {FontASCII: "Times New Roman", FontSizeHalfPt: "22", Bold: false, BoldSet: true, FirstLineChars: "0"},
	}}
	for _, legacy := range []bool{false, true} {
		name := "role"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			path := writeCQRWSTDocx(t, body)
			pkg, openErr := ooxmlpkg.Open(path)
			if openErr != nil {
				t.Fatal(openErr)
			}
			pkg.Set("word/styles.xml", []byte(strings.ReplaceAll(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/></w:style><w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:rPr><w:b/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="TOC3"><w:name w:val="toc 3"/></w:style></w:styles>`, "TOC2", secondLevelID)))
			if writeErr := pkg.Write(path); writeErr != nil {
				t.Fatal(writeErr)
			}
			snapshot, extractErr := paperast.Extract(path)
			if extractErr != nil {
				t.Fatal(extractErr)
			}
			assignments := roleclassify.Freeze(snapshot.Nodes)
			plan := BuildRoleFormatPlan(profile, assignments)
			if plan[2].RuleKey != "toc_entry_2" || plan[3].Apply {
				t.Fatalf("TOC level plan = %#v", plan)
			}
			var err error
			if legacy {
				_, err = ApplyTemplateProfileTOCStyles(context.Background(), path, profile)
			} else {
				_, err = ApplyRoleFormatPlan(context.Background(), path, profile, assignments)
			}
			if err != nil {
				t.Fatal(err)
			}
			xml := readCQRWSTDocumentXML(t, path)
			assertParagraphHas(t, xml, "Introduction", []string{`w:ascii="Arial"`, `w:sz w:val="28"`, `w:firstLineChars="200"`})
			assertParagraphHas(t, xml, "Methods", []string{`w:ascii="Times New Roman"`, `w:sz w:val="22"`, `w:b w:val="false"`, `w:firstLineChars="0"`})
			for _, token := range []string{`<w:hyperlink w:anchor="section">`, `<w:instrText>PAGEREF section</w:instrText>`, `<w:fldChar w:fldCharType="begin"/>`, `<w:fldChar w:fldCharType="end"/>`} {
				if !strings.Contains(xml, token) {
					t.Errorf("saved TOC lost %s", token)
				}
			}
			originalThird := `<w:p><w:pPr><w:pStyle w:val="TOC3"/></w:pPr><w:r><w:t>Unspecified third level</w:t></w:r></w:p>`
			if !strings.Contains(xml, originalThird) {
				t.Error("missing level rule must preserve original paragraph")
			}
			issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
			if err != nil || len(issues) != 0 {
				t.Fatalf("saved TOC validation = %v, %v", issues, err)
			}
			profile.Styles["toc_entry_2"] = templateprofile.StyleRule{FontSizeHalfPt: "23"}
			issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
			if err != nil || len(issues) == 0 {
				t.Fatalf("changed level-two template must fail validation = %v, %v", issues, err)
			}
			profile.Styles["toc_entry_2"] = templateprofile.StyleRule{FontASCII: "Times New Roman", FontSizeHalfPt: "22", BoldSet: true, FirstLineChars: "0"}
		})
	}
}

func TestConflictingTOCIdentityPreservesParagraph(t *testing.T) {
	body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:r><w:t>Methods......5</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Set("word/styles.xml", []byte(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 2"/></w:style></w:styles>`))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Nodes[1].SemanticRole != "unknown" {
		t.Fatalf("conflicting TOC identity role=%s, want unknown", snapshot.Nodes[1].SemanticRole)
	}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": {FontSizeHalfPt: "32"}, "toc_entry_2": {FontSizeHalfPt: "24"}}}
	assignments := roleclassify.Freeze(snapshot.Nodes)
	if plan := BuildRoleFormatPlan(profile, assignments); plan[1].Apply {
		t.Fatalf("conflicting identity must not execute: %#v", plan[1])
	}
	before := readCQRWSTDocumentXML(t, path)
	count, err := ApplyTemplateProfileTOCStyles(context.Background(), path, profile)
	if err != nil || count != 0 {
		t.Fatalf("conflicting identity repair=%d,%v want 0,nil", count, err)
	}
	if after := readCQRWSTDocumentXML(t, path); after != before {
		t.Error("conflicting identity changed original XML")
	}
}
