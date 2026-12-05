package transplant

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeFinalDOCXDoesNotMakeCodeContainerARepeatingHeader(t *testing.T) {
	var lines strings.Builder
	for i := 0; i < 56; i++ {
		lines.WriteString(`<w:p><w:pPr><w:pStyle w:val="Normal"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    console.log(value);</w:t></w:r></w:p>`)
	}
	paragraphs := lines.String()
	table := `<w:tbl><w:tblPr><w:tblW w:w="9070" w:type="dxa"/><w:tblLayout w:type="fixed"/></w:tblPr><w:tblGrid><w:gridCol w:w="9070"/></w:tblGrid><w:tr><w:trPr></w:trPr><w:tc><w:tcPr><w:tcW w:w="9070" w:type="dxa"/></w:tcPr>` + paragraphs + `</w:tc></w:tr></w:tbl>`
	path := filepath.Join(t.TempDir(), "code.docx")
	writeTestDocx(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + table + `</w:body></w:document>`,
	})
	if _, err := NormalizeFinalDOCX(path); err != nil {
		t.Fatalf("NormalizeFinalDOCX(56-line code container) error = %v, want nil", err)
	}
	got := readDocxEntry(t, path, "word/document.xml")
	if strings.Contains(got, "<w:tblHeader") || strings.Contains(got, "<w:cantSplit") {
		t.Errorf("NormalizeFinalDOCX(56-line code container) tblHeader/cantSplit = %d/%d, want 0/0", strings.Count(got, "<w:tblHeader"), strings.Count(got, "<w:cantSplit"))
	}
	if !reflect.DeepEqual(paragraphPattern.FindAllString(got, -1), paragraphPattern.FindAllString(paragraphs, -1)) || strings.Count(got, "<w:tr>") != 1 || strings.Count(got, "<w:tc>") != 1 || !strings.Contains(got, `<w:gridCol w:w="9070"/>`) {
		t.Error("NormalizeFinalDOCX(56-line code container) changed paragraph/run XML or table topology, want source content retained")
	}
	if _, err := NormalizeFinalDOCX(path); err != nil {
		t.Fatalf("NormalizeFinalDOCX(second pass) error = %v, want nil", err)
	}
	if twice := readDocxEntry(t, path, "word/document.xml"); twice != got {
		t.Error("NormalizeFinalDOCX(second pass) changed code container, want idempotent XML")
	}
}

func TestTableHeaderPaginationPreservesExplicitSingleRowAndMultiRowHeaders(t *testing.T) {
	for _, tc := range []struct {
		name, rows string
		want       int
	}{
		{name: "single row has no invented header", rows: `<w:tr><w:trPr><w:cantSplit/></w:trPr><w:tc><w:p><w:r><w:t>code</w:t></w:r></w:p></w:tc></w:tr>`, want: 0},
		{name: "explicit single row header retained", rows: `<w:tr><w:trPr><w:tblHeader/><w:cantSplit/></w:trPr><w:tc><w:p><w:r><w:t>declared header</w:t></w:r></w:p></w:tc></w:tr>`, want: 1},
		{name: "multi row data table", rows: `<w:tr><w:trPr><w:cantSplit/></w:trPr><w:tc><w:p><w:r><w:t>Column label</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:trPr><w:cantSplit/></w:trPr><w:tc><w:p><w:r><w:t>Data</w:t></w:r></w:p></w:tc></w:tr>`, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := `<w:tbl>` + tc.rows + `</w:tbl>`
			got := allowTableRowsToSplitAndRepeatHeader(table)
			if count := strings.Count(got, "<w:tblHeader"); count != tc.want {
				t.Errorf("allowTableRowsToSplitAndRepeatHeader(%s) header count = %d, want %d", tc.name, count, tc.want)
			}
			if strings.Contains(got, "<w:cantSplit") || !reflect.DeepEqual(paragraphPattern.FindAllString(got, -1), paragraphPattern.FindAllString(table, -1)) {
				t.Errorf("allowTableRowsToSplitAndRepeatHeader(%s) changed cell content or kept cantSplit, want preserved paragraphs and splittable rows", tc.name)
			}
		})
	}
}
