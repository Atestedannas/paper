package eval

import "testing"

type decisionQuality struct {
	Scope             string `json:"scope"`
	All               metric `json:"matches_frozen_expectation"`
	ExpectedDeferrals metric `json:"expected_review_decisions"`
}

func (d *decisionQuality) add(expectedAuto, actualAuto, planExists bool) bool {
	matched := planExists && expectedAuto == actualAuto
	d.All.add(matched)
	if !expectedAuto {
		d.ExpectedDeferrals.add(matched)
	}
	return matched
}

func TestDecisionMetricsKeepCorrectDeferralsSeparateFromDocumentPasses(t *testing.T) {
	d := decisionQuality{}
	for _, tc := range []struct{ expected, actual, exists bool }{
		{true, true, true},
		{false, false, true},
		{true, false, true},
		{false, true, true},
		{false, false, false},
	} {
		d.add(tc.expected, tc.actual, tc.exists)
	}
	if d.All.Numerator != 2 || d.All.Denominator != 5 || d.ExpectedDeferrals.Numerator != 1 || d.ExpectedDeferrals.Denominator != 3 {
		t.Errorf("decisionQuality(automatic, correct review, unexpected review, unsafe apply, missing) = %+v, want 2/5 all and 1/3 expected reviews", d)
	}
	if empty := (decisionQuality{}); empty.All.Percent != nil || empty.ExpectedDeferrals.Percent != nil {
		t.Errorf("decisionQuality(empty) = %+v, want null percentages", empty)
	}
	c := corpus{Cases: []fixture{
		{ID: "automatic", Output: []property{{ID: "p", Path: "r/rPr/sz/@val"}}},
		{ID: "correct-review", Output: []property{{ID: "p", Path: "r/rPr/sz/@val"}}},
	}}
	got := summarizeAtoms(c, map[atomKey]bool{{"automatic", "p", "r/rPr/sz/@val"}: true, {"correct-review", "p", "r/rPr/sz/@val"}: true}, map[string]bool{"automatic": true})
	if got.Documents.Numerator != 1 || got.Documents.Denominator != 2 || got.Mandatory.Numerator != 2 || got.AtLeast95Documents || got.AcceptanceEligible {
		t.Errorf("summarizeAtoms(verified formats plus correct review) = %+v, want 1/2 documents, 2/2 atoms and no acceptance", got)
	}
}
