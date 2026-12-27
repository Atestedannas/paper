package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

//go:embed toc_pagination_observer.py
var bookmarkPDFObserverScript string

// Explicitly enabled only after the deployment's actual LibreOffice exporter
// has been checked. PDF text/title matching is never a fallback observation.
type bookmarkPDFTOCExtractor struct{ binary string }

var _ tocPaginationObserver = bookmarkPDFTOCExtractor{}

func (e bookmarkPDFTOCExtractor) ExtractPageTexts(pdf string) ([]string, error) {
	return (renderverify.PythonPDFTextExtractor{Binary: e.binary}).ExtractPageTexts(pdf)
}

func (e bookmarkPDFTOCExtractor) ObserveTOCPagination(ctx context.Context, docx, pdf string, targets []templateapply.TOCPageCacheTarget) (templateapply.TOCPageEvidence, error) {
	if err := ctx.Err(); err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	input, err := json.Marshal(struct {
		DOCX    string                             `json:"docx"`
		PDF     string                             `json:"pdf"`
		Targets []templateapply.TOCPageCacheTarget `json:"targets"`
	}{docx, pdf, targets})
	if err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	scriptFile, err := os.CreateTemp("", "toc_observer_*.py")
	if err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("create bookmark observer script: %w", err)
	}
	scriptPath := scriptFile.Name()
	defer os.Remove(scriptPath)
	if _, err := scriptFile.WriteString(bookmarkPDFObserverScript); err != nil {
		_ = scriptFile.Close()
		return templateapply.TOCPageEvidence{}, fmt.Errorf("write bookmark observer script: %w", err)
	}
	if err := scriptFile.Close(); err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("close bookmark observer script: %w", err)
	}
	command := exec.CommandContext(ctx, e.binary, scriptPath)
	command.Stdin = bytes.NewReader(input)
	var output, diagnostic bytes.Buffer
	command.Stdout, command.Stderr = &output, &diagnostic
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return templateapply.TOCPageEvidence{}, ctx.Err()
		}
		message := strings.TrimSpace(diagnostic.String())
		if len(message) > 1000 {
			message = message[:1000]
		}
		return templateapply.TOCPageEvidence{}, fmt.Errorf("observe named bookmark and tagged footer: %w: %s", err, message)
	}
	var result struct {
		Evidence   templateapply.TOCPageEvidence `json:"evidence"`
		Unverified []struct {
			NodeID string `json:"node_id"`
			Reason string `json:"reason"`
		} `json:"unverified"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("decode pagination observation: %w", err)
	}
	if len(result.Unverified) > 0 {
		reason := result.Unverified[0].Reason
		if len(reason) > 240 {
			reason = reason[:240]
		}
		return result.Evidence, fmt.Errorf("named bookmark or tagged footer evidence is unverified for %d requested entries: %s", len(result.Unverified), reason)
	}
	return result.Evidence, nil
}
