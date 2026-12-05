package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestExtractAndApplySectionSpacingDoesNotCopyProtectedHostsAsBlankLines(t *testing.T) {
	const sectionHost = `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`
	const noteHost = `<w:p><w:r><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:r><w:t>三号黑体居中</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>`
	const actualBody = `<w:p w14:paraId="BBB222"><w:r><w:t>论文内容保持不变。</w:t></w:r></w:p>`
	const title = `<w:p w14:paraId="AAA111"><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="28"/></w:rPr><w:t>参考文献</w:t></w:r></w:p>`
	const blank = `<w:p><w:r><w:t></w:t></w:r></w:p>`
	for _, tc := range []struct {
		name, templateHost, studentHost string
		blanks                          int
	}{
		{"section host", sectionHost, sectionHost, 0},
		{"picture instruction host", noteHost, "", 0},
		{"empty table cell", `<w:tbl><w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`, "", 0},
		{"two actual blanks after section", sectionHost + blank + blank, sectionHost, 2},
		{"two actual blanks after picture note", noteHost + blank + blank, "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			template := writeCQRWSTDocxWithEntries(t, actualBody+tc.templateHost+title, nil)
			profile, err := templateprofile.Extract(template)
			if err != nil {
				t.Fatal(err)
			}
			if got := profile.Sections["references_title"].BlankParagraphsBefore; got != tc.blanks {
				t.Errorf("Extract(%s) blanks=%d, want%d", tc.name, got, tc.blanks)
			}
			student := writeCQRWSTDocxWithEntries(t, actualBody+tc.studentHost+title, nil)
			assignments := []roleclassify.Assignment{{NodeID: "p:AAA111", Role: "references_title", Text: "参考文献", Trusted: true, Confidence: 1}}
			if _, err := ApplyRoleFormatPlan(context.Background(), student, profile, assignments); err != nil {
				t.Fatal(err)
			}
			after := readCQRWSTDocumentXML(t, student)
			if got := strings.Count(after, blank); got != tc.blanks {
				t.Errorf("saved DOCX has%d synthesized blanks, want%d: %s", got, tc.blanks, after)
			}
			if !strings.Contains(after, actualBody) {
				t.Error("repair changed preceding thesis content")
			}
			if strings.Contains(after, "<w:pict") {
				t.Error("repair copied template picture instructions into student document")
			}
			saved, err := templateprofile.Extract(student)
			if err != nil {
				t.Fatal(err)
			}
			if got := saved.Sections["references_title"].BlankParagraphsBefore; got != tc.blanks {
				t.Errorf("saved reread blanks=%d, want%d", got, tc.blanks)
			}
			if issues, err := ValidateRoleFormatPlan(context.Background(), student, profile, assignments); err != nil || len(issues) != 0 {
				t.Errorf("saved validation=%v,%v, want no issues", issues, err)
			}
			if changed, err := CheckRoleFormatPlan(context.Background(), student, profile, assignments); err != nil || changed != 0 {
				t.Errorf("second pass=%d,%v, want0/nil", changed, err)
			}
		})
	}
}
