package templateprofile

import "testing"

func TestTOCStyleIdentity(t *testing.T) {
	xml := `<w:styles>
 <w:style w:type="paragraph" w:styleId="82"><w:name w:val="TOC 2"/></w:style>
 <w:style w:type="paragraph" w:styleId="Child"><w:basedOn w:val="82"/></w:style>
 <w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 3"/></w:style>
 <w:style w:type="paragraph" w:styleId="A"><w:basedOn w:val="B"/></w:style>
 <w:style w:type="paragraph" w:styleId="B"><w:basedOn w:val="A"/></w:style>
 <w:style w:type="paragraph" w:styleId="Broken"><w:basedOn w:val="Missing"/></w:style>
 <w:style w:type="paragraph" w:styleId="TOC2Extra"><w:name w:val="Normal"/></w:style>
 <w:style w:type="character" w:styleId="TOC3"><w:name w:val="TOC 2"/></w:style>
 </w:styles>`
	got := TOCStyleLevels(xml)
	for id, want := range map[string]int{"82": 2, "Child": 2, "TOC1": -1, "A": -1, "B": -1, "Broken": -1, "TOC2Extra": 0} {
		if got[id] != want {
			t.Errorf("TOCStyleLevels[%s]=%d want %d", id, got[id], want)
		}
	}
	if got["TOC3"] != -1 {
		t.Error("character style must not classify paragraphs")
	}
	for _, name := range []string{"TOC2Extra", "TOC10", "TOC0", "Table of Contents"} {
		if got := TOCStyleLevel(name); got != 0 {
			t.Errorf("TOCStyleLevel(%q)=%d want 0", name, got)
		}
	}
}

func TestLocalizedTOCStyleNames(t *testing.T) {
	for _, name := range []string{"目录 2", "目錄2"} {
		if got := TOCStyleLevel(name); got != 2 {
			t.Errorf("TOCStyleLevel(%q)=%d want 2", name, got)
		}
	}
	if got := TOCStyleLevel("目录说明2"); got != 0 {
		t.Fatalf("instruction misclassified: %d", got)
	}
}
