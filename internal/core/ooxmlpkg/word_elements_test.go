package ooxmlpkg

import (
	"strings"
	"testing"
)

func TestLeafWordElementsKeepsTextBoxRunsSeparate(t *testing.T) {
	raw := `<w:hdr><w:p><w:r><w:drawing><w:txbxContent><w:p><w:r><w:t>页码</w:t></w:r></w:p></w:txbxContent></w:drawing></w:r><w:r><w:t>普通</w:t></w:r></w:p></w:hdr>`
	spans, err := LeafWordElements(raw, "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 2 {
		t.Fatalf("leaf runs=%d want 2", len(spans))
	}
	for _, s := range spans {
		if strings.Contains(raw[s.Start:s.End], "drawing") {
			t.Fatalf("outer drawing run was selected: %s", raw[s.Start:s.End])
		}
	}
	if spans[0].End > spans[1].Start {
		t.Fatal("leaf spans overlap")
	}
}
