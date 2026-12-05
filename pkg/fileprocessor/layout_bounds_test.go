package fileprocessor

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestSetDocxAttributePreservesAttributeName(t *testing.T) {
	got, err := setDocxTagAttr(`<w:gridCol w:w="1500"/>`, "w:w", "1000")
	if err != nil || got != `<w:gridCol w:w="1000"/>` {
		t.Fatalf("got=%s err=%v", got, err)
	}
}
func TestLayoutBoundsClampsGridAndNegativeIndent(t *testing.T) {
	doc := `<w:document xmlns:w="urn:w"><w:body><w:tbl><w:tblPr><w:tblW w:w="6000" w:type="pct"/><w:tblInd w:w="-500" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="6000"/><w:gridCol w:w="6000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:tcW w:w="6000" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>content</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:sectPr><w:pgSz w:w="12000"/><w:pgMar w:left="2000" w:right="2000"/></w:sectPr></w:body></w:document>`
	entries := map[string][]byte{"word/document.xml": []byte(doc)}
	changed, err := repairLayoutBounds(entries)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	got := string(entries["word/document.xml"])
	var parsed any
	if err := xml.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatal(err)
	}
	if sumDocxWidths(extractDocxGridColumnWidths(got)) != 8000 || !strings.Contains(got, `<w:tblInd w:w="0"`) {
		t.Fatal(got)
	}
	if changed, err := repairLayoutBounds(entries); err != nil || changed {
		t.Fatalf("not idempotent %v %v", changed, err)
	}
}
