package formatcheck

import (
	"strings"
	"testing"
)

func TestDecodeContextRejectsVerdictsAndUnsafeMaterialReferences(t *testing.T) {
	for _, raw := range []string{
		`{"accepted":true}`, `{"checks":[{"id":"C01","status":"pass"}]}`,
		`{"materials":[{"kind":"guide","status":"pass"}]}`,
		`{"materials":[{"kind":"guide","source_url":"file:///secret"}]}`,
		`{"materials":[{"kind":"guide","source_url":"javascript:alert(1)"}]}`,
		`{"materials":[{"kind":"guide","sha256":"fake"}]}`,
		`{"materials":[{"kind":"guide"},{"kind":"guide"}]}`,
		`{"materials":[{"kind":"invented"}]}`, `{} {}`, `null`, `[]`, strings.Repeat("x", 32769),
	} {
		if _, err := DecodeContext(raw); err == nil {
			t.Errorf("DecodeContext(%q) error=nil, want invalid context", raw)
		}
	}
}

func TestDiagnosisNeverInfersAcceptanceFromMetadata(t *testing.T) {
	sha := strings.Repeat("a", 64)
	ctx, err := DecodeContext(`{"target":{"kind":"school","name":"示例大学","department":"工学院","degree":"硕士","year":"2026","language":"zh","stage":"blind_review"},"materials":[{"kind":"guide","source_url":"https://example.edu/guide"},{"kind":"submission_rules","version":"2026"},{"kind":"template","sha256":"` + sha + `"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	report := Diagnose(ctx, Artifact{SHA256: sha}, Artifact{SHA256: sha, Version: "2026"}, "2026-10-25T00:00:00Z")
	if len(report.Checks) != 24 || report.Checks[0].Status != NotVerified || report.Accepted || report.ProductionAccuracyClaim {
		t.Fatalf("Diagnose(metadata)=%+v, want 24 unaccepted checks and unverified latest version", report)
	}
	for _, check := range report.Checks {
		if check.Status == Pass || check.Status == NotApplicable {
			t.Errorf("Diagnose(metadata) check=%+v, want no inferred pass or applicability", check)
		}
	}
	for _, gap := range report.MissingMaterials {
		if gap.Kind == "template" || gap.Kind == "guide" {
			t.Errorf("Diagnose(metadata) missing=%+v, want provided material kept separately as unverified", gap)
		}
	}
	report.AddEvidence("C04", Evidence{ArtifactSHA256: sha, Counts: map[string]int{"pass": 120}})
	if report.Checks[3].Status != NotVerified {
		t.Errorf("AddEvidence(partial pass) status=%s, want not_verified", report.Checks[3].Status)
	}
	report.AddEvidence("C04", Evidence{ArtifactSHA256: sha, Counts: map[string]int{"fail": 1}})
	if report.Checks[3].Status != Fail || report.Accepted {
		t.Errorf("AddEvidence(failed property)=%+v, want C04 fail and no acceptance", report.Checks[3])
	}
}

func TestDiagnosisRetainsMissingScopeAndTemplateConflict(t *testing.T) {
	report := Diagnose(Context{}, Artifact{}, Artifact{}, "now")
	if report.Checks[0].Status != Missing || report.Checks[23].Status != Missing || len(report.MissingMaterials) != 12 {
		t.Fatalf("Diagnose(no materials)=%+v, want missing scope, source and materials", report)
	}
	ctx := Context{Materials: []Material{{Kind: "template", SHA256: strings.Repeat("a", 64)}}}
	report = Diagnose(ctx, Artifact{SHA256: strings.Repeat("c", 64)}, Artifact{SHA256: strings.Repeat("b", 64)}, "now")
	if report.Checks[0].Status != Conflict {
		t.Errorf("Diagnose(template mismatch) C01=%+v, want conflict", report.Checks[0])
	}
}
