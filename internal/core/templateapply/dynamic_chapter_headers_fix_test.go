package templateapply

import (
	"archive/zip"
	"context"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func readZipTextForTest(t *testing.T, docxPath, entry string) string {
	t.Helper()
	zr, err := zip.OpenReader(docxPath)
	if err != nil {
		t.Fatalf("open zip %s: %v", docxPath, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == entry {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open entry %s: %v", entry, err)
			}
			defer rc.Close()
			b, err := io.ReadAll(rc)
			if err != nil {
				t.Fatalf("read entry %s: %v", entry, err)
			}
			return string(b)
		}
	}
	return ""
}

func TestApplyChapterSectionBreaksPreservesBodyStartOddPage(t *testing.T) {
	profile := &templateprofile.Profile{
		Sections: map[string]templateprofile.SectionRule{
			"body_start": {Label: "body_start", SectionBreak: true, SectionBreakType: "oddPage"},
		},
		RulePack: templateprofile.RulePack{
			DynamicChapterHeader: true,
		},
	}

	t.Run("multi_chapter_sets_oddPage_only_on_first_body_chapter", func(t *testing.T) {
		docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			`<w:p><w:r><w:t>封面标题</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>2026年</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>摘要正文。</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>第一章正文。</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>2 系统设计</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>第二章正文。</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
			`</w:body></w:document>`
		path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})

		if _, err := ApplyChapterSectionBreaksAndBlankLines(context.Background(), path, profile); err != nil {
			t.Fatalf("ApplyChapterSectionBreaksAndBlankLines error = %v", err)
		}
		got := readZipTextForTest(t, path, "word/document.xml")
		sects := regexp.MustCompile(`(?s)<w:sectPr\b.*?</w:sectPr>`).FindAllString(got, -1)
		if len(sects) != 4 {
			t.Fatalf("expected 4 sections (cover, abstract, ch1, ch2), got %d:\n%s", len(sects), got)
		}
		// sect[0]=cover, sect[1]=abstract (nextPage), sect[2]=ch1 (oddPage), sect[3]=ch2 (tail)
		if !strings.Contains(sects[1], `w:val="nextPage"`) {
			t.Fatalf("expected abstract section to close with nextPage, got %s", sects[1])
		}
		if !strings.Contains(sects[2], `w:val="oddPage"`) {
			t.Fatalf("expected body_start (ch1) section to close with oddPage, got %s", sects[2])
		}
	})

	t.Run("single_chapter_sets_oddPage_on_terminal_section", func(t *testing.T) {
		docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>封面</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>摘要正文。</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>唯一正文。</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
			`</w:body></w:document>`
		path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": docXML})

		if _, err := ApplyChapterSectionBreaksAndBlankLines(context.Background(), path, profile); err != nil {
			t.Fatalf("ApplyChapterSectionBreaksAndBlankLines error = %v", err)
		}
		got := readZipTextForTest(t, path, "word/document.xml")
		sects := regexp.MustCompile(`(?s)<w:sectPr\b.*?</w:sectPr>`).FindAllString(got, -1)
		if len(sects) != 3 {
			t.Fatalf("expected 3 sections (cover, abstract, ch1), got %d", len(sects))
		}
		if !strings.Contains(sects[1], `w:val="nextPage"`) {
			t.Fatalf("expected abstract section to carry nextPage, got %s", sects[1])
		}
		if !strings.Contains(sects[2], `w:val="oddPage"`) {
			t.Fatalf("expected terminal body_start section to carry oddPage, got %s", sects[2])
		}
	})
}

func TestApplyDynamicPerChapterHeadersEmitsUnderlineWhenRequired(t *testing.T) {
	baseDocXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>封面</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>正文内容。</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
		`</w:body></w:document>`
	relsXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"></Relationships>`
	ctXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-officedocument.package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/></Types>`

	for _, wantUnderline := range []bool{true, false} {
		profile := &templateprofile.Profile{
			Header: templateprofile.HeaderFooterRule{
				Exists:       true,
				HasUnderline: wantUnderline,
			},
			RulePack: templateprofile.RulePack{
				DynamicChapterHeader: true,
				HeaderLeftText:       "示例大学本科论文",
			},
		}
		path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
			"[Content_Types].xml":          ctXML,
			"word/_rels/document.xml.rels": relsXML,
			"word/document.xml":            baseDocXML,
		})
		if _, err := ApplyDynamicPerChapterHeadersAndFooters(context.Background(), path, profile, 0); err != nil {
			t.Fatalf("ApplyDynamicPerChapterHeadersAndFooters(%v) error = %v", wantUnderline, err)
		}
		hdr := readZipTextForTest(t, path, "word/header_sec11.xml")
		if hdr == "" {
			t.Fatalf("expected word/header_sec11.xml to be written")
		}
		hasUnderlineTag := strings.Contains(hdr, `<w:u w:val="single"/>`)
		if hasUnderlineTag != wantUnderline {
			t.Fatalf("HasUnderline=%v: header XML underline=%v, xml=%s", wantUnderline, hasUnderlineTag, hdr)
		}
		if wantUnderline {
			szCsIdx := strings.Index(hdr, `<w:szCs`)
			uIdx := strings.Index(hdr, `<w:u w:val="single"/>`)
			if szCsIdx < 0 || uIdx < szCsIdx {
				t.Fatalf("expected <w:u> after <w:szCs> in rPr, got %s", hdr)
			}
		}
	}
}
