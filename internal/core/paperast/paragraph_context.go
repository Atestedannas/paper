package paperast

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// ParagraphContextKeys fingerprints the previous, current and next nonblank
// body paragraphs. Properties and inserted layout blanks do not affect identity.
// Callers must check uniqueness on both sides; this is evidence, not a stable ID.
func ParagraphContextKeys(nodes []Node) map[int]string {
	var paragraphs []Node
	for _, node := range nodes {
		if node.NodeType == "paragraph" && strings.TrimSpace(node.Text) != "" &&
			(node.SourcePart == "" || node.SourcePart == "word/document.xml") {
			paragraphs = append(paragraphs, node)
		}
	}
	keys := make(map[int]string, len(paragraphs))
	for i, node := range paragraphs {
		h := sha256.New()
		for j := i - 1; j <= i+1; j++ {
			if j < 0 || j >= len(paragraphs) {
				fmt.Fprint(h, "boundary;")
				continue
			}
			text := strings.Join(strings.Fields(paragraphs[j].Text), " ")
			fmt.Fprintf(h, "%d:%s;", len(text), text)
		}
		keys[node.Index] = fmt.Sprintf("%x", h.Sum(nil))
	}
	return keys
}
