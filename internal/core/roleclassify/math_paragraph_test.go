package roleclassify

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestInlineMathEvidenceCannotBePromotedByModel(t *testing.T) {
	for _, tc := range []struct{ role, evidence string }{
		{role: "body_paragraph", evidence: "ooxml:inline_math_body_prose"},
		{role: "unknown", evidence: "review:inline_math_paragraph"},
	} {
		nodes := []paperast.Node{{NodeID: "p:1", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", Text: "带行内数学的正文或待复核标签", SemanticRole: tc.role, Evidence: []string{tc.evidence}}}
		got := Merge(nodes, []Assignment{{NodeID: "p:1", Role: "heading_1", Confidence: .99}}, .85)
		if got[0].SemanticRole != tc.role {
			t.Errorf("Merge(%s, %s) role=%s, want %s", tc.role, tc.evidence, got[0].SemanticRole, tc.role)
		}
	}
}

func TestInlineMathBodyRetainsMixedEmphasisReview(t *testing.T) {
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body><w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p><w:r><w:rPr><w:i/></w:rPr><w:t>为了保证系统控制的正常运行，</w:t></w:r><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath><w:r><w:rPr><w:i w:val="0"/></w:rPr><w:t>的取值需要满足：</w:t></w:r></w:p></w:body></w:document>`
	path := filepath.Join(t.TempDir(), "inline-math.docx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(document)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := Freeze(snapshot.Nodes)
	if len(assignments) != 2 || assignments[1].Role != "body" || !strings.Contains(assignments[1].ReviewReason, "mixed_body") {
		t.Errorf("Freeze(inline math with mixed italic)=%+v, want body with mixed emphasis review", assignments)
	}
}
