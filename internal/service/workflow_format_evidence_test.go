package service

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/verify"
)

func TestFormatDiagnosisRejectsStaleAuditAndReportsActualFailures(t *testing.T) {
	sha := strings.Repeat("c", 64)
	for _, tc := range []struct {
		name, auditSHA string
		fatal          bool
		want           formatcheck.Status
	}{
		{"matching partial audit", sha, false, formatcheck.NotVerified},
		{"stale audit", strings.Repeat("d", 64), false, formatcheck.Conflict},
		{"missing binding", "", false, formatcheck.Conflict},
		{"fatal verifier failure", sha, true, formatcheck.Fail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: sha}, formatcheck.Artifact{SHA256: sha}, "now")
			a := workflowRuleAudit{OutputSHA: tc.auditSHA, Entries: []workflowRuleTrace{{RuleID: "layout.numbered_equation_paragraph_split", Verification: "pass"}, {RuleID: "layout.numbered_equation_rendering", Verification: "review"}}}
			result := verify.Result{Passed: !tc.fatal}
			if tc.fatal {
				result.FatalIssues = []verify.Issue{{Kind: "content_changed", Severity: "fatal"}}
			}
			completeWorkflowFormatCompliance(&r, a, result, sha)
			if r.Checks[23].Status != tc.want || r.Accepted || r.ProductionAccuracyClaim {
				t.Errorf("completeWorkflowFormatCompliance(%s) C24=%+v, want %s and no acceptance", tc.name, r.Checks[23], tc.want)
			}
			if tc.want == formatcheck.Conflict {
				if len(r.Checks[10].Evidence) != 0 {
					t.Error("stale audit produced formula observations for current output")
				}
			} else if len(r.Checks[10].Evidence) != 1 || r.Checks[10].Status != formatcheck.NotVerified {
				t.Errorf("formula diagnosis=%+v, want partial real-ID observations and no pass", r.Checks[10])
			}
		})
	}
}
