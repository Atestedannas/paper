package paperast

import (
	"os"
	"strings"
	"testing"
)

// The user's private positive sample is opt-in and never added to the public corpus.
func TestLocalCQIEPositiveRoles(t *testing.T) {
	path := os.Getenv("PAPER_CQIE_POSITIVE_DOCX")
	if path == "" {
		t.Skip("set PAPER_CQIE_POSITIVE_DOCX to the converted local positive sample")
	}
	snapshot, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	toc, linked, headings, prose := 0, 0, 0, 0
	backmatter := map[string]bool{}
	for _, node := range snapshot.Nodes {
		if node.SemanticRole == "toc_entry" {
			toc++
			if node.LogicalLevel > 0 {
				linked++
			}
			if len(node.HyperlinkAnchors) == 1 && (node.HyperlinkAnchors[0] == "__RefHeading___Toc14716" || node.HyperlinkAnchors[0] == "__RefHeading___Toc2984") {
				anchor := node.HyperlinkAnchors[0]
				if node.TOCFieldID == 0 || node.LogicalLevel != 1 || node.TOCTarget == nil || node.TOCTarget.State != "resolved" || !strings.Contains(strings.Join(node.Evidence, ","), "toc:unique_bookmark_target_native_outline") {
					t.Errorf("Extract(local positive) native TOC backmatter %s = level%d/target%+v/evidence%v, want unique resolved native-outline level1", anchor, node.LogicalLevel, node.TOCTarget, node.Evidence)
				}
				if backmatter[anchor] {
					t.Errorf("Extract(local positive) native TOC backmatter %s repeats, want one field result row", anchor)
				}
				backmatter[anchor] = true
			}
		}
		if node.SemanticRole == "heading" {
			headings++
		}
		if strings.Contains(strings.Join(node.Evidence, ","), "conflict:outline_with_prose_sentences") {
			prose++
			if node.SemanticRole != "unknown" {
				t.Errorf("Extract(local positive) prose %q role=%s, want unknown", node.Text, node.SemanticRole)
			}
		}
	}
	if len(backmatter) != 2 {
		t.Errorf("Extract(local positive) resolved native backmatter targets = %v, want both original reference/acknowledgements anchors", backmatter)
	}
	if toc != 61 || linked != 61 || headings != 59 || prose != 3 {
		t.Errorf("Extract(local positive) toc/linked/headings/prose=%d/%d/%d/%d, want 61/61/59/3", toc, linked, headings, prose)
	}
}

func TestTOCFieldProtectsNonstandardStyles(t *testing.T) {
	for _, title := range []string{"目录", "Contents"} {
		t.Run(title, func(t *testing.T) {
			doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>` + title + `</w:t></w:r></w:p>` +
				`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TO</w:instrText></w:r><w:r><w:instrText>C \o "1-3" </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
				`<w:p><w:pPr><w:pStyle w:val="WPSOffice1"/></w:pPr><w:hyperlink w:anchor="chapter"><w:r><w:t>1 Introduction</w:t><w:tab/><w:fldChar w:fldCharType="begin"/><w:instrText> PAGEREF chapter </w:instrText><w:fldChar w:fldCharType="separate"/><w:t>1</w:t><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
				`<w:p><w:r><w:t>References</w:t><w:tab/><w:t>9</w:t></w:r></w:p>` +
				`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
				`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter"/><w:r><w:t>1 Introduction</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
				`</w:body></w:document>`
			got := ExtractDocumentXML(doc)
			for _, i := range []int{2, 3} {
				if got.Nodes[i].SemanticRole != "toc_entry" || got.Nodes[i].SectionID != "toc" {
					t.Errorf("ExtractDocumentXML(%s) node %d = %s/%s, want toc_entry/toc", title, i, got.Nodes[i].SemanticRole, got.Nodes[i].SectionID)
				}
			}
			if got.Nodes[2].LogicalLevel != 1 || got.Nodes[5].SemanticRole != "heading" || got.Nodes[5].SectionID != "body" {
				t.Errorf("ExtractDocumentXML(%s) entry level/body = %d/%s/%s, want 1/heading/body", title, got.Nodes[2].LogicalLevel, got.Nodes[5].SemanticRole, got.Nodes[5].SectionID)
			}
		})
	}
}

func TestOutlineWithSentenceEvidenceIsNotRepairedAsHeading(t *testing.T) {
	for _, text := range []string{
		"Vue是用于创建用户界面的JavaScript框架。是基于HTML、CSS和标准JavaScript，并提供了一组基于组件的编程模型。",
		"由于该系统涉及到学生的住宿信息和个人资料，因此必须具有高度的安全性。系统需要保证数据的机密性、完整性和可用性。",
	} {
		doc := `<w:document><w:body><w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p><w:pPr><w:outlineLvl w:val="1"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`
		got := ExtractDocumentXML(doc).Nodes[1]
		if got.SemanticRole != "unknown" || !strings.Contains(strings.Join(got.Evidence, ","), "conflict:") {
			t.Errorf("ExtractDocumentXML(%q)=%s %v, want unknown with conflict", text, got.SemanticRole, got.Evidence)
		}
	}
}

func TestTOCFieldBoundariesRemainConservative(t *testing.T) {
	const begin = `<w:r><w:fldChar w:fldCharType="begin"/><w:instrText>TOC</w:instrText><w:fldChar w:fldCharType="separate"/></w:r>`
	const end = `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	const text = `<w:r><w:t>1 Methods</w:t></w:r>`
	for _, tc := range []struct{ name, body, role string }{
		{"closed", `<w:p>` + begin + text + end + `</w:p>`, "toc_entry"},
		{"unclosed", `<w:p>` + begin + text + `</w:p>`, "unknown"},
		{"mixed paragraph", `<w:p>` + begin + text + end + text + `</w:p>`, "unknown"},
		{"different field", `<w:p>` + strings.Replace(begin, ">TOC<", ">REF chapter<", 1) + text + end + `</w:p>`, "heading"},
		{"foreign namespace", `<w:p>` + strings.ReplaceAll(strings.ReplaceAll(begin, "w:fldChar", "x:fldChar"), "w:instrText", "x:instrText") + text + end + `</w:p>`, "heading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:x="urn:unrelated"><w:body>` + tc.body + `<w:p><w:r><w:t>2 Results</w:t></w:r></w:p></w:body></w:document>`
			nodes := ExtractDocumentXML(doc).Nodes
			if nodes[0].SemanticRole != tc.role {
				t.Errorf("ExtractDocumentXML(%s) role=%s, want %s", tc.name, nodes[0].SemanticRole, tc.role)
			}
			wantNext := "heading"
			if tc.name == "unclosed" {
				wantNext = "unknown"
			}
			if nodes[1].SemanticRole != wantNext {
				t.Errorf("ExtractDocumentXML(%s) next=%s, want %s", tc.name, nodes[1].SemanticRole, wantNext)
			}
		})
	}
}
