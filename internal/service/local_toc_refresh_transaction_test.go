package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

// These fakes exercise the production transaction without running an office
// engine. The PDF bytes exist for hashing; page text comes from the extractor.
type tocTransactionRenderer struct {
	t         *testing.T
	target    string
	original  []byte
	calls     int
	onRender  func(context.Context, string, int) error
	checkCopy bool
}

func (r *tocTransactionRenderer) RenderPDF(ctx context.Context, path, dir string) (renderverify.PDFArtifact, error) {
	r.t.Helper()
	pass := r.calls
	r.calls++
	if filepath.Clean(path) == filepath.Clean(r.target) {
		r.t.Fatal("renderer received downloadable target instead of a staging copy")
	}
	if r.checkCopy && !bytes.Equal(tocTransactionRead(r.t, r.target), r.original) {
		r.t.Fatal("target changed before the transaction completed")
	}
	if r.onRender != nil {
		if err := r.onRender(ctx, path, pass); err != nil {
			return renderverify.PDFArtifact{}, err
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	pdf := filepath.Join(dir, "observed.pdf")
	if err := os.WriteFile(pdf, []byte(fmt.Sprintf("%%PDF-1.4\nsynthetic-pass-%d\n", pass)), 0600); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	return renderverify.PDFArtifact{Path: pdf}, nil
}

type tocTransactionExtractor struct {
	pages  [][]string
	calls  int
	mutate func(*templateapply.TOCPageEvidence)
}

var _ tocPaginationObserver = (*tocTransactionExtractor)(nil)

// Synthetic bookmark-start readings for the two controlled fixture anchors.
// Production must supply real engine/bookmark/footer observations; plain text
// extractors deliberately do not satisfy this capability.
func (e *tocTransactionExtractor) ObserveTOCPagination(_ context.Context, docx, pdf string, targets []templateapply.TOCPageCacheTarget) (templateapply.TOCPageEvidence, error) {
	pages, err := e.ExtractPageTexts(pdf)
	if err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	sourceSHA, err := workflowTemplateSHA(docx)
	if err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	pdfSHA, err := workflowTemplateSHA(pdf)
	if err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	evidence := templateapply.TOCPageEvidence{DocumentSHA256: sourceSHA, PDFSHA256: pdfSHA, Engine: "synthetic-bookmark-footer-observer", PageCount: len(pages)}
	for _, target := range targets {
		fixtureHeading := map[string]string{"abstract": "Abstract", "intro": "1 Introduction"}[target.Anchor]
		for physical, page := range pages {
			lines := strings.Split(page, "\n")
			if len(lines) < 3 || lines[0] != fixtureHeading {
				continue
			}
			label := lines[len(lines)-1]
			if !templateapply.ValidTOCPageLabel(label) {
				continue
			}
			evidence.Observations = append(evidence.Observations, templateapply.TOCPageObservation{NodeID: target.NodeID, Anchor: target.Anchor, CachedText: target.CachedText, CachedPage: target.CachedPage, PageLabel: label, PhysicalPage: physical + 1})
		}
	}
	if e.mutate != nil {
		e.mutate(&evidence)
	}
	return evidence, nil
}

func (e *tocTransactionExtractor) ExtractPageTexts(string) ([]string, error) {
	index := e.calls
	e.calls++
	if len(e.pages) == 0 {
		return nil, nil
	}
	if index >= len(e.pages) {
		index = len(e.pages) - 1
	}
	return e.pages[index], nil
}

func tocTransactionFixture(t *testing.T) (string, string, []byte) {
	t.Helper()
	entry := func(id, anchor, title, page string) string {
		return `<w:p w14:paraId="` + id + `"><w:hyperlink w:anchor="` + anchor + `"><w:r><w:t>` + title + `</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF ` + anchor + ` \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>` + page + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	}
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		entry("ABCD0011", "abstract", "Abstract", "VIII") + entry("ABCD0012", "intro", "1 Introduction", "2") +
		`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:p w14:paraId="ABCD0021"><w:bookmarkStart w:id="1" w:name="abstract"/><w:r><w:t>Abstract</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p w14:paraId="ABCD0022"><w:bookmarkStart w:id="2" w:name="intro"/><w:r><w:t>1 Introduction</w:t></w:r><w:bookmarkEnd w:id="2"/></w:p></w:body></w:document>`
	path := filepath.Join(t.TempDir(), "paper.docx")
	writeWorkflowDocxPackage(t, path, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`,
		"word/document.xml":   document,
		"word/media/keep.bin": "protected media bytes",
		"word/header1.xml":    "protected header bytes",
	})
	return path, document, tocTransactionRead(t, path)
}

func tocTransactionRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func tocTransactionPart(t *testing.T, path, name string) string {
	t.Helper()
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	data, ok := pkg.Get(name)
	if !ok {
		t.Fatalf("missing part %s", name)
	}
	return string(data)
}

func tocTransactionAddPart(t *testing.T, path, name string) {
	t.Helper()
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Set(name, []byte("independent mutation"))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
}

func tocTransactionPages(roman, arabic string) []string {
	return []string{"Contents\nAbstract....." + roman + "\n1 Introduction....." + arabic + "\nI",
		"Abstract\nSome abstract text.\n" + roman,
		"1 Introduction\nSome body text.\n" + arabic}
}

func tocTransactionOptions(t *testing.T, renderer *tocTransactionRenderer, pages ...[]string) renderverify.Options {
	t.Helper()
	return renderverify.Options{Enabled: true, Strict: true, OutputDir: t.TempDir(), Renderer: renderer,
		TextExtractor: &tocTransactionExtractor{pages: pages}}
}

func TestLocalTOCTransactionCommitsOnlyAfterStableRender(t *testing.T) {
	path, document, before := tocTransactionFixture(t)
	var stableStage []byte
	renderer := &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
	renderer.onRender = func(_ context.Context, stage string, pass int) error {
		want := document
		if pass > 0 {
			want = strings.Replace(want, `<w:t>VIII</w:t>`, `<w:t>IX</w:t>`, 1)
			want = strings.Replace(want, `<w:t>2</w:t>`, `<w:t>3</w:t>`, 1)
			stableStage = tocTransactionRead(t, stage)
		}
		if got := tocTransactionPart(t, stage, "word/document.xml"); got != want {
			t.Fatalf("pass %d staged document changed beyond observed cache labels", pass)
		}
		return nil
	}
	options := tocTransactionOptions(t, renderer, tocTransactionPages("IX", "3"))
	report, err := refreshLocalTOCWithOptions(context.Background(), path, options)
	if err != nil || !report.Changed || report.Entries != 2 || report.Verified != 2 || report.Reason != "" || len(report.Unverified) != 0 {
		t.Fatalf("stable refresh = %+v, %v; want both Roman/Arabic entries committed", report, err)
	}
	if renderer.calls < 2 {
		t.Fatalf("render calls=%d, want an observation followed by a stability render", renderer.calls)
	}
	if !bytes.Equal(stableStage, tocTransactionRead(t, path)) {
		t.Fatal("committed bytes differ from the stable renderer input, invalidating its SHA binding")
	}
	want := strings.Replace(document, `<w:t>VIII</w:t>`, `<w:t>IX</w:t>`, 1)
	want = strings.Replace(want, `<w:t>2</w:t>`, `<w:t>3</w:t>`, 1)
	if tocTransactionPart(t, path, "word/document.xml") != want {
		t.Fatal("committed XML is not exactly the two observed cache replacements")
	}
	for name, want := range map[string]string{"word/media/keep.bin": "protected media bytes", "word/header1.xml": "protected header bytes"} {
		if tocTransactionPart(t, path, name) != want {
			t.Fatalf("non-document part changed: %s", name)
		}
	}
}

func TestLocalTOCTransactionUnchangedStableIsByteIdentical(t *testing.T) {
	path, _, before := tocTransactionFixture(t)
	renderer := &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
	report, err := refreshLocalTOCWithOptions(context.Background(), path,
		tocTransactionOptions(t, renderer, tocTransactionPages("VIII", "2")))
	if err != nil || report.Changed || report.Entries != 2 || report.Verified != 2 || report.Reason != "" || len(report.Unverified) != 0 {
		t.Fatalf("already stable refresh=%+v, %v", report, err)
	}
	if !bytes.Equal(before, tocTransactionRead(t, path)) {
		t.Fatal("no-op stable refresh rewrote the target")
	}
}

func TestLocalTOCTransactionDiscardsUntrustedOrIncompletePasses(t *testing.T) {
	for _, kind := range []string{"nonconverging", "render error after edit", "empty pages after edit", "missing Roman after edit", "duplicate heading", "missing printed Roman", "unsupported split Roman result", "cancel after edit", "renderer changes foreign part"} {
		t.Run(kind, func(t *testing.T) {
			path, document, before := tocTransactionFixture(t)
			if kind == "unsupported split Roman result" {
				pkg, err := ooxmlpkg.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				pkg.Set("word/document.xml", []byte(strings.Replace(document, `<w:t>VIII</w:t>`, `<w:t>VI</w:t></w:r><w:r><w:t>II</w:t>`, 1)))
				if err := pkg.Write(path); err != nil {
					t.Fatal(err)
				}
				before = tocTransactionRead(t, path)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			renderer := &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
			pages := [][]string{tocTransactionPages("IX", "3")}
			switch kind {
			case "nonconverging":
				pages = append(pages, tocTransactionPages("IX", "4"), tocTransactionPages("IX", "5"))
			case "render error after edit":
				renderer.onRender = func(_ context.Context, _ string, pass int) error {
					if pass == 1 {
						return fmt.Errorf("synthetic second render failure")
					}
					return nil
				}
			case "empty pages after edit":
				pages = append(pages, nil)
			case "missing Roman after edit":
				pages = append(pages, []string{"Contents\nI", "1 Introduction\nSome body text.\n4"})
			case "duplicate heading":
				pages[0] = append(pages[0], "1 Introduction\nOther body text.\n4")
			case "missing printed Roman":
				pages[0][1] = "Abstract\nSome abstract text."
			case "cancel after edit":
				renderer.onRender = func(_ context.Context, _ string, pass int) error {
					if pass == 1 {
						cancel()
					}
					return nil
				}
			case "renderer changes foreign part":
				pages[0] = tocTransactionPages("VIII", "2")
				renderer.onRender = func(_ context.Context, stage string, _ int) error {
					tocTransactionAddPart(t, stage, "word/media/renderer-side-effect.bin")
					return nil
				}
			}
			report, err := refreshLocalTOCWithOptions(ctx, path, tocTransactionOptions(t, renderer, pages...))
			if report.Changed || (err == nil && report.Reason == "") {
				t.Fatalf("untrusted refresh=%+v, %v; want no commit and explicit failure/review", report, err)
			}
			if kind == "unsupported split Roman result" && report.Entries != 2 {
				t.Fatalf("unsupported Roman entry disappeared from denominator: %+v", report)
			}
			if !bytes.Equal(before, tocTransactionRead(t, path)) {
				t.Fatal("failed transaction changed original DOCX bytes")
			}
		})
	}
}

func TestLocalTOCTransactionDoesNotOverwriteConcurrentTargetEdit(t *testing.T) {
	path, _, before := tocTransactionFixture(t)
	var concurrent []byte
	renderer := &tocTransactionRenderer{t: t, target: path, original: before}
	renderer.onRender = func(_ context.Context, _ string, pass int) error {
		if pass == 1 {
			tocTransactionAddPart(t, path, "word/media/concurrent-owner.bin")
			concurrent = tocTransactionRead(t, path)
		}
		return nil
	}
	report, err := refreshLocalTOCWithOptions(context.Background(), path,
		tocTransactionOptions(t, renderer, tocTransactionPages("IX", "3")))
	if len(concurrent) == 0 {
		t.Fatal("test never reached the concurrent edit")
	}
	if report.Changed || (err == nil && report.Reason == "") {
		t.Fatalf("concurrent target refresh=%+v, %v; want refusal to overwrite", report, err)
	}
	if !bytes.Equal(concurrent, tocTransactionRead(t, path)) {
		t.Fatal("transaction overwrote another owner's target edit")
	}
}
