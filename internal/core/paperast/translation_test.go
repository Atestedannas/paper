package paperast

import "testing"

func TestTranslationAfterReferencesOwnsItsAbstractHeadingsAndCaptions(t *testing.T) {
	texts := []string{"1 绪论", "参考文献", "[1] Author. Research. 2024.", "翻译部分", "英文原文", "Abstract", "This is the translated abstract.", "1 Introduction", "Translation body text.", "Figure 1: Converter topology", "Table 2-1 Parameters", "中文译文", "摘要", "这是一段译文摘要。", "1 引言", "译文正文。"}
	raw := `<w:document><w:body>`
	for _, text := range texts {
		raw += `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	snapshot := ExtractDocumentXML(raw + `</w:body></w:document>`)
	wants := map[int]string{2: "references", 3: "appendix_title", 5: "abstract_en", 6: "abstract_en_body", 7: "heading", 8: "body_paragraph", 9: "figure_caption", 10: "table_caption", 12: "abstract_title", 13: "abstract_body", 14: "heading", 15: "body_paragraph"}
	for i, want := range wants {
		n := snapshot.Nodes[i]
		if n.SemanticRole != want || i >= 3 && n.SectionID != "translation" {
			t.Errorf("ExtractDocumentXML(%q) = %s/%s, want %s in its own section", texts[i], n.SemanticRole, n.SectionID, want)
		}
	}
}

func TestChapterProseAndFigureDiscussionAreNotTitles(t *testing.T) {
	for _, text := range []string{"第四章则是提出新的控制策略，与第一章中介绍的一致。", "图3-11具体描绘了换流站的工作特性范围，其中矩形区域界定了各站的操作界限。", "Figure 1 shows the converter topology.", "Table 2-1 compares the experimental parameters."} {
		s := ExtractDocumentXML(`<w:document><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`)
		if n := s.Nodes[0]; n.SemanticRole != "body_paragraph" {
			t.Errorf("ExtractDocumentXML(%q) = %s, want body_paragraph", text, n.SemanticRole)
		}
	}
}

func TestOriginalTextLabelInsideMainBodyDoesNotOpenTranslation(t *testing.T) {
	raw := `<w:document><w:body>`
	for _, text := range []string{"1 绪论", "英文原文", "这里是在主论文中分析一段英文例子。", "参考文献"} {
		raw += `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	s := ExtractDocumentXML(raw + `</w:body></w:document>`)
	if n := s.Nodes[2]; n.SectionID != "body" || n.SemanticRole != "body_paragraph" {
		t.Errorf("ExtractDocumentXML(main body original-text label)=%s/%s, want body_paragraph/body", n.SemanticRole, n.SectionID)
	}
}

func TestEmptyTOCFieldBoundaryIsNotATextEntry(t *testing.T) {
	raw := `<w:document><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p><w:p w14:paraId="166981B1"><w:pPr><w:pStyle w:val="TOC1"/><w:sectPr><w:type w:val="continuous"/></w:sectPr></w:pPr><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`
	s := ExtractDocumentXML(raw)
	if n := s.Nodes[1]; n.SemanticRole != "blank" || n.Text != "" {
		t.Errorf("ExtractDocumentXML(empty TOC field end)=%s text=%q, want blank structural paragraph without glyph requirements", n.SemanticRole, n.Text)
	}
}
