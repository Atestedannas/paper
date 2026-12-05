package paperast

import (
	"os"
	"testing"
)

func TestTemplateNotesRequireTemplateContext(t *testing.T) {
	p := func(s string) string { return `<w:p><w:r><w:t>` + s + `</w:t></w:r></w:p>` }
	for _, tc := range []struct{ name, placeholders, want string }{
		{"real prose", "", "abstract_body"},
		{"template", p("Your abstract Your abstract Your abstract") + p("关键词1，关键词2"), "template_note"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			note := "英文摘要正文为小四号Times New Roman，1.5倍行距。"
			xml := `<w:document><w:body>` + p("摘要") + p(note) + tc.placeholders + `</w:body></w:document>`
			found := false
			for _, n := range ExtractDocumentXML(xml).Nodes {
				if n.Text == note {
					found = true
					if n.SemanticRole != tc.want {
						t.Errorf("ExtractDocumentXML(%s) role=%s, want %s", tc.name, n.SemanticRole, tc.want)
					}
				}
			}
			if !found {
				t.Errorf("ExtractDocumentXML(%s) lost note text", tc.name)
			}
		})
	}
}

func TestSEUHumanReviewedRoles(t *testing.T) {
	path := os.Getenv("PAPER_SEU_REVIEW_DOCX")
	if path == "" {
		t.Skip("set PAPER_SEU_REVIEW_DOCX to the unchanged reviewed template")
	}
	s, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"p:54FF566F": "originality_declaration_title", "p:3D971587": "originality_declaration",
		"p:55511D4A": "authorization_declaration_title", "p:700149D0": "ai_tool_declaration_title",
		"p:6C7FAC8E": "declaration_date", "p:0BFC6371": "declaration_signature_dual",
		"p:6C625855": "blank",
		"p:6A0CADDD": "template_note", "p:0376D852": "template_note", "p:3FBFF2DD": "template_note",
		"p:41D4CC8C": "template_note", "p:1BB7DC8C": "template_note",
		"p:68BB071C": "abstract_body", "p:7794977C": "abstract_en_body",
		"p:15D97BE5": "heading", "p:5372CABF": "heading",
		"p:354220AA": "figure_caption", "p:6408815A": "formula_number", "p:35574D3C": "formula_number",
		"p:6643E1E3": "template_note", "p:1BAA393B": "template_example",
		"p:13E3B529": "appendix_title", "p:50EE42BE": "acknowledgements_title",
	}
	for _, n := range s.Nodes {
		if role, found := want[n.NodeID]; found {
			if n.SemanticRole != role {
				t.Errorf("Extract(%s) %s=%s, want %s", path, n.NodeID, n.SemanticRole, role)
			}
			delete(want, n.NodeID)
		}
	}
	if len(want) != 0 {
		t.Errorf("Extract(%s) missing reviewed nodes %v", path, want)
	}
}
