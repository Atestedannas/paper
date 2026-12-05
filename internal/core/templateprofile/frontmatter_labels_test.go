package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestFrontmatterLabelUnicodeWhitespace(t *testing.T) {
	for text, want := range map[string]string{
		"Key\u00a0words：model; control":  "keywords_en",
		"KEY\u202fWORDS: model; control": "keywords_en",
		"中文摘要（是对论文中心思想的概括，需要介绍主要内容）":     "abstract_cn",
		"Abstract（Times New Roman小3，居中）": "abstract_en",
	} {
		if got := classifyParagraph(text); got != want {
			t.Errorf("classifyParagraph(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestTrailingFrontmatterContentRejectsSplitLabelAndTeachingNotes(t *testing.T) {
	for _, tc := range []struct{ role, runs string }{
		{"abstract_body", `<w:r><w:t>中文摘要</w:t></w:r><w:r><w:t>（是对论文中心思想的概括，需要介绍主要内容）</w:t></w:r>`},
		{"abstract_en_body", `<w:r><w:t>Abstract</w:t></w:r><w:r><w:t>（Times New Roman小3，居中）</w:t></w:r>`},
		{"abstract_body", `<w:r><w:t>摘</w:t></w:r><w:r><w:t>要</w:t></w:r>`},
		{"abstract_en_body", `<w:r><w:t>Ab</w:t></w:r><w:r><w:t>stract</w:t></w:r>`},
	} {
		raw := `<w:p>` + tc.runs + `</w:p>`
		if got, ok := extractTrailingContentRunStyle(tc.role, raw); ok {
			t.Errorf("extractTrailingContentRunStyle(%q, %q) = %+v, true, want no body sample", tc.role, raw, got)
		}
	}
}

func TestExtractKeepsTeachingNotesAndKeywordsOutOfAbstractBodySamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "annotated-abstract.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document><w:body>` +
			`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:sz w:val="30"/></w:rPr><w:t>中文摘要</w:t></w:r><w:r><w:rPr><w:sz w:val="30"/></w:rPr><w:t>（是对论文中心思想的概括，需要介绍主要内容）</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>这是一段真正的摘要正文，具有明确的样式证据。</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>关键词：模型；控制</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:sz w:val="30"/></w:rPr><w:t>Abstract</w:t></w:r><w:r><w:rPr><w:sz w:val="30"/></w:rPr><w:t>（Times New Roman小3，居中）</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>This is the actual abstract body, with one consistent style.</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:sz w:val="22"/></w:rPr><w:t>Key&#160;words：</w:t></w:r><w:r><w:t>model; control</w:t></w:r></w:p>` +
			`</w:body></w:document>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(%q) error = %v", path, err)
	}
	for _, key := range []string{"abstract_body", "abstract_en_body"} {
		style := profile.Styles[key]
		if style.SampleCount != 1 || style.FontSizeHalfPt != "24" || style.Alignment != "both" {
			t.Errorf("Extract(%q).Styles[%q] = count:%d size:%q alignment:%q, want 1/24/both", path, key, style.SampleCount, style.FontSizeHalfPt, style.Alignment)
		}
	}
	if _, ok := profile.Styles["keywords_en"]; !ok {
		t.Error("Extract(annotated abstract).Styles has no keywords_en, want NBSP label recognized")
	}
}

func TestTrailingFrontmatterContentRetainsInlineBodyAfterAnnotatedLabel(t *testing.T) {
	raw := `<w:p><w:r><w:t>Key&#160;words</w:t></w:r><w:r><w:rPr><w:sz w:val="30"/></w:rPr><w:t>（加粗）:</w:t></w:r><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>model; control</w:t></w:r></w:p>`
	got, ok := extractTrailingContentRunStyle("keywords_en_body", raw)
	if !ok || got.FontSizeHalfPt != "24" {
		t.Errorf("extractTrailingContentRunStyle(annotated keywords) = size:%q ok:%v, want 24/true", got.FontSizeHalfPt, ok)
	}
}
