package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestExtractChineseAbstractPageBoundaryEvidence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		previous   string
		current    string
		wantBreak  bool
		wantSect   bool
		wantSource string
	}{
		{name: "previous nextPage section", previous: `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>声明签名</w:t></w:r></w:p>`, wantBreak: true, wantSect: true, wantSource: "previous_paragraph"},
		{name: "previous default section", previous: `<w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:t>声明签名</w:t></w:r></w:p>`, wantBreak: true, wantSect: true, wantSource: "previous_paragraph"},
		{name: "previous hard page break", previous: `<w:p><w:r><w:br w:type="page"/></w:r></w:p>`, wantBreak: true, wantSource: "previous_paragraph"},
		{name: "current page break", current: `<w:pPr><w:pageBreakBefore/></w:pPr>`, wantBreak: true, wantSource: "current_paragraph"},
		{name: "current explicit false", current: `<w:pPr><w:pageBreakBefore w:val="false"/></w:pPr>`, wantSource: "not_found"},
		{name: "no boundary evidence", previous: `<w:p><w:r><w:t>声明签名</w:t></w:r></w:p>`, wantSource: "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "template.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tc.previous +
					`<w:p>` + tc.current + `<w:r><w:t>摘要</w:t></w:r></w:p>` +
					`<w:p><w:r><w:t>本文研究抽取中文摘要起页证据的边界条件。</w:t></w:r></w:p>` +
					`<w:p><w:r><w:t>关键词：格式；摘要</w:t></w:r></w:p>` +
					`<w:p><w:r><w:t>Abstract</w:t></w:r></w:p></w:body></w:document>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			got, exists := profile.Sections["abstract_cn"]
			if !exists || got.PageBreakBefore != tc.wantBreak || got.SectionBreak != tc.wantSect || got.DetectedFrom != tc.wantSource {
				t.Errorf("Extract(%s).Sections[abstract_cn] = (%+v, exists=%v), want break=%v section=%v source=%s", tc.name, got, exists, tc.wantBreak, tc.wantSect, tc.wantSource)
			}
			if english := profile.Sections["abstract_en"]; english.PageBreakBefore || english.SectionBreak {
				t.Errorf("Extract(%s).Sections[abstract_en] = %+v, want no inherited Chinese boundary", tc.name, english)
			}
		})
	}
}
