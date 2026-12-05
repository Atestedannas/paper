package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

// These tiny PDF/PNG artifacts exercise transaction/binding logic, not layout
// or the correctness of an Office engine. The real-source oracle is separate.
type comparisonPaginationRenderer struct {
	calls       int
	mutateFinal bool
}

func (r *comparisonPaginationRenderer) RenderPDF(_ context.Context, source, dir string) (renderverify.PDFArtifact, error) {
	r.calls++
	if err := os.MkdirAll(dir, 0700); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	if r.mutateFinal && r.calls == 3 {
		if err := os.WriteFile(source, []byte("mutated by renderer"), 0600); err != nil {
			return renderverify.PDFArtifact{}, err
		}
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] >>"}
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 5\n0000000000 65535 f \n")
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	path := filepath.Join(dir, "fixture.pdf")
	return renderverify.PDFArtifact{Path: path}, os.WriteFile(path, pdf.Bytes(), 0600)
}

type comparisonPaginationRasterizer struct{}

type comparisonPaginationBlankExtractor struct{ *tocTransactionExtractor }

func (e comparisonPaginationBlankExtractor) ExtractPageTexts(string) ([]string, error) {
	return []string{"Abstract body", ""}, nil
}

func (comparisonPaginationRasterizer) RasterizePDF(_ context.Context, _ string, dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	var result []string
	for i := 1; i <= 2; i++ {
		path := filepath.Join(dir, fmt.Sprintf("page-%d.png", i))
		file, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		err = png.Encode(file, image.NewRGBA(image.Rect(0, 0, 1, 1)))
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		result = append(result, path)
	}
	return result, nil
}

func TestFinalizeTemplateComparisonPaginationCommitsOnlyFinalStableCache(t *testing.T) {
	for _, mode := range []string{"stable", "blank review", "final page drift", "renderer mutation", "missing observation", "missing hyperlink"} {
		t.Run(mode, func(t *testing.T) {
			path, raw, original := tocTransactionFixture(t)
			if mode == "missing hyperlink" {
				raw = strings.Replace(raw, `<w:hyperlink w:anchor="abstract">`, "", 1)
				raw = strings.Replace(raw, `</w:hyperlink>`, "", 1)
				pkg, err := ooxmlpkg.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := pkg.Set("word/document.xml", []byte(raw)); err != nil {
					t.Fatal(err)
				}
				if err := pkg.Write(path); err != nil {
					t.Fatal(err)
				}
				original = tocTransactionRead(t, path)
			}
			frozenPath := filepath.Join(filepath.Dir(path), "frozen.json")
			if err := os.WriteFile(frozenPath, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			frozen, err := comparisonInputArtifact(frozenPath)
			if err != nil {
				t.Fatal(err)
			}
			docx, err := comparisonInputArtifact(path)
			if err != nil {
				t.Fatal(err)
			}
			protectedPath := filepath.Join(filepath.Dir(path), "original.docx")
			if err := os.WriteFile(protectedPath, original, 0600); err != nil {
				t.Fatal(err)
			}
			protected, err := comparisonInputArtifact(protectedPath)
			if err != nil {
				t.Fatal(err)
			}
			reportPath := filepath.Join(filepath.Dir(path), "comparison.json")
			report := &TemplateComparisonReport{Version: "template-comparison-v1", ReportPath: reportPath, Source: protected, Template: protected, Frozen: frozen, FrozenSHA256: frozen.SHA256, Routes: []ComparisonRouteReport{{Route: "inplace", DOCX: docx, GenerationStatus: "generated", PreservationPassed: true, RolePlanPassed: true, RolePlanStatus: "passed", VisualStatus: "pass", HumanReview: "pending"}}}
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(reportPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			renderer := &comparisonPaginationRenderer{mutateFinal: mode == "renderer mutation"}
			extractor := &tocTransactionExtractor{pages: [][]string{{"Abstract\nbody\nI", "1 Introduction\nbody\n3"}}}
			if mode == "final page drift" {
				extractor.pages = [][]string{{"Abstract\nbody\nI", "1 Introduction\nbody\n3"}, {"Abstract\nbody\nI", "1 Introduction\nbody\n3"}, {"Abstract\nbody\nI", "1 Introduction\nbody\n4"}}
			}
			if mode == "missing observation" {
				extractor.mutate = func(e *templateapply.TOCPageEvidence) { e.Observations = e.Observations[:1] }
			}
			var textExtractor renderverify.TextExtractor = extractor
			if mode == "blank review" {
				textExtractor = comparisonPaginationBlankExtractor{extractor}
			}
			updated, err := FinalizeTemplateComparisonPagination(context.Background(), reportPath, renderverify.Options{Renderer: renderer, TextExtractor: textExtractor, Rasterizer: comparisonPaginationRasterizer{}}, "synthetic transaction fixture")
			if err != nil {
				t.Fatal(err)
			}
			route := updated.Routes[0]
			if mode == "stable" || mode == "blank review" {
				if route.Pagination.Status != "verified" || route.Pagination.Verified != 2 || !route.Pagination.CacheOnly || route.RenderedEvidence == nil || len(route.RenderedEvidence.Pages) != 2 || route.VisualStatus != "not_verified" || route.HumanReview != "pending" {
					t.Errorf("FinalizeTemplateComparisonPagination(stable)=%+v, want bound two-page pending review", route)
				}
				if bytes.Equal(original, tocTransactionRead(t, path)) {
					t.Error("FinalizeTemplateComparisonPagination(stable) left stale pages unchanged")
				}
				if mode == "blank review" && (route.MachineRenderStatus != "failed" || route.Render.Passed || route.Status != "needs_review") {
					t.Errorf("FinalizeTemplateComparisonPagination(blank)=%+v, want pagination verified but format acceptance blocked", route)
				}
			} else if !bytes.Equal(original, tocTransactionRead(t, path)) || route.Pagination.Status == "verified" {
				t.Errorf("FinalizeTemplateComparisonPagination(%s) changed original or accepted invalid page evidence: %+v", mode, route.Pagination)
			}
		})
	}
}
