package ooxmlpkg

import "testing"

func TestLegacyParagraphTargetOwnsItsIdentity(t *testing.T) {
	blank := `<w:p w14:paraId="AAAA1111"/>`
	actual := `<w:p w14:paraId='BBBB2222' a:note="x/>y"><w:r w14:paraId="CCCC3333"><w:t>实际正文</w:t></w:r></w:p>`
	start, end, valid := LegacyParagraphTargetRange(blank + actual)
	if !valid || start != len(blank) || end != len(blank+actual) {
		t.Fatalf("target range=(%d,%d,%v), want actual paragraph after unchanged blank", start, end, valid)
	}
	if id := ParagraphParaID(blank + actual); id != "BBBB2222" {
		t.Errorf("target ParaID=%q, want BBBB2222", id)
	}
	for _, raw := range []string{
		`<w:p><w:r w14:paraId="CCCC3333"><w:t>子孙ID不属于段落</w:t></w:r></w:p>`,
		actual + actual,
		`<w:p w14:paraId="not-native"><w:r/></w:p>`,
		`<w:p w14:paraId="AAAA1111" w:paraId="BBBB2222"><w:r/></w:p>`,
	} {
		if id := ParagraphParaID(raw); id != "" {
			t.Errorf("ParagraphParaID(%s)=%q, want no authoritative ID", raw, id)
		}
	}
}
