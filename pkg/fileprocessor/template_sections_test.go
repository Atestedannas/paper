package fileprocessor

import (
	"encoding/xml"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"strings"
	"testing"
)

func TestBackMatterSectionsPreserveTextAndParagraphs(t *testing.T) {
	for _, separator := range []string{"", `<w:p/>`} {
		doc := `<w:document xmlns:w="urn:w"><w:body><w:p><w:r><w:t>正文</w:t></w:r></w:p>` + separator + `<w:p><w:r><w:t>参考文献</w:t></w:r></w:p><w:p><w:r><w:t>[1] reference</w:t></w:r></w:p><w:p><w:r><w:t>致 谢</w:t></w:r></w:p><w:p><w:r><w:t>Thank you</w:t></w:r></w:p><w:sectPr><w:type w:val="nextPage"/><w:pgSz w:w="11906"/></w:sectPr></w:body></w:document>`
		rules := map[string]templateprofile.SectionRule{"references_title": {SectionBreak: true, SectionBreakType: "nextPage"}, "acknowledgements_title": {SectionBreak: true, SectionBreakType: "nextPage"}}
		got, n, err := splitTemplateBackMatterSections(doc, rules)
		if err != nil || n != 2 || strings.Count(got, "<w:sectPr>") != 3 {
			t.Fatalf("split=%d %v %s", n, err, got)
		}
		var parsed any
		if err := xml.Unmarshal([]byte(got), &parsed); err != nil {
			t.Fatal(err)
		}
		if strings.Join(extractDocxTextNodes(got), "") != strings.Join(extractDocxTextNodes(doc), "") {
			t.Fatal("text changed")
		}
		if _, n, err := splitTemplateBackMatterSections(got, rules); n != 0 || err != nil {
			t.Fatalf("not idempotent %d %v", n, err)
		}
	}
}
func TestHeaderSampleDoesNotReplaceSchoolNameSubstring(t *testing.T) {
	header := `<w:hdr><w:p><w:r><w:t>某大学本科毕业设计（论文）</w:t></w:r><w:r><w:t>致谢</w:t></w:r></w:p></w:hdr>`
	if got := materializeRunningHeaderStyleRef(header, map[string]string{"毕业设计（论文）": "1"}); got != header {
		t.Fatalf("school name corrupted: %s", got)
	}
}

func TestCopiedFooterSampleBecomesDynamicPageNumber(t *testing.T) {
	entries := map[string][]byte{"word/footer1.xml": []byte(`<w:ftr><w:p><w:r><w:t>4</w:t></w:r></w:p></w:ftr>`), "word/footer2.xml": []byte(`<w:ftr><w:p><w:r><w:t>2026</w:t></w:r></w:p></w:ftr>`)}
	parts := map[string]bool{"word/footer1.xml": true, "word/footer2.xml": true}
	materializeCopiedPageNumbers(entries, parts)
	if !strings.Contains(string(entries["word/footer1.xml"]), " PAGE ") {
		t.Fatal("sample remains static")
	}
	if strings.Contains(string(entries["word/footer2.xml"]), " PAGE ") {
		t.Fatal("year converted to page number")
	}
	before := string(entries["word/footer1.xml"])
	materializeCopiedPageNumbers(entries, parts)
	if string(entries["word/footer1.xml"]) != before {
		t.Fatal("not idempotent")
	}
}
