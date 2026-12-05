package formatchecker

import (
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
)

func TestExtractUniversityNameFromDocFindsCoverTable(t *testing.T) {
	doc := document.New()
	defer doc.Close()

	table := doc.AddTable()
	row := table.AddRow()
	row.AddCell().AddParagraph().AddRun().AddText("\u5b66\u6821")
	row.AddCell().AddParagraph().AddRun().AddText("\u91cd\u5e86\u5de5\u7a0b\u5b66\u9662")

	got := NewTemplateParser().extractUniversityNameFromDoc(doc)
	want := "\u91cd\u5e86\u5de5\u7a0b\u5b66\u9662"
	if got != want {
		t.Fatalf("university name = %q, want %q", got, want)
	}
}
