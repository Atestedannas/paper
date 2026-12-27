package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

type tocRefreshReport struct {
	Changed                         bool
	Entries, Verified, PageCount    int
	Reason                          string
	Unverified                      []string
	ObservedSourceSHA256, PDFSHA256 string
}

// A pagination observer must locate each actual bookmark start and its printed
// page label in the rendered artifact. Searching for the cached display title
// or treating the last text line as a footer cannot provide this evidence.
type tocPaginationObserver interface {
	ObserveTOCPagination(context.Context, string, string, []templateapply.TOCPageCacheTarget) (templateapply.TOCPageEvidence, error)
}

func hasLocalLibreOfficeBinary() bool {
	if b := strings.TrimSpace(os.Getenv("LIBREOFFICE_BIN")); b != "" {
		if _, err := os.Stat(b); err == nil {
			return true
		}
	}
	for _, name := range []string{"soffice", "libreoffice"} {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
	}
	if runtime.GOOS == "windows" {
		p := filepath.Join(os.Getenv("ProgramFiles"), "LibreOffice", "program", "soffice.com")
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

var (
	tocPythonOnce   sync.Once
	tocPythonCached string
)

func resolveTOCPythonBinary(ctx context.Context) string {
	if explicit := strings.TrimSpace(os.Getenv("PDF_TEXT_PYTHON")); explicit != "" {
		return explicit
	}
	tocPythonOnce.Do(func() {
		candidates := collectTOCPythonCandidates()
		probeBase := context.Background()
		probes := []string{
			"import pymupdf; assert hasattr(pymupdf, 'open')",
			"import fitz; assert hasattr(fitz, 'open')",
			"import pypdf",
		}
		for _, code := range probes {
			for _, bin := range candidates {
				if pythonProbeCode(probeBase, bin, code) {
					tocPythonCached = bin
					return
				}
			}
		}
		if len(candidates) > 0 {
			tocPythonCached = candidates[0]
			return
		}
		tocPythonCached = "python"
	})
	if tocPythonCached != "" {
		return tocPythonCached
	}
	return "python"
}

func collectTOCPythonCandidates() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := p
		if runtime.GOOS == "windows" {
			key = strings.ToLower(p)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, p)
	}
	if preflight := strings.TrimSpace(os.Getenv("PDF_PREFLIGHT_PYTHON")); preflight != "" {
		add(preflight)
	}
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python.exe"}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		for _, name := range names {
			cand := filepath.Join(dir, name)
			if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(cand), `\windowsapps\python`) {
				continue
			}
			info, err := os.Stat(cand)
			if err != nil || info.IsDir() {
				continue
			}
			add(cand)
		}
	}
	add("python")
	return out
}

func pythonProbeCode(parent context.Context, binary, code string) bool {
	if parent == nil {
		parent = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binary, "-c", code)
	return cmd.Run() == nil
}

func refreshLocalTOC(ctx context.Context, path string) (tocRefreshReport, error) {
	binary := resolveTOCPythonBinary(ctx)
	options := renderverify.Options{
		Enabled:  !strings.EqualFold(strings.TrimSpace(os.Getenv("LOCAL_TOC_REFRESH_ENABLED")), "false"),
		Renderer: renderverify.LibreOfficeRenderer{}, TextExtractor: renderverify.PythonPDFTextExtractor{Binary: binary},
	}
	bookmarkEnv := strings.TrimSpace(os.Getenv("LOCAL_TOC_BOOKMARK_PDF_ENABLED"))
	if strings.EqualFold(bookmarkEnv, "true") || (!strings.EqualFold(bookmarkEnv, "false") && hasLocalLibreOfficeBinary()) {
		options.Renderer = renderverify.LibreOfficeRenderer{BookmarkDestinations: true}
		options.TextExtractor = humanParityFitzTOCExtractor{binary: binary}
	}
	return refreshLocalTOCWithOptions(ctx, path, options)
}

func refreshHumanParityTOCAndPageCount(ctx context.Context, path string) (tocRefreshReport, error) {
	binary := resolveTOCPythonBinary(ctx)
	options := renderverify.Options{
		Enabled:       true,
		Renderer:      renderverify.LibreOfficeRenderer{BookmarkDestinations: true},
		TextExtractor: humanParityFitzTOCExtractor{binary: binary},
	}
	return refreshLocalTOCWithOptions(ctx, path, options)
}

// Work on an owned copy; only a stable, completely verified pagination pass
// may replace the downloadable file, after checking that its owner did not edit it.
func refreshLocalTOCWithOptions(ctx context.Context, path string, options renderverify.Options) (tocRefreshReport, error) {
	report := tocRefreshReport{}
	if ctx == nil {
		return report, fmt.Errorf("TOC pagination context is nil")
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	original, err := os.ReadFile(path)
	if err != nil {
		return report, fmt.Errorf("read TOC candidate: %w", err)
	}
	originalHash := sha256.Sum256(original)
	originalSHA := hex.EncodeToString(originalHash[:])
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return report, err
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		return report, fmt.Errorf("missing word/document.xml for TOC pagination")
	}
	targets, err := templateapply.InspectTOCPageCaches(string(document))
	if err != nil {
		return report, err
	}
	report.Entries = len(targets)
	if len(targets) == 0 {
		if strings.Contains(string(document), "TOC") {
			report.Reason = "TOC cache structure is not supported for automatic page refresh"
			report.Unverified = []string{"unsupported_toc_cache_structure"}
		}
		return report, nil
	}
	if !options.Enabled {
		report.Reason = "local pagination disabled"
		return report, nil
	}
	for _, target := range targets {
		if target.ReviewReason != "" {
			report.Unverified = append(report.Unverified, target.NodeID+": "+target.ReviewReason)
		}
	}
	if len(report.Unverified) > 0 {
		report.Reason = "some linked TOC cache targets require review"
		return report, nil
	}
	observer, supported := options.TextExtractor.(tocPaginationObserver)
	if !supported {
		report.Reason = "bookmark-start and printed-footer pagination evidence is unavailable; text-only PDF extraction cannot authorize a TOC page edit"
		for _, target := range targets {
			report.Unverified = append(report.Unverified, target.NodeID+": bookmark_and_printed_footer_evidence_required")
		}
		return report, nil
	}
	if options.Renderer == nil || options.TextExtractor == nil {
		return report, fmt.Errorf("TOC pagination renderer and text extractor are required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return report, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".paper-toc-refresh-")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(dir)
	stage := filepath.Join(dir, "candidate.docx")
	if err := os.WriteFile(stage, original, info.Mode().Perm()); err != nil {
		return report, err
	}
	ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	stagedChange := false
	for pass := 0; pass < 3; pass++ {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		sourceSHA, err := workflowTemplateSHA(stage)
		if err != nil {
			return report, err
		}
		outputDir := filepath.Join(dir, strconv.Itoa(pass))
		if err := os.MkdirAll(outputDir, 0700); err != nil {
			return report, err
		}
		artifact, err := options.Renderer.RenderPDF(ctx, stage, outputDir)
		if err != nil {
			return report, fmt.Errorf("render TOC pagination: %w", err)
		}
		pdfSHA, err := workflowTemplateSHA(artifact.Path)
		if err != nil {
			return report, fmt.Errorf("hash rendered TOC PDF: %w", err)
		}
		evidence, err := observer.ObserveTOCPagination(ctx, stage, artifact.Path, targets)
		if err != nil {
			for _, target := range targets {
				report.Unverified = append(report.Unverified, target.NodeID+": pagination_observation_unavailable")
			}
			return report, err
		}
		if err := ctx.Err(); err != nil {
			return report, err
		}
		afterSourceSHA, err := workflowTemplateSHA(stage)
		if err != nil {
			return report, err
		}
		afterPDFSHA, err := workflowTemplateSHA(artifact.Path)
		if err != nil {
			return report, err
		}
		if sourceSHA != afterSourceSHA || pdfSHA != afterPDFSHA {
			return report, fmt.Errorf("TOC renderer or extractor changed its input artifact")
		}
		if evidence.DocumentSHA256 != sourceSHA || evidence.PDFSHA256 != pdfSHA {
			return report, fmt.Errorf("TOC pagination observations do not bind the current DOCX and PDF")
		}
		if evidence.PageCount < 1 {
			report.Reason = "local pagination returned no page evidence"
			return report, nil
		}
		report.Unverified = nil
		observed := map[string]templateapply.TOCPageObservation{}
		for _, observation := range evidence.Observations {
			if _, duplicate := observed[observation.NodeID]; duplicate {
				return report, fmt.Errorf("TOC pagination observations duplicate %s", observation.NodeID)
			}
			observed[observation.NodeID] = observation
		}
		for _, target := range targets {
			observation, exists := observed[target.NodeID]
			if !exists {
				report.Unverified = append(report.Unverified, target.NodeID+": "+target.Title)
				continue
			}
			if observation.Anchor != target.Anchor || observation.CachedText != target.CachedText || observation.CachedPage != target.CachedPage {
				return report, fmt.Errorf("TOC pagination observation %s does not bind its current PAGEREF", target.NodeID)
			}
		}
		if len(report.Unverified) > 0 {
			report.Reason = "some bookmark-start or printed-footer observations are missing or ambiguous"
			return report, nil
		}
		if len(observed) != len(targets) {
			return report, fmt.Errorf("TOC pagination observations contain targets outside the requested cohort")
		}
		repairs, err := templateapply.ApplyObservedTOCPageCaches(stage, evidence)
		if err != nil {
			return report, err
		}
		if len(repairs) == 0 {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			currentOriginalSHA, err := workflowTemplateSHA(path)
			if err != nil {
				return report, err
			}
			if currentOriginalSHA != originalSHA {
				return report, fmt.Errorf("TOC candidate was edited during pagination")
			}
			if stagedChange {
				// The owned stage is on the target filesystem; install its exact
				// rendered bytes without reserializing the ZIP or deleting the target.
				if err := os.Rename(stage, path); err != nil {
					return report, fmt.Errorf("commit stable TOC candidate: %w", err)
				}
			}
			report.Changed, report.Verified, report.PageCount = stagedChange, len(evidence.Observations), evidence.PageCount
			report.ObservedSourceSHA256, report.PDFSHA256 = sourceSHA, pdfSHA
			return report, nil
		}
		stagedChange = true
		stagePkg, err := ooxmlpkg.Open(stage)
		if err != nil {
			return report, err
		}
		currentDocument, found := stagePkg.Get("word/document.xml")
		if !found {
			return report, fmt.Errorf("TOC staged document part is missing")
		}
		targets, err = templateapply.InspectTOCPageCaches(string(currentDocument))
		if err != nil {
			return report, err
		}
	}
	report.Reason = "TOC pagination did not stabilize"
	return report, nil
}
