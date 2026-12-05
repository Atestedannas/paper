package fileprocessor

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRepairRunningHeadersPreservesCellParagraphFormattingWhenTableIsClamped(t *testing.T) {
	const inherited = `<w:p><w:pPr><w:pStyle w:val="code"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t xml:space="preserve">    id="table"</w:t></w:r></w:p>`
	const direct = `<w:p><w:pPr><w:ind w:firstLineChars="100"/><w:jc w:val="left"/></w:pPr><w:r><w:t>ordinary cell text</w:t></w:r></w:p>`
	const styles = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="code"><w:name w:val="Code"/><w:pPr><w:ind w:firstLineChars="200"/></w:pPr></w:style></w:styles>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl><w:tblPr><w:tblW w:w="12000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="12000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:tcW w:w="12000" w:type="dxa"/></w:tcPr>` + inherited + direct + `</w:tc></w:tr></w:tbl><w:sectPr><w:pgSz w:w="12000"/><w:pgMar w:left="2000" w:right="2000"/></w:sectPr></w:body></w:document>`
	path := filepath.Join(t.TempDir(), "clamp.docx")
	if err := writeDocxEntries(path, map[string][]byte{"word/document.xml": []byte(doc), "word/styles.xml": []byte(styles)}); err != nil {
		t.Fatal(err)
	}
	if err := RepairRunningHeaders(path); err != nil {
		t.Fatalf("RepairRunningHeaders(overwide table) error = %v, want nil", err)
	}
	entries, err := readDocxEntries(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(entries["word/document.xml"])
	for _, paragraph := range []string{inherited, direct} {
		if !strings.Contains(got, paragraph) {
			t.Errorf("RepairRunningHeaders(overwide table) paragraph = %s, want original %s", got, paragraph)
		}
	}
	if width := sumDocxWidths(extractDocxGridColumnWidths(got)); width != 8000 {
		t.Errorf("RepairRunningHeaders(overwide table) grid width = %d, want 8000", width)
	}
	if err := RepairRunningHeaders(path); err != nil {
		t.Fatal(err)
	}
	after, err := readDocxEntries(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after["word/document.xml"]) != got {
		t.Errorf("RepairRunningHeaders(second call) document changed, want idempotent output")
	}
}
