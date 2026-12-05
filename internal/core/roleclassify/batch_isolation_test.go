package roleclassify

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestStructuredBatchRetainsValidNeighborsOfRejectedCandidate(t *testing.T) {
	for _, response := range []string{
		`not JSON`,
		`{"node_id":"p:other","role":"heading_1","confidence":0.95,"source_evidence_ids":["ev:subject"]}`,
		`{"node_id":"p:2","role":"invented","confidence":0.95,"source_evidence_ids":["ev:subject"]}`,
		`{"node_id":"p:2","role":"heading_1","confidence":0.95,"source_evidence_ids":["invented-evidence"]}`,
	} {
		t.Run(response, func(t *testing.T) {
			client := &recordingRoleClient{responses: []string{
				`{"node_id":"p:1","role":"heading_1","confidence":0.95,"source_evidence_ids":["ev:subject"]}`,
				response,
				`{"node_id":"p:3","role":"heading_2","confidence":0.95,"source_evidence_ids":["ev:subject"]}`,
			}}
			nodes := []paperast.Node{
				{NodeID: "p:1", NodeType: "paragraph", Text: "First ambiguous title", SemanticRole: "body_paragraph", Confidence: .5},
				{NodeID: "p:2", NodeType: "paragraph", Text: "Second ambiguous title", SemanticRole: "body_paragraph", Confidence: .5},
				{NodeID: "p:3", NodeType: "paragraph", Text: "Third ambiguous title", SemanticRole: "body_paragraph", Confidence: .5},
			}
			got, err := ClassifyStructured(context.Background(), client, nodes)
			if err == nil || !strings.Contains(err.Error(), "node=p:2") || len(client.prompts) != 3 || len(got) != 2 {
				t.Fatalf("ClassifyStructured(%q) = %v, %v, calls=%d; want two valid assignments, node-specific error, three calls", response, got, err, len(client.prompts))
			}
			if got[0].NodeID != "p:1" || got[1].NodeID != "p:3" || nodes[1].SemanticRole != "body_paragraph" {
				t.Errorf("ClassifyStructured(%q) = %v, source=%v; want p:1 and p:3 only, unchanged source", response, got, nodes)
			}
		})
	}
}
