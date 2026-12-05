package fileprocessor

import "testing"

func TestSectionPropertiesDescribePrecedingContent(t *testing.T) {
	// A paragraph-level sectPr terminates its section, including text in
	// that paragraph. The following paragraph belongs to the next section.
	xml := `<w:document><w:body>` +
		`<w:p><w:r><w:t>Cover</w:t></w:r></w:p><w:p><w:pPr><w:sectPr/></w:pPr></w:p>` +
		`<w:p><w:r><w:t>摘要</w:t></w:r></w:p><w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:t>摘要末段</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Abstract</w:t></w:r></w:p><w:p><w:pPr><w:sectPr/></w:pPr></w:p>` +
		`<w:p><w:r><w:t>目录</w:t></w:r></w:p><w:p><w:pPr><w:sectPr/></w:pPr></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`
	got := describeStrictSections(xml)
	want := []strictSectionRole{strictSectionCover, strictSectionAbstractCN, strictSectionAbstractEN, strictSectionTOC, strictSectionBody}
	if len(got) != len(want) {
		t.Fatalf("describeStrictSections() returned %d sections, want %d", len(got), len(want))
	}
	for i, role := range want {
		if got[i].Role != role {
			t.Errorf("section %d role = %q, want %q", i, got[i].Role, role)
		}
	}
}
