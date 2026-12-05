package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestTOCSamplesBeforeFirstAbstractAreRetained(t *testing.T) {
	path := writeTOCBeforeAbstractTemplate(t, true)
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	entry, blocked := ExecutableStyle(profile.Styles["toc_entry"])
	if entry.Line != "480" || entry.LineRule != "exact" || len(blocked) != 0 {
		t.Errorf("Extract(TOC before abstract).toc_entry=%+v blocked=%v, want sampled 480/exact rather than declared style240", entry, blocked)
	}
	if title := profile.Styles["toc_title"]; title.FontEastAsia != "黑体" || title.FontSizeHalfPt != "32" {
		t.Errorf("Extract(TOC before abstract).toc_title=%+v, want observed 黑体32", title)
	}
	if body := profile.Styles["abstract_body"]; body.Line != "400" {
		t.Errorf("Extract(TOC before abstract).abstract_body.Line=%q, want independent400", body.Line)
	}
}

func TestUnclosedTOCCannotSupplyRetainedSampleProperties(t *testing.T) {
	profile, err := Extract(writeTOCBeforeAbstractTemplate(t, false))
	if err != nil {
		t.Fatal(err)
	}
	if entry := profile.Styles["toc_entry"]; entry.Line == "480" {
		t.Errorf("Extract(unclosed TOC).toc_entry.Line=%q, want no sampled value from invalid field", entry.Line)
	}
}

func TestStandaloneTOCTitleDoesNotRequireOrInventEntryStyles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toc-title-only.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document><w:body><w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>目录</w:t></w:r></w:p><w:p><w:r><w:t>摘要</w:t></w:r></w:p><w:p><w:r><w:t>这是独立的摘要正文内容，不能推断目录条目的字体和层级。</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if title := profile.Styles["toc_title"]; title.FontEastAsia != "黑体" || title.FontSizeHalfPt != "32" {
		t.Errorf("Extract(standalone TOC title)=%+v, want observed 黑体32 independent of entry availability", title)
	}
	if _, found := profile.Styles["toc_entry"]; found {
		t.Error("Extract(standalone TOC title) invented toc_entry, want no rule without entry evidence")
	}
}

func TestRetainedTOCTitleStillConflictsWithLaterSample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conflicting-toc-titles.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document><w:body><w:p><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>目录</w:t></w:r></w:p><w:p><w:r><w:t>摘要</w:t></w:r></w:p><w:p><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>目录</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	title, blocked := ExecutableStyle(profile.Styles["toc_title"])
	if title.FontSizeHalfPt != "" || len(blocked) == 0 {
		t.Errorf("Extract(conflicting titles across abstract)=%+v blocked=%v, want conflict rather than last sample winning", title, blocked)
	}
}

func TestAnnotatedTOCTitleSamplesAllLabelRunsWithoutTeachingNote(t *testing.T) {
	for _, secondSize := range []string{"44", "40"} {
		path := filepath.Join(t.TempDir(), "annotated-toc.docx")
		xml := `<w:document><w:body><w:p><w:r><w:rPr><w:sz w:val="44"/></w:rPr><w:t>目</w:t></w:r><w:r><w:rPr><w:sz w:val="` + secondSize + `"/></w:rPr><w:t>录</w:t></w:r><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>（注意只有一级标题和二级标题）</w:t></w:r></w:p><w:p><w:r><w:t>摘要</w:t></w:r></w:p></w:body></w:document>`
		writeDocxEntries(t, path, map[string]string{"word/document.xml": xml})
		profile, err := Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		rule, blocked := ExecutableStyle(profile.Styles["toc_title"])
		if secondSize == "44" && (rule.FontSizeHalfPt != "44" || len(blocked) != 0) {
			t.Errorf("Extract(title44/44 note24)=%+v blocked=%v, want label44 without note conflict", rule, blocked)
		}
		if secondSize == "40" && (rule.FontSizeHalfPt != "" || len(blocked) == 0) {
			t.Errorf("Extract(title44/40 note24)=%+v blocked=%v, want actual label-run conflict retained", rule, blocked)
		}
	}
}

func TestBilingualTOCTitlesHaveIndependentSampleRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bilingual-toc.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document><w:body><w:p><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>目录</w:t></w:r></w:p><w:p><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>Table of Contents</w:t></w:r></w:p><w:p><w:r><w:t>摘要</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"toc_title": "32", "toc_title_en": "28"} {
		rule, blocked := ExecutableStyle(profile.Styles[key])
		if rule.FontSizeHalfPt != want || len(blocked) != 0 {
			t.Errorf("Extract(bilingual TOC).%s=%+v blocked=%v, want independent size%s", key, rule, blocked, want)
		}
	}
}

func writeTOCBeforeAbstractTemplate(t *testing.T, closed bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "toc-before-abstract.docx")
	end := ""
	if closed {
		end = `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	}
	xml := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>目录</w:t></w:r></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TOC \o "1-3" </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC1"/><w:spacing w:line="480" w:lineRule="exact"/></w:pPr><w:r><w:t>1 研究方法</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>3</w:t></w:r></w:p>` + end +
		`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>这是独立的中文摘要正文样例，包含研究背景、研究方法以及相关结论。</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	styles := `<w:styles><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="TOC 1"/><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr></w:style></w:styles>`
	writeDocxEntries(t, path, map[string]string{"word/document.xml": xml, "word/styles.xml": styles})
	return path
}
