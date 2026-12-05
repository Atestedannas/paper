// Package pdfpreflight collects read-only PDF observations, not visual acceptance.
package pdfpreflight

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"rsc.io/pdf"
)

const SchemaVersion = "pdf-preflight-v1"

//go:embed audit.py
var auditScript string

type Font struct {
	Page         int    `json:"page"`
	FontName     string `json:"font_name"`
	Embedded     bool   `json:"embedded"`
	Kind         string `json:"kind"`
	ResourceName string `json:"resource_name,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type Image struct {
	Page         int       `json:"page"`
	WidthPx      int       `json:"width_px"`
	HeightPx     int       `json:"height_px"`
	XPPI         *float64  `json:"x_ppi,omitempty"`
	YPPI         *float64  `json:"y_ppi,omitempty"`
	ColorSpace   string    `json:"color_space"`
	BBox         []float64 `json:"bbox"`
	ResourceName string    `json:"resource_name,omitempty"`
}

type OverflowCandidate struct {
	Page     int       `json:"page"`
	Kind     string    `json:"kind"`
	BBox     []float64 `json:"bbox"`
	PageBBox []float64 `json:"page_bbox"`
	Reason   string    `json:"reason"`
}

type Report struct {
	SchemaVersion      string              `json:"schema_version"`
	PDFSHA256          string              `json:"pdf_sha256"`
	PageCount          int                 `json:"page_count"`
	Fonts              []Font              `json:"fonts"`
	Images             []Image             `json:"images"`
	OverflowCandidates []OverflowCandidate `json:"overflow_candidates"`
	Limitations        []string            `json:"limitations"`
	VisualAcceptance   string              `json:"visual_acceptance"`
	ToolVersions       map[string]string   `json:"tool_versions,omitempty"`
}

// Inspector returns observations bound to the file it actually inspected.
type Inspector interface {
	Inspect(context.Context, string) (Report, error)
}

// BinaryInspector uses an explicitly configured bundled Python executable.
type BinaryInspector struct {
	Python  string
	Timeout time.Duration
}

func (b BinaryInspector) Inspect(ctx context.Context, pdfPath string) (Report, error) {
	if ctx == nil {
		return Report{}, fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if strings.TrimSpace(b.Python) == "" {
		return Report{}, fmt.Errorf("PDF preflight Python is not configured")
	}
	before, err := FileSHA256(pdfPath)
	if err != nil {
		return Report{}, fmt.Errorf("bind PDF before preflight: %w", err)
	}
	timeout := b.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(commandCtx, b.Python, "-c", auditScript, pdfPath)
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	stdout, stderr := boundedOutput{limit: 16 << 20}, boundedOutput{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if commandCtx.Err() != nil {
			return Report{}, fmt.Errorf("PDF preflight process: %w", commandCtx.Err())
		}
		return Report{}, fmt.Errorf("PDF preflight process: %w; %s", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.exceeded {
		return Report{}, fmt.Errorf("PDF preflight output exceeds 16 MiB")
	}
	r, err := decodeReport(stdout.Bytes())
	if err != nil {
		return Report{}, err
	}
	if r.PDFSHA256 != before {
		return Report{}, fmt.Errorf("PDF preflight report does not match the inspected file")
	}
	if err := r.ValidateForPDF(pdfPath); err != nil {
		return Report{}, err
	}
	return r, nil
}

func decodeReport(data []byte) (Report, error) {
	var r Report
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&r); err != nil {
		return Report{}, fmt.Errorf("decode PDF preflight report: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Report{}, fmt.Errorf("PDF preflight output must contain one JSON object")
	}
	if r.SchemaVersion != SchemaVersion || r.VisualAcceptance != "not_verified" || r.PageCount <= 0 || r.Fonts == nil || r.Images == nil || r.OverflowCandidates == nil || len(r.Limitations) == 0 {
		return Report{}, fmt.Errorf("invalid PDF preflight schema, coverage or acceptance claim")
	}
	var presence struct {
		Fonts []struct {
			Embedded *bool `json:"embedded"`
		} `json:"fonts"`
	}
	if err := json.Unmarshal(data, &presence); err != nil {
		return Report{}, fmt.Errorf("decode font embedding observations: %w", err)
	}
	for _, font := range presence.Fonts {
		if font.Embedded == nil {
			return Report{}, fmt.Errorf("font embedding observation is missing")
		}
	}
	return r, nil
}

// ValidateForPDF rechecks identity, actual page count and observation ranges.
func (r Report) ValidateForPDF(pdfPath string) error {
	if r.SchemaVersion != SchemaVersion || r.VisualAcceptance != "not_verified" || r.PageCount <= 0 || r.Fonts == nil || r.Images == nil || r.OverflowCandidates == nil || len(r.Limitations) == 0 {
		return fmt.Errorf("invalid PDF preflight schema or acceptance claim")
	}
	actual, err := FileSHA256(pdfPath)
	if err != nil {
		return fmt.Errorf("bind PDF after preflight: %w", err)
	}
	if r.PDFSHA256 != actual {
		return fmt.Errorf("PDF changed or preflight report is stale")
	}
	count, err := actualPageCount(pdfPath)
	if err != nil {
		return err
	}
	if count != r.PageCount {
		return fmt.Errorf("PDF preflight page count %d differs from actual %d", r.PageCount, count)
	}
	for _, font := range r.Fonts {
		if font.Page < 1 || font.Page > count || font.FontName == "" || font.Kind == "" {
			return fmt.Errorf("invalid PDF font observation")
		}
	}
	for _, image := range r.Images {
		if image.Page < 1 || image.Page > count || image.WidthPx <= 0 || image.HeightPx <= 0 || !validBBox(image.BBox) {
			return fmt.Errorf("invalid PDF image observation")
		}
		for _, ppi := range []*float64{image.XPPI, image.YPPI} {
			if ppi != nil && (math.IsNaN(*ppi) || math.IsInf(*ppi, 0) || *ppi <= 0) {
				return fmt.Errorf("invalid image PPI observation")
			}
		}
	}
	for _, overflow := range r.OverflowCandidates {
		if overflow.Page < 1 || overflow.Page > count || overflow.Kind == "" || !validBBox(overflow.BBox) || !validBBox(overflow.PageBBox) {
			return fmt.Errorf("invalid PDF overflow observation")
		}
	}
	return nil
}

func validBBox(box []float64) bool {
	if len(box) != 4 {
		return false
	}
	for _, coordinate := range box {
		if math.IsNaN(coordinate) || math.IsInf(coordinate, 0) {
			return false
		}
	}
	return box[0] <= box[2] && box[1] <= box[3]
}

func actualPageCount(pdfPath string) (count int, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			count, err = 0, fmt.Errorf("read PDF page count: malformed PDF")
		}
	}()
	file, err := os.Open(pdfPath)
	if err != nil {
		return 0, fmt.Errorf("open PDF for page count: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat PDF for page count: %w", err)
	}
	reader, err := pdf.NewReader(file, info.Size())
	if err != nil {
		return 0, fmt.Errorf("read PDF page count: %w", err)
	}
	return reader.NumPage(), nil
}

// FileSHA256 hashes actual artifact bytes without loading the whole PDF.
func FileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type boundedOutput struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedOutput) Write(data []byte) (int, error) {
	n := len(data)
	remaining := b.limit - b.Len()
	if n > remaining {
		b.exceeded = true
		data = data[:max(remaining, 0)]
	}
	_, err := b.Buffer.Write(data)
	if err != nil {
		return 0, err
	}
	return n, nil
}
