package paperast

import "testing"

func TestExtractDocumentXMLPreventsBodyAbstractHijackAndRecognizesAliases(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>中文摘要</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>本文研究了基于机器学习的格式检查方法。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>关键词：机器学习；格式检查</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>摘要是学术论文的核心组成部分，用来概括全文。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Abstract classes in Java cannot be instantiated directly.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>关键词的选取直接影响论文的检索效率。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>摘要：正文内即使带冒号也不得切回摘要节。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>主要参考文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[1] 张三. 研究[J]. 期刊, 2024.</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>谢辞</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>感谢导师的悉心指导。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>附录A</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>图A1 系统总体框图</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>表B.2 参数汇总表</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>附表1 样本分布</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	snap := ExtractDocumentXML(docXML)
	want := []struct {
		text    string
		role    string
		section string
	}{
		{"中文摘要", "abstract_title", "abstract"},
		{"本文研究了基于机器学习的格式检查方法。", "abstract_body", "abstract"},
		{"关键词：机器学习；格式检查", "keywords_cn", "abstract"},
		{"1 绪论", "heading", "body"},
		{"摘要是学术论文的核心组成部分，用来概括全文。", "body_paragraph", "body"},
		{"Abstract classes in Java cannot be instantiated directly.", "body_paragraph", "body"},
		{"关键词的选取直接影响论文的检索效率。", "body_paragraph", "body"},
		{"摘要：正文内即使带冒号也不得切回摘要节。", "body_paragraph", "body"},
		{"主要参考文献", "references_title", "references"},
		{"[1] 张三. 研究[J]. 期刊, 2024.", "references", "references"},
		{"谢辞", "acknowledgements_title", "acknowledgements"},
		{"感谢导师的悉心指导。", "acknowledgements", "acknowledgements"},
		{"附录A", "appendix_title", "appendix"},
		{"图A1 系统总体框图", "figure_caption", "appendix"},
		{"表B.2 参数汇总表", "table_caption", "appendix"},
		{"附表1 样本分布", "table_caption", "appendix"},
	}

	if len(snap.Nodes) < len(want) {
		t.Fatalf("got %d nodes, want at least %d", len(snap.Nodes), len(want))
	}
	for i, tc := range want {
		n := snap.Nodes[i]
		if n.SemanticRole != tc.role || n.SectionID != tc.section {
			t.Errorf("node[%d] %q: got role=%q section=%q, want role=%q section=%q", i, tc.text, n.SemanticRole, n.SectionID, tc.role, tc.section)
		}
	}
}

func TestClassifyEnglishSectionAliases(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"References", "references_title"},
		{"Bibliography", "references_title"},
		{"Acknowledgements", "acknowledgements_title"},
		{"Acknowledgments", "acknowledgements_title"},
	}
	for _, tc := range cases {
		role, _, _, _ := classify("paragraph", tc.text)
		if role != tc.want {
			t.Errorf("classify(%q) = %q, want %q", tc.text, role, tc.want)
		}
	}
}

func TestClassifyUncolonizedAbstractAndKeywordsWithDiscussionGuards(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"摘  要  随着深度学习的发展，论文排版自动化成为趋势。", "abstract_cn"},
		{"中文摘要　本文提出一种确定性格式修复框架。", "abstract_cn"},
		{"ABSTRACT  This thesis studies automated formatting.", "abstract_en"},
		{"ABSTRACT This paper evaluates multi-school templates.", "abstract_en"},
		{"Abstract  This study focuses on OOXML validation.", "abstract_en"},
		{"关键词 人工智能；深度学习", "keywords_cn"},
		{"关键字 深度学习；排版", "keywords_cn"},
		{"Keywords  Deep learning; NLP", "keywords_en"},
		{"Key words AI; Machine Learning", "keywords_en"},
		// 正文讨论句不得被误判为摘要或关键词
		{"摘要是学术论文的核心组成部分，用来概括全文。", "body_paragraph"},
		{"摘要 是学术论文的核心组成部分。", "body_paragraph"},
		{"Abstract classes in Java cannot be instantiated directly.", "body_paragraph"},
		{"关键词的选取直接影响论文的检索效率。", "body_paragraph"},
		{"Keywords are chosen carefully to summarize the study.", "body_paragraph"},
	}
	for _, tc := range cases {
		role, _, _, _ := classify("paragraph", tc.text)
		if role != tc.want {
			t.Errorf("classify(%q) = %q, want %q", tc.text, role, tc.want)
		}
	}
}
