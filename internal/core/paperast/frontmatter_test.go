package paperast

import (
	"os"
	"testing"
)

func TestDeclarationContextOverridesOutline(t *testing.T) {
	p := func(text string) string {
		return `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	doc := `<w:document><w:body>` + p("某某大学") + p("本科毕业论文诚信承诺书") + p("本人郑重承诺，本论文由本人独立完成。") + p("作者签名：") + p("某某大学") + p("毕业论文使用授权声明") + p("本人同意学校保存本论文。") + p("摘要") + p("Contents") + p("1 Introduction") + p("2 使用授权声明研究") + `</w:body></w:document>`
	got := ExtractDocumentXML(doc)
	for i := 0; i < 7; i++ {
		if got.Nodes[i].SemanticRole == "heading" || got.Nodes[i].SectionID == "body" {
			t.Errorf("front matter %q got %s/%s, want protected front matter", got.Nodes[i].Text, got.Nodes[i].SemanticRole, got.Nodes[i].SectionID)
		}
	}
	for _, i := range []int{9, 10} {
		if got.Nodes[i].SemanticRole != "heading" {
			t.Errorf("body %q got %s, want heading", got.Nodes[i].Text, got.Nodes[i].SemanticRole)
		}
	}
	if got.Nodes[8].SemanticRole != "toc_title" {
		t.Errorf("Contents got %s, want toc_title", got.Nodes[8].SemanticRole)
	}
}

func TestDeclarationContextRequiresCorroboration(t *testing.T) {
	p := func(s string) string {
		return `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>` + s + `</w:t></w:r></w:p>`
	}
	for _, tc := range []struct {
		name  string
		texts []string
	}{
		{"title alone", []string{"原创性声明", "普通内容", "摘要"}},
		{"body chapter", []string{"1 绪论", "原创性声明", "本人声明内容", "摘要"}},
		{"no boundary", []string{"诚信承诺书", "本人承诺内容"}},
		{"TOC entry", []string{"Contents", "诚信承诺书", "本人承诺内容", "1 Introduction"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<w:document><w:body>`
			for _, s := range tc.texts {
				raw += p(s)
			}
			raw += `</w:body></w:document>`
			got := ExtractDocumentXML(raw)
			for _, n := range got.Nodes {
				for _, e := range n.Evidence {
					if e == "context:frontmatter_declaration_region" {
						t.Errorf("%s incorrectly protected %q", tc.name, n.Text)
					}
				}
			}
		})
	}
}

func TestPublicDeclarationFrontMatter(t *testing.T) {
	path := os.Getenv("PAPER_FRONTMATTER_DOCX")
	if path == "" {
		t.Skip("set PAPER_FRONTMATTER_DOCX to original Song DOCX")
	}
	snapshot, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{"p:6834F7AD": false, "p:530E8536": false, "p:148D06E4": false, "p:014E10CE": false}
	for _, n := range snapshot.Nodes {
		if _, ok := ids[n.NodeID]; ok {
			ids[n.NodeID] = true
			if n.SemanticRole != "unknown" || n.SectionID != "cover" {
				t.Errorf("%s %q got %s/%s, want unknown/cover", n.NodeID, n.Text, n.SemanticRole, n.SectionID)
			}
			t.Logf("%s %s: %s/%s", n.NodeID, n.Text, n.SemanticRole, n.SectionID)
		}
	}
	for id, seen := range ids {
		if !seen {
			t.Errorf("missing frozen source node %s", id)
		}
	}
}

func TestDeclarationCreditStatementAndSignWords(t *testing.T) {
	p := func(text string) string {
		return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	doc := `<w:document><w:body>` +
		p("学生毕业设计（论文）原创性声明") +
		p("本人以信誉声明：所呈交的毕业设计（论文）是在导师的指导下进行的设计（研究）工作及取得的成果。") +
		p("毕业设计（论文）作者（签字）：") +
		p("作者签字： 导师签字：") +
		p("年 月 日") +
		p("摘 要") +
		`</w:body></w:document>`
	got := ExtractDocumentXML(doc)
	want := []string{
		"originality_declaration_title",
		"originality_declaration",
		"declaration_signature",
		"declaration_signature_dual",
		"declaration_date",
		"abstract_title",
	}
	if len(got.Nodes) != len(want) {
		t.Fatalf("len(nodes) = %d, want %d", len(got.Nodes), len(want))
	}
	for i, w := range want {
		if got.Nodes[i].SemanticRole != w {
			t.Errorf("node[%d] %q role = %q, want %q", i, got.Nodes[i].Text, got.Nodes[i].SemanticRole, w)
		}
	}
}
