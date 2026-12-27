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

func TestIsLayoutAuditStrictlyBetterRejectsErrorRegression(t *testing.T) {
	warn := func(msg string) renderverify.LayoutDefect {
		return renderverify.LayoutDefect{Severity: renderverify.SeverityWarning, Message: msg}
	}
	errD := func(msg string) renderverify.LayoutDefect {
		return renderverify.LayoutDefect{Severity: renderverify.SeverityError, Message: msg}
	}

	// 消除 2 个 warning 但新增 1 个 error：必须判定为退化（false）
	if isLayoutAuditStrictlyBetter([]renderverify.LayoutDefect{warn("w1"), warn("w2")}, []renderverify.LayoutDefect{errD("e1")}) {
		t.Fatalf("expected regression from warnings to error to be rejected")
	}
	// 消除 1 个 error 且 warning 数量不变：必须判定为变好（true）
	if !isLayoutAuditStrictlyBetter([]renderverify.LayoutDefect{errD("e1"), warn("w1")}, []renderverify.LayoutDefect{warn("w1")}) {
		t.Fatalf("expected removing an error to be strictly better")
	}
	// 纯减少 warning：必须判定为变好（true）
	if !isLayoutAuditStrictlyBetter([]renderverify.LayoutDefect{warn("w1"), warn("w2")}, []renderverify.LayoutDefect{warn("w1")}) {
		t.Fatalf("expected removing a warning to be strictly better")
	}
	// 缺陷持平：不得判定为更优（false）
	if isLayoutAuditStrictlyBetter([]renderverify.LayoutDefect{warn("w1")}, []renderverify.LayoutDefect{warn("w1")}) {
		t.Fatalf("expected equal defect set not to be strictly better")
	}
}
