package pdfpreflight

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pdfFixture(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 4 0 R >>", "<< /Length 0 >>\nstream\n\nendstream"}
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	path := filepath.Join(t.TempDir(), "含中文的PDF.pdf")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func validReport(t *testing.T, path string) Report {
	t.Helper()
	sha, err := FileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	return Report{SchemaVersion: SchemaVersion, PDFSHA256: sha, PageCount: 1, Fonts: []Font{}, Images: []Image{}, OverflowCandidates: []OverflowCandidate{}, Limitations: []string{"machine observations only"}, VisualAcceptance: "not_verified"}
}

func TestDecodeReportRejectsMissingFieldsAndAcceptanceClaims(t *testing.T) {
	for _, raw := range []string{"", `null`, `[]`, `{}`, `{"schema_version":"pdf-preflight-v1","pdf_sha256":"hash","page_count":1,"visual_acceptance":"pass"}`, `{"schema_version":"other","page_count":1}`, `{} {}`} {
		if _, err := decodeReport([]byte(raw)); err == nil {
			t.Errorf("decodeReport(%q) error=nil, want invalid/missing report rejected", raw)
		}
	}
	missingEmbedding := `{"schema_version":"pdf-preflight-v1","pdf_sha256":"hash","page_count":1,"visual_acceptance":"not_verified","fonts":[{"page":1,"font_name":"F1","kind":"Type1"}],"images":[],"overflow_candidates":[],"limitations":["not visual acceptance"]}`
	if _, err := decodeReport([]byte(missingEmbedding)); err == nil {
		t.Error("decodeReport(missing embedded flag) error=nil, want missing observation rejected")
	}
}

func TestValidateForPDFRejectsStaleOrInvalidObservations(t *testing.T) {
	path := pdfFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*Report)
	}{
		{"matching observations", func(*Report) {}},
		{"stale PDF", func(r *Report) { r.PDFSHA256 = strings.Repeat("0", 64) }},
		{"incorrect page count", func(r *Report) { r.PageCount = 2 }},
		{"invented font page", func(r *Report) { r.Fonts = []Font{{Page: 2, FontName: "Helvetica", Kind: "Type1"}} }},
		{"invalid image size", func(r *Report) {
			r.Images = []Image{{Page: 1, WidthPx: 0, HeightPx: 100, BBox: []float64{0, 0, 100, 100}}}
		}},
		{"reversed bounding box", func(r *Report) {
			r.OverflowCandidates = []OverflowCandidate{{Page: 1, Kind: "image", BBox: []float64{20, 0, 10, 20}, PageBBox: []float64{0, 0, 612, 792}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := validReport(t, path)
			tc.change(&r)
			err := r.ValidateForPDF(path)
			if (err == nil) != (tc.name == "matching observations") {
				t.Errorf("ValidateForPDF(%s)=%v, want success only for matching observations", tc.name, err)
			}
		})
	}
}

func TestBoundedOutputLimitsMemoryWithoutInventingSuccess(t *testing.T) {
	output := boundedOutput{limit: 4}
	if n, err := output.Write([]byte("123456")); err != nil || n != 6 || output.String() != "1234" || !output.exceeded {
		t.Errorf("boundedOutput.Write()=(%d,%v,%q,%t), want consumed 6, nil, first 4 bytes and overflow", n, err, output.String(), output.exceeded)
	}
}

func TestBinaryInspectorRequiresConfiguredPythonAndHonorsCancellation(t *testing.T) {
	if _, err := (BinaryInspector{}).Inspect(context.Background(), "unused.pdf"); err == nil {
		t.Error("BinaryInspector.Inspect(no Python) error=nil, want unconfigured error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (BinaryInspector{Python: "unused"}).Inspect(ctx, "unused.pdf"); !errors.Is(err, context.Canceled) {
		t.Errorf("BinaryInspector.Inspect(cancelled)=%v, want context.Canceled", err)
	}
}

func TestBinaryInspectorBundledPython(t *testing.T) {
	python := os.Getenv("PAPER_PDF_PREFLIGHT_PYTHON")
	if python == "" {
		t.Skip("set PAPER_PDF_PREFLIGHT_PYTHON to explicitly selected bundled runtime")
	}
	path := pdfFixture(t)
	report, err := (BinaryInspector{Python: python}).Inspect(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if report.PageCount != 1 || report.VisualAcceptance != "not_verified" || report.PDFSHA256 == "" {
		t.Errorf("BinaryInspector.Inspect(real PDF)=%+v, want bound one-page unaccepted report", report)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeReport(data); err != nil {
		t.Errorf("decodeReport(real inspector output)=%v, want valid contract", err)
	}
}

func TestBinaryInspectorExistingPDF(t *testing.T) {
	python, path := os.Getenv("PAPER_PDF_PREFLIGHT_PYTHON"), os.Getenv("PAPER_PDF_PREFLIGHT_INPUT")
	if python == "" || path == "" {
		t.Skip("set bundled PAPER_PDF_PREFLIGHT_PYTHON and a real PAPER_PDF_PREFLIGHT_INPUT")
	}
	r, err := (BinaryInspector{Python: python}).Inspect(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read-only PDF preflight: pages=%d fonts=%d image_instances=%d overflow_candidates=%d visual_acceptance=%s SHA=%s", r.PageCount, len(r.Fonts), len(r.Images), len(r.OverflowCandidates), r.VisualAcceptance, r.PDFSHA256)
}
