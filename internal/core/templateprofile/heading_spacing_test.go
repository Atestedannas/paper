package templateprofile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRealHeadingBlankLineSpacing(t *testing.T) {
	path := os.Getenv("PAPER_TEMPLATE_DOCX")
	if path == "" {
		t.Skip("set PAPER_TEMPLATE_DOCX to the CQIE template")
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, blank := range []*StyleRule{profile.HeadingBlankBefore, profile.HeadingBlankAfter} {
		if blank == nil || blank.Line != "400" || blank.LineRule != "exact" {
			t.Errorf("CQIE heading blank = %#v, want a real blank with exact line height 400", blank)
		}
	}
}

func TestExtractHeadingBlankLineSpacing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "heading-blanks.docx")
	writeDocxEntries(t, path, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr></w:p>` +
			`<w:p><w:pPr><w:spacing w:before="0" w:after="0"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr></w:p>` +
			`<w:p><w:r><w:t>1.1 背景</w:t></w:r></w:p></w:body></w:document>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["heading_1"]
	if got.BeforeTwips != "0" || got.AfterTwips != "0" {
		t.Errorf("Extract heading spacing = (%q, %q), want unchanged (0, 0)", got.BeforeTwips, got.AfterTwips)
	}
	for _, blank := range []*StyleRule{profile.HeadingBlankBefore, profile.HeadingBlankAfter} {
		if blank == nil || blank.Line != "400" || blank.LineRule != "exact" {
			t.Errorf("Extract heading blank = %#v, want exact line height 400", blank)
		}
	}
	if got := profile.Styles["heading_2"]; got.BeforeTwips == "400" {
		t.Errorf("Extract heading_2 spacing = %q, want unchanged", got.BeforeTwips)
	}
}
