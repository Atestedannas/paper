package templateprofile

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestSectionPaddingCacheRequiresLeadingWordEvidence(t *testing.T) {
	const blank = `<w:p><w:r><w:t></w:t></w:r></w:p>`
	for _, tc := range []struct {
		name, declarations, content string
		blanks, wantExecutable      int
		wantReview                  bool
	}{
		{name: "leading Word cache", content: `<w:r><w:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r>`, blanks: 2, wantReview: true},
		{name: "whitespace text before cache", content: `<w:r><w:t>  </w:t><w:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r>`, blanks: 2, wantReview: true},
		{name: "inherited Word alias", declarations: `xmlns:x="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`, content: `<w:r><x:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r>`, blanks: 2, wantReview: true},
		{name: "no preceding blanks", content: `<w:r><w:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r>`},
		{name: "no cache keeps real spacing", content: `<w:r><w:t>Abstract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "cache after first title run", content: `<w:r><w:t>Abstract</w:t></w:r><w:r><w:lastRenderedPageBreak/></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "cache inside title text", content: `<w:r><w:t>Ab</w:t><w:lastRenderedPageBreak/><w:t>stract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "foreign cache namespace", declarations: `xmlns:x="urn:foreign"`, content: `<w:r><x:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "foreign inherited w namespace", declarations: `xmlns:w="urn:foreign"`, content: `<w:r><w:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "cache under foreign wrapper", declarations: `xmlns:x="urn:foreign"`, content: `<x:r><w:lastRenderedPageBreak/></x:r><w:r><w:t>Abstract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "cache inside run properties", content: `<w:r><w:rPr><w:lastRenderedPageBreak/></w:rPr><w:t>Abstract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
		{name: "cache inside annotation textbox", content: `<w:r><w:pict><w:txbxContent><w:p><w:r><w:lastRenderedPageBreak/><w:t>注释</w:t></w:r></w:p></w:txbxContent></w:pict></w:r><w:r><w:t>Abstract</w:t></w:r>`, blanks: 2, wantExecutable: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			declarations := tc.declarations
			if !strings.Contains(declarations, `xmlns:w=`) {
				declarations += ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
			}
			doc := `<w:document ` + declarations + `><w:body><w:p><w:r><w:t>Previous content</w:t></w:r></w:p>` +
				strings.Repeat(blank, tc.blanks) + `<w:p>` + tc.content + `</w:p></w:body></w:document>`
			paras := collectParagraphs(doc)
			if len(paras) != tc.blanks+2 {
				t.Fatalf("collectParagraphs(%s) count = %d, want %d", tc.name, len(paras), tc.blanks+2)
			}
			rule := compileSectionBlankParagraphs(paras, len(paras)-1, SectionRule{Label: "abstract_en", DetectedFrom: "not_found"})
			if rule.ObservedBlankParagraphsBefore != tc.blanks || rule.BlankParagraphsBefore != tc.wantExecutable || rule.ReviewRequired != tc.wantReview {
				t.Errorf("compileSectionBlankParagraphs(%s) = %+v, want observed=%d executable=%d review=%v", tc.name, rule, tc.blanks, tc.wantExecutable, tc.wantReview)
			}
			if tc.wantReview && rule.ReviewReason != cachedPagePaddingReview {
				t.Errorf("compileSectionBlankParagraphs(%s).ReviewReason = %q, want %q", tc.name, rule.ReviewReason, cachedPagePaddingReview)
			}
			if rule.PageBreakBefore || rule.SectionBreak || rule.SectionBreakType != "" {
				t.Errorf("compileSectionBlankParagraphs(%s) boundary = %+v, want no cache-derived hard boundary", tc.name, rule)
			}
		})
	}
}

func TestExtractCachedSectionPaddingRetainsObservationAndHardBreakEvidence(t *testing.T) {
	const blank = `<w:p><w:r><w:t></w:t></w:r></w:p>`
	for _, tc := range []struct {
		name, currentProperties string
		wantBreak               bool
	}{
		{name: "cache only"},
		{name: "explicit hard boundary independent of cache", currentProperties: `<w:pPr><w:pageBreakBefore/></w:pPr>`, wantBreak: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "template.docx")
			writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>摘要</w:t></w:r></w:p><w:p><w:r><w:t>关键词：论文</w:t></w:r></w:p>` +
				strings.Repeat(blank, 16) + `<w:p>` + tc.currentProperties + `<w:r><w:lastRenderedPageBreak/><w:t>Abstract</w:t></w:r></w:p></w:body></w:document>`})
			profile, err := Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			got := profile.Sections["abstract_en"]
			if got.BlankParagraphsBefore != 0 || got.ObservedBlankParagraphsBefore != 16 || !got.ReviewRequired || got.ReviewReason != cachedPagePaddingReview || got.PageBreakBefore != tc.wantBreak {
				t.Errorf("Extract(%s).Sections[abstract_en] = %+v, want observed16/executable0/review with hard boundary=%v", tc.name, got, tc.wantBreak)
			}
			var restored Profile
			if err := json.Unmarshal([]byte(Marshal(profile)), &restored); err != nil {
				t.Fatalf("Unmarshal(Marshal(%s)) error = %v, want nil", tc.name, err)
			}
			if saved := restored.Sections["abstract_en"]; saved != got {
				t.Errorf("Unmarshal(Marshal(%s)).Sections[abstract_en] = %+v, want %+v", tc.name, saved, got)
			}
		})
	}
}
