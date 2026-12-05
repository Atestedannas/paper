package paperast

import (
	"os"
	"strings"
	"testing"
)

func TestInlineMathDoesNotTurnBodyProseIntoDisplayFormula(t *testing.T) {
	const inline = `<m:oMath><m:r><m:rPr><m:sty m:val="i"/></m:rPr><m:t>x</m:t></m:r></m:oMath>`
	for _, tc := range []struct {
		name, paragraph, want string
	}{
		{name: "Chinese body sentence", paragraph: `<w:r><w:t>为了保证系统控制的正常运行，</w:t></w:r>` + inline + `<w:r><w:t>的取值需要满足：</w:t></w:r>`, want: "body_paragraph"},
		{name: "English body sentence", paragraph: `<w:r><w:t>The system tracks the reference value </w:t></w:r>` + inline + `<w:r><w:t> during each control cycle.</w:t></w:r>`, want: "body_paragraph"},
		{name: "recognized numbered heading", paragraph: `<w:r><w:t>2.1 基于外部扰动约束，系统稳定性分析</w:t></w:r>` + inline, want: "heading"},
		{name: "body cross-reference", paragraph: `<w:r><w:t>根据图中的系统控制过程，</w:t><w:fldChar w:fldCharType="begin"/><w:instrText> REF target </w:instrText><w:fldChar w:fldCharType="separate"/><w:t>1</w:t><w:fldChar w:fldCharType="end"/></w:r>` + inline + `<w:r><w:t>的取值需要满足：</w:t></w:r>`, want: "body_paragraph"},
		{name: "short label", paragraph: `<w:r><w:t>功率裕度参考值</w:t></w:r>` + inline, want: "unknown"},
		{name: "standalone math without display wrapper", paragraph: inline, want: "formula"},
		{name: "display formula", paragraph: `<m:oMathPara>` + inline + `</m:oMathPara>`, want: "formula"},
		{name: "foreign namespace", paragraph: strings.Replace(inline, `<m:oMath>`, `<m:oMath xmlns:m="urn:foreign">`, 1) + `<w:r><w:t>这是一段普通正文，数学标签属于其他命名空间。</w:t></w:r>`, want: "body_paragraph"},
		{name: "tracked inline prose", paragraph: `<w:ins><w:r><w:t>为了保证系统控制的正常运行，</w:t></w:r>` + inline + `</w:ins>`, want: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body><w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p>` + tc.paragraph + `</w:p></w:body></w:document>`
			nodes := ExtractDocumentXML(document).Nodes
			if len(nodes) != 2 {
				t.Fatalf("ExtractDocumentXML(%s) nodes=%d, want 2", tc.name, len(nodes))
			}
			if nodes[1].SemanticRole != tc.want || nodes[1].SectionID != "body" {
				t.Errorf("ExtractDocumentXML(%s) role/section=%s/%s, want %s/body", tc.name, nodes[1].SemanticRole, nodes[1].SectionID, tc.want)
			}
		})
	}
}

func TestInlineMathOutsideBodyRequiresReview(t *testing.T) {
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body><w:p><w:r><w:t>这段文字尚未建立正文区段，</w:t></w:r><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath><w:r><w:t>不得自动套用正文格式。</w:t></w:r></w:p></w:body></w:document>`
	node := ExtractDocumentXML(document).Nodes[0]
	if node.SemanticRole != "unknown" {
		t.Errorf("ExtractDocumentXML(inline math outside body) role=%s, want unknown", node.SemanticRole)
	}
}

func TestLocalInlineMathBodyRoles(t *testing.T) {
	path := os.Getenv("PAPER_INLINE_MATH_DOCX")
	if path == "" {
		t.Skip("set PAPER_INLINE_MATH_DOCX to the local Song development paper")
	}
	snapshot, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"p:5C4BBCC9": "unknown"}
	for _, id := range strings.Fields(`3DF1856E 094C5555 3F24F602 5365FE13 4A694EFF 07561394 38D9121B 7AA76A56 6743C12C 798F3565 6E759042 38DF0B05 75E8086C 0B2EDD65 44DD68C3 58E01231 26946AD0 75AFAB71 1F1AD85D 088568CD 5F43F58B 59D75602 73D68235 039107AA 02D8CC0F 53C722D0`) {
		expected["p:"+id] = "body_paragraph"
	}
	formulas, checked := 0, 0
	for _, node := range snapshot.Nodes {
		if node.SourcePart != "word/document.xml" {
			continue
		}
		if node.SemanticRole == "formula" {
			formulas++
		}
		if want, ok := expected[node.NodeID]; ok {
			checked++
			if node.SemanticRole != want || node.SectionID != "body" {
				t.Errorf("Extract(%q) node %s role/section=%s/%s, want %s/body", path, node.NodeID, node.SemanticRole, node.SectionID, want)
			}
		}
	}
	if formulas != 46 || checked != len(expected) {
		t.Errorf("Extract(%q) formulas/checked=%d/%d, want 46/%d", path, formulas, checked, len(expected))
	}
}
