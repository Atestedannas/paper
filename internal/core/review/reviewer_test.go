package review

import (
	"context"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/verify"
)

type fakeClient struct{ response string }

func (f fakeClient) ChatCompletion(string) (string, error) { return f.response, nil }

func TestReviewParsesStrictDecision(t *testing.T) {
	result, err := Review(context.Background(), fakeClient{response: `{"decision":"review_required","issues":[{"code":"role_conflict","severity":"warning","reason":"ambiguous"}],"confidence":0.8}`}, Packet{})
	if err != nil || result.Decision != "review_required" || len(result.Issues) != 1 {
		t.Fatalf("Review() = %#v, %v", result, err)
	}
}

func TestMergeDoesNotDowngradeDeterministicRejection(t *testing.T) {
	base := verify.Result{Passed: false, ComplianceStatus: "rejected", FatalIssues: []verify.Issue{{Kind: "schema", Severity: "fatal"}}}
	merged := Merge(base, Result{Decision: "pass", Confidence: 1})
	if merged.ComplianceStatus != "rejected" || merged.Passed {
		t.Fatalf("Merge downgraded deterministic rejection: %#v", merged)
	}
}

func TestMergeTurnsModelConcernIntoReviewOnlyWhenDeterministicChecksPass(t *testing.T) {
	base := verify.Result{Passed: true, ComplianceStatus: "format_compliant"}
	merged := Merge(base, Result{Decision: "review_required", MissingEvidence: []string{"heading context"}})
	if merged.ComplianceStatus != "review_required" || merged.Passed {
		t.Fatalf("Merge = %#v", merged)
	}
}
