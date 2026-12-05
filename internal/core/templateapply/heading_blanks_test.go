package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestHeadingBlanksAreRealAndRemainOnChapterPage(t *testing.T) {
	profile := &templateprofile.Profile{
		HeadingBlankBefore: &templateprofile.StyleRule{Line: "400", LineRule: "exact"},
		HeadingBlankAfter:  &templateprofile.StyleRule{Line: "400", LineRule: "exact"},
		Styles:             map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "32"}, "body": {FontSizeHalfPt: "24"}},
	}
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:sectPr/></w:pPr></w:p>` +
		`<w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Body one</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>2 Methods</w:t></w:r></w:p>` +
		`<w:p></w:p><w:p></w:p><w:p><w:r><w:t>Body two</w:t></w:r></w:p></w:body></w:document>`
	assignments := roleclassify.Freeze(paperast.ExtractDocumentXML(doc).Nodes)
	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	parts := templateProfileDocElementPattern.FindAllString(got, -1)
	for i, p := range parts {
		text := paragraphPlainText(p)
		if text != "1 Introduction" && text != "2 Methods" {
			continue
		}
		if i == 0 || i+1 >= len(parts) || !isHeadingBlank(parts[i-1]) || !isHeadingBlank(parts[i+1]) {
			t.Fatalf("heading %q has no real surrounding blanks: %s", text, got)
		}
		for _, blank := range []string{parts[i-1], parts[i+1]} {
			if !strings.Contains(blank, `w:line="400"`) || !strings.Contains(blank, `w:lineRule="exact"`) {
				t.Errorf("heading %q blank lacks template height: %s", text, blank)
			}
		}
		if text == "2 Methods" && (!ooxmlpatch.ParagraphPageBreakBefore(parts[i-1]) || ooxmlpatch.ParagraphPageBreakBefore(p)) {
			t.Errorf("chapter page break must precede its leading blank: %s", got)
		}
		if i+2 < len(parts) && isHeadingBlank(parts[i+2]) {
			t.Errorf("heading %q has duplicate trailing blanks: %s", text, got)
		}
	}
	if !strings.Contains(got, "<w:sectPr/>") {
		t.Error("heading blank insertion removed a section boundary")
	}
	again, pending := applyRoleFormatPlanToDocumentXML(got, profile, assignments)
	if again != got || pending != 0 {
		t.Errorf("second application changed output: pending=%d\nfirst=%s\nsecond=%s", pending, got, again)
	}
}
