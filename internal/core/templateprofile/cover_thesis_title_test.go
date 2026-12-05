package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestCoverThesisTitleRulesUseContentRunsAndNoParagraphGeometry(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.docx")
	writeDocxEntries(t, p, map[string]string{"word/document.xml": `<w:document><w:body><w:p><w:r><w:t>本科毕业论文（设计）</w:t></w:r></w:p><w:p><w:pPr><w:ind w:firstLine="1260"/></w:pPr><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>论文题目：</w:t></w:r><w:r><w:rPr><w:sz w:val="30"/><w:b/></w:rPr><w:t>输电系统建模与控制策略研究</w:t></w:r></w:p><w:p><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>英文题目: </w:t></w:r><w:r><w:rPr><w:sz w:val="30"/><w:b/></w:rPr><w:t>Research on Power Transmission Control</w:t></w:r><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t> </w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(p)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Version != Version {
		t.Errorf("cover profile version=%q, want current evidence schema %q", profile.Version, Version)
	}
	for _, language := range []string{"cn", "en"} {
		rule := profile.CoverThesisTitles[language]
		if rule.Style.FontSizeHalfPt != "30" || !rule.Style.BoldSet || !rule.Style.Bold || rule.Style.FirstLineTwips != "" {
			t.Errorf("CoverThesisTitles[%s]=%+v, want content30/bold without label indent", language, rule)
		}
	}
	if _, found := profile.Styles["cover_title"]; found {
		t.Error("actual title rule leaked into banner cover_title")
	}
}

func TestCoverThesisTitleEmptyAndAdjustableSamplesRemainReview(t *testing.T) {
	p := filepath.Join(t.TempDir(), "review.docx")
	writeDocxEntries(t, p, map[string]string{"word/document.xml": `<w:document><w:body><w:p><w:r><w:t>本科毕业论文（设计）</w:t></w:r></w:p><w:p><w:r><w:t>题目：</w:t></w:r></w:p><w:p><w:r><w:t>论文题名（英文）</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"cn", "en"} {
		rule := profile.CoverThesisTitles[lang]
		if rule.Reason == "" || rule.Style.FontSizeHalfPt != "" {
			t.Errorf("CoverThesisTitles[%s]=%+v, want review without invented size", lang, rule)
		}
	}
}
