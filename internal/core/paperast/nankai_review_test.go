package paperast

import (
	"os"
	"testing"
)

func TestTextboxAbstractAndDeclarationRoles(t *testing.T) {
	p := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }
	box := `<w:p><w:r><w:pict><w:txbxContent>` + p("页眉，小五") + `</w:txbxContent></w:pict></w:r><w:r><w:t>摘 要</w:t></w:r></w:p>`
	doc := `<w:document><w:body>` + p("本科毕业论文") + p("2026年10月") + p("关于某大学本科生毕业论文（设计）的声明") + p("本人郑重声明，论文由本人独立完成。") + box + p("本研究使用实验方法检验样品，并分析了相关结果。") + p("关键字：样品；分析") + p("Abstract") + `</w:body></w:document>`
	got := ExtractDocumentXML(doc)
	wants := map[string]string{
		"关于某大学本科生毕业论文（设计）的声明": "originality_declaration_title",
		"摘 要": "abstract_title",
		"本研究使用实验方法检验样品，并分析了相关结果。": "abstract_body",
		"关键字：样品；分析":               "keywords_cn",
	}
	for _, n := range got.Nodes {
		if want, ok := wants[n.Text]; ok {
			if n.SemanticRole != want {
				t.Errorf("ExtractDocumentXML(%q) role=%s, want %s", n.Text, n.SemanticRole, want)
			}
			delete(wants, n.Text)
		}
		if n.Text == "页眉，小五" {
			t.Error("text-box instruction entered body paragraph nodes")
		}
	}
	if len(wants) != 0 {
		t.Errorf("ExtractDocumentXML missing expected body text: %v", wants)
	}
}

func TestNankaiHumanReviewedRoles(t *testing.T) {
	path := os.Getenv("PAPER_NANKAI_REVIEW_DOCX")
	if path == "" {
		t.Skip("set PAPER_NANKAI_REVIEW_DOCX to the unmodified official template")
	}
	snapshot, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	wants := map[string]string{"p:5C511D9F": "originality_declaration_title", "p:4C0EFAF0": "abstract_body", "p:76FF9353": "keywords_cn"}
	for _, n := range snapshot.Nodes {
		if want, ok := wants[n.NodeID]; ok {
			if n.SemanticRole != want {
				t.Errorf("Extract(%s) node %s role=%s, want %s", path, n.NodeID, n.SemanticRole, want)
			}
			t.Logf("%s: %s", n.NodeID, n.SemanticRole)
			delete(wants, n.NodeID)
		}
	}
	if len(wants) != 0 {
		t.Errorf("Extract(%s) missing human-reviewed nodes: %v", path, wants)
	}
}
