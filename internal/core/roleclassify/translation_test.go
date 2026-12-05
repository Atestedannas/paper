package roleclassify

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestTranslationRemainsInPlanWithoutRegressingIntoReferences(t *testing.T) {
	raw := `<w:document><w:body>`
	for _, text := range []string{"1 绪论", "参考文献", "[1] Author. Research. 2024.", "翻译部分", "英文原文", "Abstract", "Translated abstract text.", "1 Introduction", "Translation body text.", "Figure 1: Topology"} {
		raw += `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	snapshot := paperast.ExtractDocumentXML(raw + `</w:body></w:document>`)
	nodes := EnforceDocumentTree(snapshot.Nodes)
	got := Freeze(nodes)
	if len(got) != 10 {
		t.Fatalf("Freeze(translation) count=%d, want 10 including every review node", len(got))
	}
	for i := 3; i < len(got); i++ {
		if got[i].Role == "unknown" || got[i].Role == "references" || got[i].Trusted || got[i].ReviewReason != "translation_contract_missing_preserve_original" || nodes[i].SectionID != "translation" {
			t.Errorf("Freeze(translation %q)=%+v, section=%s; want distinct recognized role under translation review", nodes[i].Text, got[i], nodes[i].SectionID)
		}
	}
	if got[2].Role != "references" || !got[2].Trusted || got[7].Role != "heading_1" || got[9].Role != "figure_caption" {
		t.Errorf("Freeze(reference then translation)=%+v, want real reference retained and translation heading/caption recognized", got)
	}
}

func TestFrontmatterFormsDoNotOpenMainAcknowledgementsSection(t *testing.T) {
	texts := []string{"毕业论文原创性声明", "本人郑重声明，本论文由本人独立完成。", "致谢", "感谢导师的帮助。", "某大学毕业论文任务书", "任务内容保持原样。", "某大学指导教师评阅书", "教师意见。", "答辩及综合成绩", "成绩记录。", "摘要", "这是主论文摘要。", "1 绪论"}
	wants := []string{"originality_declaration_title", "originality_declaration", "acknowledgements_title", "acknowledgements", "taskbook_title", "taskbook", "review_form_title", "review_form", "defense_results_title", "defense_results", "abstract_title", "abstract_body", "heading_1"}
	raw := `<w:document><w:body>`
	for _, text := range texts {
		raw += `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	s := paperast.ExtractDocumentXML(raw + `</w:body></w:document>`)
	got := Freeze(EnforceDocumentTree(s.Nodes))
	if len(got) != len(wants) {
		t.Fatalf("Freeze(frontmatter forms) count=%d, want %d", len(got), len(wants))
	}
	for i, want := range wants {
		if got[i].Role != want || i < 10 && (got[i].Trusted || got[i].ReviewReason == "") {
			t.Errorf("Freeze(%q)=%+v, want %s with frontmatter protection retained", texts[i], got[i], want)
		}
	}
}
