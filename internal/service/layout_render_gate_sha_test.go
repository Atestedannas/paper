package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestAttachLayoutAuditReportWithSHABindsFinalBytes(t *testing.T) {
	t.Run("matching_sha_does_not_raise_c24_conflict", func(t *testing.T) {
		res := &workflow.RunResult{}
		report := renderverify.LayoutAuditReport{Passed: true, PageCount: 5, Extractor: "fitz"}
		attachLayoutAuditReportWithSHA(res, report, "final-sha-123")

		if res.VerifyResult.RenderResult == nil || res.VerifyResult.RenderResult.SourceSHA256 != "final-sha-123" {
			t.Fatalf("expected SourceSHA256 bound to final-sha-123, got %+v", res.VerifyResult.RenderResult)
		}
		fc := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: "orig"}, formatcheck.Artifact{SHA256: "tpl"}, "now")
		appendWorkflowPDFEvidence(&fc, res.VerifyResult, "final-sha-123")
		if fc.PDFDiagnostics == nil || fc.PDFDiagnostics.Status != formatcheck.Missing {
			t.Fatalf("expected PDFDiagnostics.Status=missing (not conflict) when SourceSHA matches finalSHA, got %+v", fc.PDFDiagnostics)
		}
		if fc.Checks[23].Status == formatcheck.Conflict {
			t.Fatalf("expected C24 not to be conflict when SourceSHA matches finalSHA, got %+v", fc.Checks[23])
		}
	})

	t.Run("mismatched_sha_still_raises_c24_conflict", func(t *testing.T) {
		res := &workflow.RunResult{
			VerifyResult: verify.Result{},
		}
		report := renderverify.LayoutAuditReport{Passed: true, PageCount: 5, Extractor: "fitz"}
		attachLayoutAuditReportWithSHA(res, report, "old-sha-111")

		fc := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: "orig"}, formatcheck.Artifact{SHA256: "tpl"}, "now")
		appendWorkflowPDFEvidence(&fc, res.VerifyResult, "final-sha-222")
		if fc.PDFDiagnostics == nil || fc.PDFDiagnostics.Status != formatcheck.Conflict {
			t.Fatalf("expected PDFDiagnostics.Status=conflict on SHA mismatch, got %+v", fc.PDFDiagnostics)
		}
		if fc.Checks[23].Status != formatcheck.Conflict {
			t.Fatalf("expected C24 conflict on SHA mismatch, got %+v", fc.Checks[23])
		}
	})
}
