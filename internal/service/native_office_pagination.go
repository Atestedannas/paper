package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

//go:embed native_office_pagination.ps1
var nativeOfficePaginationScript string

//go:embed native_office_pagination.py
var nativeOfficePaginationObserver string

// NativeOfficePagination is an explicit Windows pilot adapter. It never saves
// Office's document object or joins an interactive Office session.
type NativeOfficePagination struct {
	PowerShellBinary string
	PythonBinary     string
}

func (n NativeOfficePagination) RenderPDF(ctx context.Context, docx, output string) (renderverify.PDFArtifact, error) {
	if ctx == nil {
		return renderverify.PDFArtifact{}, fmt.Errorf("native pagination context is nil")
	}
	if err := ctx.Err(); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	if runtime.GOOS != "windows" {
		return renderverify.PDFArtifact{}, fmt.Errorf("native Office pagination requires Windows")
	}
	if n.PowerShellBinary == "" || n.PythonBinary == "" {
		return renderverify.PDFArtifact{}, fmt.Errorf("native pagination requires explicit PowerShell and Python binaries")
	}
	input, err := comparisonInputArtifact(docx)
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	pkg, err := ooxmlpkg.Open(docx)
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	part, ok := pkg.Get("word/document.xml")
	if !ok {
		return renderverify.PDFArtifact{}, fmt.Errorf("native pagination input has no document.xml")
	}
	targets, err := templateapply.InspectTOCPageCaches(string(part))
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	if err := os.MkdirAll(output, 0700); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	request, err := json.Marshal(map[string]any{"docx": input.Path, "document_sha256": input.SHA256, "pdf": filepath.Join(output, "native.pdf"), "targets": targets})
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	scriptPath, requestPath := filepath.Join(output, "native-export.ps1"), filepath.Join(output, "native-request.json")
	for path, data := range map[string][]byte{scriptPath: []byte(nativeOfficePaginationScript), requestPath: request} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			return renderverify.PDFArtifact{}, err
		}
	}
	command := exec.CommandContext(ctx, n.PowerShellBinary, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath, "-RequestPath", requestPath)
	if log, err := command.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return renderverify.PDFArtifact{}, ctx.Err()
		}
		return renderverify.PDFArtifact{}, fmt.Errorf("native Office export: %w: %.1000s", err, strings.TrimSpace(string(log)))
	}
	if err := comparisonValidateArtifact(input); err != nil {
		return renderverify.PDFArtifact{}, fmt.Errorf("native pagination changed DOCX: %w", err)
	}
	return renderverify.PDFArtifact{Path: filepath.Join(output, "native.pdf")}, nil
}

func (n NativeOfficePagination) ExtractPageTexts(path string) ([]string, error) {
	return n.ExtractPageTextsContext(context.Background(), path)
}

func (n NativeOfficePagination) ExtractPageTextsContext(ctx context.Context, path string) ([]string, error) {
	return (renderverify.PythonPDFTextExtractor{Binary: n.PythonBinary}).ExtractPageTextsContext(ctx, path)
}

func (n NativeOfficePagination) ObserveTOCPagination(ctx context.Context, docx, pdf string, targets []templateapply.TOCPageCacheTarget) (templateapply.TOCPageEvidence, error) {
	var evidence templateapply.TOCPageEvidence
	if ctx == nil {
		return evidence, fmt.Errorf("native pagination context is nil")
	}
	if err := ctx.Err(); err != nil {
		return evidence, err
	}
	if n.PythonBinary == "" {
		return evidence, fmt.Errorf("native pagination requires an explicit Python binary")
	}
	input, err := json.Marshal(map[string]any{"docx": docx, "pdf": pdf, "targets": targets})
	if err != nil {
		return evidence, err
	}
	command := exec.CommandContext(ctx, n.PythonBinary, "-X", "utf8", "-c", nativeOfficePaginationObserver)
	command.Stdin = bytes.NewReader(input)
	var output, diagnostic bytes.Buffer
	command.Stdout, command.Stderr = &output, &diagnostic
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return evidence, ctx.Err()
		}
		return evidence, fmt.Errorf("native bookmark/footer observation: %w: %.1000s", err, strings.TrimSpace(diagnostic.String()))
	}
	if err := json.Unmarshal(output.Bytes(), &evidence); err != nil {
		return evidence, fmt.Errorf("decode native pagination evidence: %w", err)
	}
	return evidence, nil
}
