package renderverify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/pdfpreflight"
)

func renderSource(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "paper.docx")
	if err := os.WriteFile(path, []byte("source fixture bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func minimalPDFBytes() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 4 0 R >>", "<< /Length 0 >>\nstream\n\nendstream"}
	offsets := []int{0}
	for index, value := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", index+1, value)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}

type mutationRenderer struct{ sourceMutation bool }

func (r mutationRenderer) RenderPDF(_ context.Context, source, dir string) (PDFArtifact, error) {
	if r.sourceMutation {
		if err := os.WriteFile(source, []byte("changed source"), 0600); err != nil {
			return PDFArtifact{}, err
		}
	}
	path := filepath.Join(dir, "paper.pdf")
	return PDFArtifact{Path: path}, os.WriteFile(path, minimalPDFBytes(), 0600)
}

type preflightFakeInspector struct{ stale, claimPass, mutate bool }

func (i preflightFakeInspector) Inspect(_ context.Context, path string) (pdfpreflight.Report, error) {
	sha, err := pdfpreflight.FileSHA256(path)
	if err != nil {
		return pdfpreflight.Report{}, err
	}
	if i.stale {
		sha = strings.Repeat("0", 64)
	}
	acceptance := "not_verified"
	if i.claimPass {
		acceptance = "pass"
	}
	if i.mutate {
		if err := os.WriteFile(path, append(minimalPDFBytes(), []byte("changed PDF")...), 0600); err != nil {
			return pdfpreflight.Report{}, err
		}
	}
	return pdfpreflight.Report{SchemaVersion: pdfpreflight.SchemaVersion, PDFSHA256: sha, PageCount: 1, VisualAcceptance: acceptance, Fonts: []pdfpreflight.Font{}, Images: []pdfpreflight.Image{}, OverflowCandidates: []pdfpreflight.OverflowCandidate{}, Limitations: []string{"not a human visual check"}}, nil
}

func TestCheckBindsSourceAndPDFWithUnacceptedPreflight(t *testing.T) {
	result, err := Check(context.Background(), renderSource(t), Options{Enabled: true, Renderer: fakeRenderer{}, TextExtractor: fakeExtractor{pages: []string{"body"}}, PDFPreflightInspector: preflightFakeInspector{}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Passed || result.SourceSHA256 == "" || result.PDFSHA256 == "" || result.PDFPreflight == nil || result.PDFPreflight.VisualAcceptance != "not_verified" {
		t.Fatalf("Check(valid preflight)=%+v, want bound machine observations without visual acceptance", result)
	}
}

func TestCheckConfiguredPreflightCannotPassWithoutRenderedPDF(t *testing.T) {
	result, err := Check(context.Background(), renderSource(t), Options{Enabled: true, Renderer: fakeRenderer{err: errors.New("renderer unavailable")}, PDFPreflightInspector: preflightFakeInspector{}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Passed || result.PDFPreflight != nil || len(result.Issues) != 1 || result.Issues[0].Severity != SeverityError {
		t.Errorf("Check(configured preflight, renderer unavailable)=%+v, want explicit unverified failure", result)
	}
}

func TestCheckRejectsRendererSourceMutation(t *testing.T) {
	result, err := Check(context.Background(), renderSource(t), Options{Enabled: true, Renderer: mutationRenderer{sourceMutation: true}, TextExtractor: fakeExtractor{pages: []string{"body"}}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Passed || len(result.Issues) != 1 || result.Issues[0].Kind != "render_source_changed" || result.PDFPreflight != nil {
		t.Errorf("Check(source mutation)=%+v, want fatal source rejection even with non-strict mode", result)
	}
}

func TestCheckRejectsStaleForgedOrMutatingPreflight(t *testing.T) {
	for _, tc := range []struct {
		name      string
		inspector preflightFakeInspector
	}{{"stale report", preflightFakeInspector{stale: true}}, {"unearned visual pass", preflightFakeInspector{claimPass: true}}, {"mutating inspector", preflightFakeInspector{mutate: true}}} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Check(context.Background(), renderSource(t), Options{Enabled: true, Renderer: fakeRenderer{}, TextExtractor: fakeExtractor{pages: []string{"body"}}, PDFPreflightInspector: tc.inspector})
			if err != nil {
				t.Fatal(err)
			}
			if result.Passed || result.PDFPreflight != nil || len(result.Issues) == 0 {
				t.Errorf("Check(%s)=%+v, want rejected observations and no pass", tc.name, result)
			}
		})
	}
}

type mutatingTextExtractor struct{}

func (mutatingTextExtractor) ExtractPageTexts(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, append(data, []byte("changed after preflight")...), 0600); err != nil {
		return nil, err
	}
	return []string{"body"}, nil
}

func TestCheckRechecksPDFWhenExtractionFinishes(t *testing.T) {
	result, err := Check(context.Background(), renderSource(t), Options{Enabled: true, Renderer: fakeRenderer{}, TextExtractor: mutatingTextExtractor{}, PDFPreflightInspector: preflightFakeInspector{}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Passed || result.PDFPreflight != nil || len(result.Issues) != 1 || result.Issues[0].Kind != "render_pdf_changed" {
		t.Errorf("Check(PDF mutated by extractor)=%+v, want stale final PDF evidence rejected", result)
	}
}
