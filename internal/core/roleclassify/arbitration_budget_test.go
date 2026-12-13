package roleclassify

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

type budgetTestRoleClient struct {
	calledIDs []string
}

func (c *budgetTestRoleClient) ChatCompletion(prompt string) (string, error) {
	id := ""
	subject := prompt
	if subIdx := strings.Index(prompt, "Subject:"); subIdx >= 0 {
		subject = prompt[subIdx:]
	}
	if idx := strings.Index(subject, `"node_id":"`); idx >= 0 {
		rest := subject[idx+len(`"node_id":"`):]
		if end := strings.Index(rest, `"`); end > 0 {
			id = rest[:end]
		}
	}
	c.calledIDs = append(c.calledIDs, id)
	return fmt.Sprintf(`{"node_id":%q,"role":"body","confidence":0.95,"source_evidence_ids":["ev:subject"],"uncertainties":[]}`, id), nil
}

func TestClassifyStructuredWithEvidence_BudgetAndUniformSampling(t *testing.T) {
	t.Run("default budget >= 48 covers more than legacy 24 limit", func(t *testing.T) {
		t.Setenv("PAPER_ROLE_ARBITRATION_BUDGET", "")
		if got := roleArbitrationBudget(); got != 48 {
			t.Fatalf("default budget = %d, want 48", got)
		}
	})

	t.Run("custom budget uniformly samples head, middle and tail candidates", func(t *testing.T) {
		t.Setenv("PAPER_ROLE_ARBITRATION_BUDGET", "5")
		nodes := make([]paperast.Node, 30)
		for i := range nodes {
			nodes[i] = paperast.Node{
				NodeID:       fmt.Sprintf("p:N%02d", i),
				NodeType:     "paragraph",
				SourcePart:   "word/document.xml",
				Index:        i,
				SemanticRole: "body",
				Confidence:   0.45, // triggers semantic arbitration (< 0.85)
				Text:         fmt.Sprintf("第 %d 段需要语义仲裁的内容", i),
			}
		}
		client := &budgetTestRoleClient{}
		got, err := ClassifyStructuredWithEvidence(context.Background(), client, nodes, nil)
		if err != nil {
			t.Fatalf("ClassifyStructuredWithEvidence error = %v", err)
		}
		if len(got) != 5 || len(client.calledIDs) != 5 {
			t.Fatalf("expected 5 sampled assignments, got len(got)=%d called=%v", len(got), client.calledIDs)
		}
		if client.calledIDs[0] != "p:N00" || client.calledIDs[4] != "p:N29" {
			t.Fatalf("expected uniform sampling to include both first (p:N00) and last (p:N29), got %v", client.calledIDs)
		}
	})
}
