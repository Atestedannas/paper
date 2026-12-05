package ooxmlpkg

import (
	"strings"
	"testing"
)

func TestReorderPropertyContainers(t *testing.T) {
	input := []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc/> <w:numPr/> <w:snapToGrid/></w:pPr><w:r><w:rPr><w:sz/> <w:color/> <w:b/></w:rPr><w:t>x</w:t></w:r></w:p></w:document>`)
	output, changed, err := reorderPropertyContainers(input)
	if err != nil {
		t.Fatal(err)
	}
	if changed != 2 {
		t.Fatalf("changed = %d, want 2", changed)
	}
	text := string(output)
	if !strings.Contains(text, `<w:numPr/> <w:snapToGrid/><w:jc/> `) ||
		!strings.Contains(text, `<w:b/><w:color/> <w:sz/> `) {
		t.Fatalf("unexpected order: %s", text)
	}
	unknown := []byte(`<w:rPr xmlns:w="w" xmlns:w14="w14"><w:sz/><w14:glow/><w:b/></w:rPr>`)
	untouched, count, err := reorderPropertyContainers(unknown)
	if err != nil || count != 0 || string(untouched) != string(unknown) {
		t.Fatalf("unknown extension must remain untouched: count=%d err=%v xml=%s", count, err, untouched)
	}
}

func TestRepairPropertyBlockOrdersRunProperties(t *testing.T) {
	input := []byte(`<w:rPr><w:rFonts/><w:sz/><w:szCs/><w:b/><w:bCs/></w:rPr>`)
	output, changed, err := RepairPropertyBlock(input, "rPr")
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	if string(output) != `<w:rPr><w:rFonts/><w:b/><w:bCs/><w:sz/><w:szCs/></w:rPr>` {
		t.Fatalf("unexpected order: %s", output)
	}
}

func TestRepairPropertyBlockOrdersSectionProperties(t *testing.T) {
	input := []byte(`<w:sectPr><w:type/><w:headerReference/><w:pgMar/></w:sectPr>`)
	output, changed, err := RepairPropertyBlock(input, "sectPr")
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	if string(output) != `<w:sectPr><w:headerReference/><w:type/><w:pgMar/></w:sectPr>` {
		t.Fatalf("unexpected order: %s", output)
	}
}

func TestRepairPropertyBlockOrdersStyleMetadata(t *testing.T) {
	input := []byte(`<w:style><w:name/><w:link/><w:next/><w:qFormat/><w:uiPriority/><w:pPr/></w:style>`)
	output, changed, err := RepairPropertyBlock(input, "style")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected style child order repair")
	}
	if string(output) != `<w:style><w:name/><w:next/><w:link/><w:uiPriority/><w:qFormat/><w:pPr/></w:style>` {
		t.Fatalf("unexpected output: %s", output)
	}
}
