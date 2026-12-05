package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

type tocTextOnlyGuardExtractor struct {
	pages []string
	calls int
}

func (e *tocTextOnlyGuardExtractor) ExtractPageTexts(string) ([]string, error) {
	e.calls++
	return e.pages, nil
}

func TestTOCPaginationEvidenceGuardRejectsTextOnlyBeforeRendering(t *testing.T) {
	for _, kind := range []string{"body_numeric_tail", "body_roman_word", "stale_display_title"} {
		t.Run(kind, func(t *testing.T) {
			path, document, _ := tocTransactionFixture(t)
			pages := []string{"Abstract\nNo footer is printed here.\n99", "1 Introduction\nBody.\n3"}
			if kind == "body_roman_word" {
				pages[0] = "Abstract\nNo footer is printed here.\nmix"
			}
			if kind == "stale_display_title" {
				pkg, err := ooxmlpkg.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				pkg.Set("word/document.xml", []byte(strings.Replace(document, `<w:t>Abstract</w:t>`, `<w:t>2 Methods</w:t>`, 1)))
				if err := pkg.Write(path); err != nil {
					t.Fatal(err)
				}
				pages = []string{"Abstract\nActual bookmark target.\nIX", "1 Introduction\nBody.\n3", "2 Methods\nUnrelated target.\n7"}
			}
			before := tocTransactionRead(t, path)
			renderer := &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
			extractor := &tocTextOnlyGuardExtractor{pages: pages}
			options := tocTransactionOptions(t, renderer)
			options.TextExtractor = extractor
			report, err := refreshLocalTOCWithOptions(context.Background(), path, options)
			if err != nil || report.Changed || report.Entries != 2 || report.Verified != 0 || len(report.Unverified) != 2 || report.Reason == "" {
				t.Errorf("refreshLocalTOCWithOptions(text-only %s) = %+v, err=%v, want two unverified entries without changes", kind, report, err)
			}
			if renderer.calls != 0 || extractor.calls != 0 {
				t.Errorf("refreshLocalTOCWithOptions(text-only %s) renderer/extractor calls = %d/%d, want 0/0", kind, renderer.calls, extractor.calls)
			}
			if !bytes.Equal(before, tocTransactionRead(t, path)) {
				t.Errorf("refreshLocalTOCWithOptions(text-only %s) changed source bytes, want exact preservation", kind)
			}
		})
	}
}

func TestTOCPaginationEvidenceGuardRejectsInvalidWholeCohort(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*templateapply.TOCPageEvidence)
	}{
		{name: "missing_entry", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations = e.Observations[:1] }},
		{name: "extra_entry", mutate: func(e *templateapply.TOCPageEvidence) {
			extra := e.Observations[0]
			extra.NodeID = "p:FFFF0099"
			e.Observations = append(e.Observations, extra)
		}},
		{name: "duplicate_entry", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations = append(e.Observations, e.Observations[0]) }},
		{name: "wrong_anchor", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].Anchor = "intro" }},
		{name: "wrong_cached_text", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].CachedText = "2 Methods VIII" }},
		{name: "wrong_cached_page", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].CachedPage = "VII" }},
		{name: "wrong_document_sha", mutate: func(e *templateapply.TOCPageEvidence) { e.DocumentSHA256 = strings.Repeat("0", 64) }},
		{name: "wrong_pdf_sha", mutate: func(e *templateapply.TOCPageEvidence) { e.PDFSHA256 = strings.Repeat("0", 64) }},
		{name: "empty_engine", mutate: func(e *templateapply.TOCPageEvidence) { e.Engine = " " }},
		{name: "no_pages", mutate: func(e *templateapply.TOCPageEvidence) { e.PageCount = 0 }},
		{name: "empty_label", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].PageLabel = "" }},
		{name: "zero_label", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].PageLabel = "0" }},
		{name: "noncanonical_roman", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].PageLabel = "IIII" }},
		{name: "physical_page_zero", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].PhysicalPage = 0 }},
		{name: "physical_page_outside_pdf", mutate: func(e *templateapply.TOCPageEvidence) { e.Observations[0].PhysicalPage = e.PageCount + 1 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _, before := tocTransactionFixture(t)
			renderer := &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
			options := tocTransactionOptions(t, renderer, tocTransactionPages("IX", "3"))
			options.TextExtractor.(*tocTransactionExtractor).mutate = tt.mutate
			report, err := refreshLocalTOCWithOptions(context.Background(), path, options)
			if report.Changed || report.Verified != 0 || report.Entries != 2 || (err == nil && report.Reason == "") {
				t.Errorf("refreshLocalTOCWithOptions(%s) = %+v, err=%v, want whole-cohort refusal without verified or changed entries", tt.name, report, err)
			}
			if renderer.calls != 1 {
				t.Errorf("refreshLocalTOCWithOptions(%s) render calls = %d, want exactly one before invalid evidence is rejected", tt.name, renderer.calls)
			}
			if !bytes.Equal(before, tocTransactionRead(t, path)) {
				t.Errorf("refreshLocalTOCWithOptions(%s) changed source bytes, want exact preservation", tt.name)
			}
		})
	}
}

func TestTOCPaginationEvidenceGuardDiscardsStagedChangesAfterInvalidSecondObservation(t *testing.T) {
	for _, kind := range []string{"missing_entry", "wrong_pdf_sha"} {
		t.Run(kind, func(t *testing.T) {
			path, _, before := tocTransactionFixture(t)
			renderer := &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
			options := tocTransactionOptions(t, renderer, tocTransactionPages("IX", "3"))
			observations := 0
			options.TextExtractor.(*tocTransactionExtractor).mutate = func(e *templateapply.TOCPageEvidence) {
				observations++
				if observations != 2 {
					return
				}
				if kind == "missing_entry" {
					e.Observations = e.Observations[:1]
				} else {
					e.PDFSHA256 = strings.Repeat("0", 64)
				}
			}
			report, err := refreshLocalTOCWithOptions(context.Background(), path, options)
			if observations != 2 || renderer.calls != 2 || report.Changed || report.Verified != 0 || (err == nil && report.Reason == "") {
				t.Errorf("refreshLocalTOCWithOptions(second observation %s) = %+v, err=%v, renders/observations=%d/%d, want no commit after exactly two passes", kind, report, err, renderer.calls, observations)
			}
			if !bytes.Equal(before, tocTransactionRead(t, path)) {
				t.Errorf("refreshLocalTOCWithOptions(second observation %s) installed staged cache edits, want original bytes", kind)
			}
		})
	}
}

func TestTOCPaginationEvidenceGuardRealDefaultLeaves51EntriesForReview(t *testing.T) {
	input := os.Getenv("PAPER_TOC_DEFAULT_GUARD_INPUT")
	if input == "" {
		t.Skip("set PAPER_TOC_DEFAULT_GUARD_INPUT to the actual 51-entry HEBTU candidate")
	}
	source, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "actual-candidate.docx")
	if err := os.WriteFile(path, source, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCAL_TOC_REFRESH_ENABLED", "true")
	t.Setenv("LOCAL_TOC_BOOKMARK_PDF_ENABLED", "false")
	// An attempted engine/extractor launch would fail this test, without
	// starting an installed office application or writing the source candidate.
	t.Setenv("LIBREOFFICE_BIN", filepath.Join(t.TempDir(), "must-not-start-office.exe"))
	t.Setenv("PDF_TEXT_PYTHON", filepath.Join(t.TempDir(), "must-not-start-python.exe"))
	report, err := refreshLocalTOC(context.Background(), path)
	if err != nil || report.Changed || report.Entries != 51 || report.Verified != 0 || len(report.Unverified) != 51 || !strings.Contains(report.Reason, "text-only") {
		t.Errorf("refreshLocalTOC(actual HEBTU default) = %+v, err=%v, want all 51 entries explicitly unverified before engine launch", report, err)
	}
	if !bytes.Equal(source, tocTransactionRead(t, path)) || !bytes.Equal(source, tocTransactionRead(t, input)) {
		t.Error("refreshLocalTOC(actual HEBTU default) changed candidate/source bytes, want exact preservation")
	}
	t.Logf("actual HEBTU source=%s sha256=%x entries=%d verified=%d unverified=%d; default renderer/extractor never launched", input, sha256.Sum256(source), report.Entries, report.Verified, len(report.Unverified))
}
