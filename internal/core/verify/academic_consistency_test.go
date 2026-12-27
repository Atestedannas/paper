package verify

import (
	"context"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAcademicConsistencyCleanPaperHasZeroWarnings(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>关键词：机器学习；格式检查；自动化</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Key words: Machine Learning, Format Check, Automation</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>本文综述了相关研究[1,2]。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1.1 研究背景</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>实验验证了有效性[3]。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[1] 张三. 研究一[J]. 期刊, 2024.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[2] 李四. 研究二[M]. 北京: 出版社, 2023.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[3] 王五. 研究三[D]. 重庆: 大学, 2022.</w:t></w:r></w:p>` +
		`<w:sectPr/></w:body></w:document>`

	path := writeVerifyTestDocx(t, map[string]string{
		"word/document.xml": docXML,
		"word/header1.xml":  `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>重庆大学2026届软件工程专业本科毕业论文</w:t></w:r></w:p></w:hdr>`,
	})
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{KeywordMin: 3, KeywordMax: 5, ReferenceMinCount: 3}}
	result, err := NewVerifierWithTemplateProfile(profile).Verify(context.Background(), path)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	for _, w := range result.Warnings {
		switch w.Kind {
		case "reference_numbering_gap_or_dup", "citation_out_of_range", "reference_uncited", "reference_count_below_minimum",
			"heading_numbering_discontinuity", "keywords_bilingual_count_mismatch", "keywords_count_out_of_range", "header_footer_placeholder_residual":
			t.Errorf("unexpected academic consistency warning on clean paper: %+v", w)
		}
	}
}

func TestAcademicConsistencyDetectsAllIssueKinds(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>关键词：甲；乙；丙；丁</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Key words: Alpha, Beta</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>这里越界引用了[5]和[1]。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1.1 背景</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1.3 跳号小节</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>2 方法</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>2.1.1 跳级小节</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[1] 张三. 研究一[J]. 期刊, 2024.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[3] 李四. 研究三[J]. 期刊, 2023.</w:t></w:r></w:p>` +
		`<w:sectPr/></w:body></w:document>`

	path := writeVerifyTestDocx(t, map[string]string{
		"word/document.xml": docXML,
		"word/header1.xml":  `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>202X届XXX专业本科毕业论文</w:t></w:r></w:p></w:hdr>`,
	})
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{KeywordMin: 3, KeywordMax: 5, ReferenceMinCount: 5}}
	result, err := NewVerifierWithTemplateProfile(profile).Verify(context.Background(), path)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}

	gotKinds := map[string]bool{}
	for _, w := range result.Warnings {
		gotKinds[w.Kind] = true
	}
	for _, want := range []string{
		"reference_numbering_gap_or_dup",
		"reference_count_below_minimum",
		"citation_out_of_range",
		"reference_uncited",
		"heading_numbering_discontinuity",
		"keywords_bilingual_count_mismatch",
		"keywords_count_out_of_range",
		"header_footer_placeholder_residual",
	} {
		if !gotKinds[want] {
			t.Errorf("missing expected warning %q; got warnings=%+v", want, result.Warnings)
		}
	}
}
