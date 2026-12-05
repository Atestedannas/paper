package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/pdfpreflight"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestFinalPDFPreflightDisabledAndUnavailable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "final.docx")
	writeMinimalWorkflowDocx(t, path, "original")
	result := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
	t.Setenv("PDF_PREFLIGHT_ENABLED", "false")
	if err := collectWorkflowFinalPDF(context.Background(), path, &result); err != nil || result.VerifyResult.RenderResult != nil || !result.VerifyResult.Passed {
		t.Fatalf("disabled PDF preflight result=%+v error=%v, want unchanged engineering result", result, err)
	}
	t.Setenv("PDF_PREFLIGHT_ENABLED", "true")
	t.Setenv("PDF_PREFLIGHT_PYTHON", "")
	t.Setenv("LIBREOFFICE_BIN", "")
	if err := collectWorkflowFinalPDF(context.Background(), path, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != workflow.StatusManualReview || result.VerifyResult.Passed || result.VerifyResult.RenderResult == nil || result.VerifyResult.RenderResult.SourceSHA256 == "" {
		t.Fatalf("unavailable PDF preflight=%+v, want explicit review with source binding", result)
	}
	sha, err := pdfpreflight.FileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	report := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: sha}, formatcheck.Artifact{}, "now")
	appendWorkflowPDFEvidence(&report, result.VerifyResult, sha)
	if report.PDFDiagnostics == nil || report.PDFDiagnostics.Status != formatcheck.Missing || report.Accepted {
		t.Fatalf("unavailable PDF diagnosis=%+v, want missing with no acceptance", report.PDFDiagnostics)
	}
}

func TestWorkflowPDFEvidenceChecksFinalBytesAndKeepsPartialScope(t *testing.T) {
	path := writeWorkflowAuditPDF(t)
	sha, err := pdfpreflight.FileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, sourceSHA, pdfSHA string
		changePDF               bool
		want                    formatcheck.Status
	}{
		{"bound observations", "final-docx", sha, false, formatcheck.NotVerified},
		{"old source", "old-docx", sha, false, formatcheck.Conflict},
		{"old PDF report", "final-docx", "old-pdf", false, formatcheck.Conflict},
		{"PDF changed after inspection", "final-docx", sha, true, formatcheck.Conflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := path
			if tc.changePDF {
				current = filepath.Join(t.TempDir(), "changed.pdf")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(current, append(data, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
			}
			inspection := &pdfpreflight.Report{SchemaVersion: pdfpreflight.SchemaVersion, PDFSHA256: tc.pdfSHA, PageCount: 1, Fonts: []pdfpreflight.Font{{Page: 1, FontName: "Helvetica", Kind: "Type1", Embedded: false}}, Images: []pdfpreflight.Image{}, OverflowCandidates: []pdfpreflight.OverflowCandidate{}, Limitations: []string{"not visual acceptance"}, VisualAcceptance: "not_verified"}
			rendered := &renderverify.Result{Enabled: true, SourceSHA256: tc.sourceSHA, PDFSHA256: sha, PDFPath: current, PageCount: 1, PDFPreflight: inspection}
			r := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: "original"}, formatcheck.Artifact{}, "now")
			appendWorkflowPDFEvidence(&r, verify.Result{RenderResult: rendered}, "final-docx")
			if r.PDFDiagnostics == nil || r.PDFDiagnostics.Status != tc.want || r.Accepted || r.ProductionAccuracyClaim {
				t.Fatalf("appendWorkflowPDFEvidence(%s)=%+v, want %s without acceptance", tc.name, r.PDFDiagnostics, tc.want)
			}
			if tc.want == formatcheck.NotVerified {
				if r.PDFDiagnostics.UnembeddedFontResources != 1 || len(r.Checks[9].Evidence) != 1 || r.Checks[9].Status != formatcheck.NotVerified {
					t.Errorf("bound PDF observations=%+v, want unembedded resource visible and C10 partial evidence", r.PDFDiagnostics)
				}
				if r.Checks[9].Evidence[0].SourceSHA256 != "final-docx" || r.Checks[9].Evidence[0].ArtifactSHA256 != sha {
					t.Error("PDF evidence did not bind both DOCX and PDF bytes")
				}
			} else if r.Checks[23].Status != formatcheck.Conflict || len(r.Checks[9].Evidence) != 0 {
				t.Errorf("stale PDF observations accepted: %+v", r.Checks[23])
			}
		})
	}
}

func writeWorkflowAuditPDF(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>"}
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	path := filepath.Join(t.TempDir(), "audit.pdf")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
