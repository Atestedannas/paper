package evidence

import (
	"math"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
)

func TestRoleCandidateRequiresContractAndFiniteConfidence(t *testing.T) {
	request := Request{Task: "classify_document_role", Subject: Subject{NodeID: "p:1"}, Evidence: []Item{{EvidenceID: "ev:1"}}}
	for _, tc := range []struct {
		name, role string
		confidence float64
		valid      bool
	}{
		{"content", documentrole.AbstractBody, .95, true},
		{"invented role", "abstract_content_maybe", .95, false},
		{"NaN", documentrole.Body, math.NaN(), false},
		{"infinity", documentrole.Body, math.Inf(1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRoleCandidate(request, CandidateRole{NodeID: "p:1", Role: tc.role, Confidence: tc.confidence, SourceEvidenceIDs: []string{"ev:1"}})
			if (err == nil) != tc.valid {
				t.Errorf("ValidateRoleCandidate(%s,%v)=%v, want valid=%t", tc.role, tc.confidence, err, tc.valid)
			}
		})
	}
}
