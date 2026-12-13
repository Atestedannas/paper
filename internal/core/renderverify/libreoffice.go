package renderverify

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

var (
	libreOfficeSemOnce sync.Once
	libreOfficeSem     chan struct{}
)

func getLibreOfficeSemaphore() chan struct{} {
	libreOfficeSemOnce.Do(func() {
		concurrency := 2
		if raw := strings.TrimSpace(os.Getenv("PAPER_LIBREOFFICE_CONCURRENCY")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
				concurrency = parsed
			}
		}
		libreOfficeSem = make(chan struct{}, concurrency)
	})
	return libreOfficeSem
}

// LibreOfficeRenderer creates a PDF without saving or rewriting the input DOCX.
// An isolated profile prevents interference with an interactive Writer session.
type LibreOfficeRenderer struct {
	Binary string
	// BookmarkDestinations requests named bookmark targets and tagged footer
	// artifacts for evidence-based pagination. Missing output remains review.
	BookmarkDestinations bool
}

func (r LibreOfficeRenderer) conversionFilter() string {
	if r.BookmarkDestinations {
		return `pdf:writer_pdf_Export:{"ExportBookmarksToPDFDestination":{"type":"boolean","value":"true"},"UseTaggedPDF":{"type":"boolean","value":"true"},"SelectPdfVersion":{"type":"long","value":"17"}}`
	}
	return "pdf"
}

// Available reports whether a LibreOffice binary can be located on this host.
func (r LibreOfficeRenderer) Available() bool {
	return r.resolveBinary() != ""
}

func (r LibreOfficeRenderer) resolveBinary() string {
	binary := strings.TrimSpace(r.Binary)
	if binary == "" {
		binary = strings.TrimSpace(os.Getenv("LIBREOFFICE_BIN"))
	}
	if binary != "" {
		if _, err := os.Stat(binary); err == nil {
			return binary
		}
		if found, err := exec.LookPath(binary); err == nil {
			return found
		}
		return ""
	}
	for _, name := range []string{"soffice", "libreoffice"} {
		if found, err := exec.LookPath(name); err == nil {
			return found
		}
	}
	if runtime.GOOS != "windows" {
		for _, candidate := range []string{"/usr/bin/soffice", "/usr/bin/libreoffice", "/usr/local/bin/soffice"} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	if runtime.GOOS == "windows" {
		cand := filepath.Join(os.Getenv("ProgramFiles"), "LibreOffice", "program", "soffice.com")
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func (r LibreOfficeRenderer) RenderPDF(ctx context.Context, path, output string) (PDFArtifact, error) {
	binary := r.resolveBinary()
	if binary == "" {
		return PDFArtifact{}, fmt.Errorf("local LibreOffice engine unavailable")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return PDFArtifact{}, err
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return PDFArtifact{}, err
	}
	if err = os.MkdirAll(output, 0700); err != nil {
		return PDFArtifact{}, err
	}
	profile, err := os.MkdirTemp("", "paper-lo-profile-")
	if err != nil {
		return PDFArtifact{}, err
	}
	defer os.RemoveAll(profile)
	profilePath := filepath.ToSlash(profile)
	if !strings.HasPrefix(profilePath, "/") {
		profilePath = "/" + profilePath
	}
	profileURL := (&url.URL{Scheme: "file", Path: profilePath}).String()
	sem := getLibreOfficeSemaphore()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return PDFArtifact{}, ctx.Err()
	}
	command := exec.CommandContext(
		ctx,
		binary,
		"-env:UserInstallation="+profileURL,
		"--headless",
		"--norestore",
		"--nolockcheck",
		"--nodefault",
		"--nofirststartwizard",
		"--convert-to",
		r.conversionFilter(),
		"--outdir",
		output,
		absolute,
	)
	command.Env = append(os.Environ(), "HOME="+profile)
	if log, err := command.CombinedOutput(); err != nil {
		return PDFArtifact{}, fmt.Errorf("local pagination: %w: %s", err, strings.TrimSpace(string(log)))
	}
	pdf := filepath.Join(output, strings.TrimSuffix(filepath.Base(absolute), filepath.Ext(absolute))+".pdf")
	if info, err := os.Stat(pdf); err != nil || info.Size() == 0 {
		return PDFArtifact{}, fmt.Errorf("local pagination did not produce PDF")
	}
	return PDFArtifact{Path: pdf}, nil
}
