package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestPolishAndSectionBreaksPreserveTOCFieldEndParagraphs(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
		`<w:p w14:paraId="10000001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>封面</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000002"><w:r><w:t>目 录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000003"><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \o "1-3" \h \z \u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:hyperlink w:anchor="_Toc1"><w:r><w:t>1 绪论</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc1 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p w14:paraId="10000004"><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:p w14:paraId="10000005"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p w14:paraId="10000006"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="10000007"></w:p>` +
		`<w:p w14:paraId="10000008"><w:r><w:t>正文第一段内容。</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
		`</w:body></w:document>`

	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})
	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{DynamicChapterHeader: true},
	}

	removedBlanks, _, err := PolishPostValidationLayoutInPlace(context.Background(), path, profile)
	if err != nil {
		t.Fatalf("PolishPostValidationLayoutInPlace error = %v", err)
	}
	if removedBlanks == 0 {
		t.Fatalf("expected wild blank paragraphs removed, got 0")
	}

	// Simulate an empty fldChar-end paragraph carrying a stale sectPr in body/after first chapter too.
	docAfterPolish := readZipTextForTest(t, path, "word/document.xml")
	if !strings.Contains(docAfterPolish, `10000004`) {
		t.Fatalf("PolishPostValidationLayoutInPlace deleted fldChar-end paragraph 10000004:\n%s", docAfterPolish)
	}
	if strings.Contains(docAfterPolish, `10000007`) {
		t.Fatalf("expected ordinary wild blank paragraph 10000007 to be removed")
	}

	if _, err := ApplyChapterSectionBreaksAndBlankLines(context.Background(), path, profile); err != nil {
		t.Fatalf("ApplyChapterSectionBreaksAndBlankLines error = %v", err)
	}
	finalDoc := readZipTextForTest(t, path, "word/document.xml")
	begins := strings.Count(finalDoc, `w:fldCharType="begin"`)
	separates := strings.Count(finalDoc, `w:fldCharType="separate"`)
	ends := strings.Count(finalDoc, `w:fldCharType="end"`)
	if begins != 2 || separates != 2 || ends != 2 {
		t.Fatalf("unbalanced fldChar counts after Polish+ChapterBreaks: begin=%d separate=%d end=%d", begins, separates, ends)
	}
}

func TestBodyRebuildPreservesTopLevelBookmarkEnds(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">` +
		`<w:body>` +
		`<w:p w14:paraId="20000001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>毕业论文封面</w:t></w:r></w:p>` +
		`<w:p w14:paraId="20000002"><w:bookmarkStart w:id="19" w:name="_Toc264712891"/><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="20000003"><w:r><w:t>这是中文摘要正文内容。</w:t></w:r></w:p>` +
		`<w:bookmarkEnd w:id="19"/>` +
		`<w:p w14:paraId="20000004"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="20000005"></w:p>` +
		`<w:p w14:paraId="20000006"><w:r><w:t>正文第一段。</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
		`</w:body></w:document>`

	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			DynamicChapterHeader:   true,
			ChapterBlankLineBefore: true,
			ChapterBlankLineAfter:  true,
		},
	}

	assertBookmark19Paired := func(t *testing.T, stage, xml string) {
		t.Helper()
		if !strings.Contains(xml, `<w:bookmarkStart w:id="19" w:name="_Toc264712891"/>`) {
			t.Fatalf("%s lost bookmarkStart id=19:\n%s", stage, xml)
		}
		if !strings.Contains(xml, `<w:bookmarkEnd w:id="19"/>`) {
			t.Fatalf("%s lost top-level bookmarkEnd id=19:\n%s", stage, xml)
		}
	}

	t.Run("PolishPostValidationLayoutInPlace", func(t *testing.T) {
		path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})
		if _, _, err := PolishPostValidationLayoutInPlace(context.Background(), path, profile); err != nil {
			t.Fatalf("PolishPostValidationLayoutInPlace error = %v", err)
		}
		got := readZipTextForTest(t, path, "word/document.xml")
		assertBookmark19Paired(t, "PolishPostValidationLayoutInPlace", got)
		if strings.Contains(got, `20000005`) {
			t.Fatalf("expected wild blank 20000005 removed")
		}
	})

	t.Run("ApplyChapterSectionBreaksAndBlankLines", func(t *testing.T) {
		path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})
		if _, err := ApplyChapterSectionBreaksAndBlankLines(context.Background(), path, profile); err != nil {
			t.Fatalf("ApplyChapterSectionBreaksAndBlankLines error = %v", err)
		}
		got := readZipTextForTest(t, path, "word/document.xml")
		assertBookmark19Paired(t, "ApplyChapterSectionBreaksAndBlankLines", got)
	})

	t.Run("NormalizeDocumentStructureToTemplate", func(t *testing.T) {
		src := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})
		dst := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})
		if _, err := NormalizeDocumentStructureToTemplate(context.Background(), src, "", dst, profile, ""); err != nil {
			t.Fatalf("NormalizeDocumentStructureToTemplate error = %v", err)
		}
		got := readZipTextForTest(t, dst, "word/document.xml")
		assertBookmark19Paired(t, "NormalizeDocumentStructureToTemplate", got)
	})
}
