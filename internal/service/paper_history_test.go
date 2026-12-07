package service

import "testing"

func TestClassifyPaperHistoryStatus(t *testing.T) {
	cases := map[string]string{
		"checked":           "completed",
		"corrected":         "completed",
		"verified_pass":     "completed",
		"manual_review":     "completed",
		"failed":            "failed",
		"error":             "failed",
		"uploaded":          "processing",
		"queued":            "processing",
		"running":           "processing",
		"parsing":           "processing",
		"repairing":         "processing",
		"verifying":         "processing",
		"processing":        "processing",
		"checking":          "processing",
		"template_selected": "processing",
	}
	for status, want := range cases {
		if got := ClassifyPaperHistoryStatus(status); got != want {
			t.Fatalf("ClassifyPaperHistoryStatus(%q) = %q, want %q", status, got, want)
		}
	}
}

func TestNormalizePaperPagination(t *testing.T) {
	if p, ps := normalizePaperPagination(0, 0); p != 1 || ps != 10 {
		t.Fatalf("normalizePaperPagination(0, 0) = (%d, %d), want (1, 10)", p, ps)
	}
	if p, ps := normalizePaperPagination(3, 500); p != 3 || ps != 100 {
		t.Fatalf("normalizePaperPagination(3, 500) = (%d, %d), want (3, 100)", p, ps)
	}
}
