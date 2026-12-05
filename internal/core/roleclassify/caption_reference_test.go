package roleclassify

import (
	"context"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestCaptionReferenceProseCannotBePromotedByModel(t *testing.T) {
	const text = "图2-9给出了正序和负序的内环电流控制器结构框图。"
	ast := paperast.ExtractDocumentXML(`<w:document><w:body><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`)
	node := ast.Nodes[1]
	client := &recordingRoleClient{responses: []string{`{}`}}
	got, err := ClassifyStructured(context.Background(), client, []paperast.Node{node})
	if err != nil || len(got) != 0 || len(client.prompts) != 0 {
		t.Errorf("ClassifyStructured(%q) = assignments:%v calls:%d error:%v, want no arbitration for explicit reference prose", text, got, len(client.prompts), err)
	}
	merged := Merge([]paperast.Node{node}, []Assignment{{NodeID: node.NodeID, Role: "figure_caption", Confidence: .99}}, .85)
	if got := merged[0]; got.SemanticRole != "body_paragraph" || got.Text != text {
		t.Errorf("Merge(reference prose, figure_caption=.99) = %s/%q, want body_paragraph/%q", got.SemanticRole, got.Text, text)
	}
}
