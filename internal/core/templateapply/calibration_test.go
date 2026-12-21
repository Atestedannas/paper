package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestDefaultCalibrationTableCoversAllDocumentRoles(t *testing.T) {
	table := DefaultCalibrationTable()
	if table.Version == "" || table.DefaultThreshold != 0.85 {
		t.Fatalf("unexpected default calibration table: %#v", table)
	}
	for _, role := range strings.Split(documentrole.Names, ", ") {
		group := RoleGroupForRole(role)
		if group == "" {
			t.Fatalf("RoleGroupForRole(%q) returned empty string", role)
		}
		if got := ConfidenceThresholdForRole(role); got != 0.85 {
			t.Fatalf("default threshold for %q = %v, want 0.85", role, got)
		}
	}
}

func TestUncalibratedGroupFallsBackToDefaultThreshold(t *testing.T) {
	raw := []byte(`{
  "version": "test-v1",
  "default_threshold": 0.85,
  "role_groups": {
    "body": {"calibrated": false, "threshold": 0.60, "sample_count": 50},
    "heading": {"calibrated": true, "threshold": 0.72, "sample_count": 420}
  }
}`)
	table, err := ParseCalibrationTable(raw)
	if err != nil {
		t.Fatalf("ParseCalibrationTable failed: %v", err)
	}
	if got := ConfidenceThresholdWithTable(table, "body"); got != 0.85 {
		t.Fatalf("uncalibrated body threshold = %v, want fallback 0.85", got)
	}
	if got := ConfidenceThresholdWithTable(table, "heading_1"); got != 0.72 {
		t.Fatalf("calibrated heading_1 threshold = %v, want 0.72", got)
	}
}

func TestBuildRoleFormatPlanWithCalibrationAppliesGroupThreshold(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body":      {FontEastAsia: "宋体", FontSizeHalfPt: "24"},
			"heading_1": {FontEastAsia: "黑体", FontSizeHalfPt: "32"},
		},
		Sections: map[string]templateprofile.SectionRule{},
	}
	table := CalibrationTable{
		Version:          "calibrated-test-v1",
		DefaultThreshold: 0.85,
		RoleGroups: map[string]CalibrationGroup{
			"body":    {Calibrated: true, Threshold: 0.90, SampleCount: 500},
			"heading": {Calibrated: true, Threshold: 0.70, SampleCount: 420},
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:B1", Role: "body", Confidence: 0.88, Trusted: false},
		{NodeID: "p:B2", Role: "body", Confidence: 0.92, Trusted: false},
		{NodeID: "p:H1", Role: "heading_1", Confidence: 0.75, Trusted: false},
	}
	plan := BuildRoleFormatPlanWithCalibration(profile, assignments, table)
	if len(plan) != 3 {
		t.Fatalf("len(plan) = %d, want 3", len(plan))
	}
	if plan[0].Apply || plan[0].Reason != "unknown_or_low_confidence_preserve_original" {
		t.Fatalf("body conf=0.88 < 0.90 should be blocked, got %#v", plan[0])
	}
	if !plan[1].Apply {
		t.Fatalf("body conf=0.92 >= 0.90 should apply, got %#v", plan[1])
	}
	if !plan[2].Apply {
		t.Fatalf("heading_1 conf=0.75 >= 0.70 should apply, got %#v", plan[2])
	}
}
