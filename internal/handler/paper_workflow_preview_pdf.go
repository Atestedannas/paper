package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/utils"
)

const (
	defaultPreviewPDFCacheDir    = "uploads/workflow_outputs/.preview_pdf_cache"
	previewPDFCacheVersion       = "v1"
	previewPDFRenderTimeout      = 90 * time.Second
	previewPDFWatermarkText      = "PREVIEW ONLY - UNLOCK TO DOWNLOAD"
	previewPDFWatermarkTimeout   = 30 * time.Second
	defaultPreviewUnpaidMaxPages = 8
)

const previewPDFWatermarkPythonScript = `import io, sys
from pypdf import PdfReader, PdfWriter

def make_watermark_page(width, height, text):
    cx, cy = float(width) / 2.0, float(height) / 2.0
    font_size = max(24.0, min(float(width), float(height)) * 0.055)
    approx_w = len(text) * font_size * 0.52
    c, s = 0.81915, 0.57358
    tx = cx - (approx_w / 2.0) * c
    ty = cy - (approx_w / 2.0) * s
    stream = (
        f"q\n/GS1 gs\n0.45 0.45 0.45 rg\nBT\n/F1 {font_size:.1f} Tf\n"
        f"{c:.5f} {s:.5f} {-s:.5f} {c:.5f} {tx:.1f} {ty:.1f} Tm\n"
        f"({text}) Tj\nET\nQ\n"
    ).encode("ascii")
    objs = [
        b"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
        b"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
        f"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 {float(width):.1f} {float(height):.1f}] /Resources << /Font << /F1 4 0 R >> /ExtGState << /GS1 5 0 R >> >> /Contents 6 0 R >>\nendobj\n".encode("ascii"),
        b"4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
        b"5 0 obj\n<< /Type /ExtGState /ca 0.18 /CA 0.18 >>\nendobj\n",
        f"6 0 obj\n<< /Length {len(stream)} >>\nstream\n".encode("ascii") + stream + b"endstream\nendobj\n",
    ]
    buf = io.BytesIO()
    buf.write(b"%PDF-1.4\n")
    offsets = [0]
    for o in objs:
        offsets.append(buf.tell())
        buf.write(o)
    xref_pos = buf.tell()
    buf.write(f"xref\n0 {len(offsets)}\n0000000000 65535 f \n".encode("ascii"))
    for off in offsets[1:]:
        buf.write(f"{off:010d} 00000 n \n".encode("ascii"))
    buf.write(f"trailer\n<< /Size {len(offsets)} /Root 1 0 R >>\nstartxref\n{xref_pos}\n%%EOF\n".encode("ascii"))
    buf.seek(0)
    return PdfReader(buf).pages[0]

src, dst, text = sys.argv[1], sys.argv[2], sys.argv[3]
max_pages = int(sys.argv[4]) if len(sys.argv) > 4 else 0
reader = PdfReader(src)
pages = reader.pages[:max_pages] if max_pages > 0 else reader.pages
writer = PdfWriter()
wm_cache = {}
for page in pages:
    key = (round(float(page.mediabox.width), 1), round(float(page.mediabox.height), 1))
    if key not in wm_cache:
        wm_cache[key] = make_watermark_page(key[0], key[1], text)
    page.merge_page(wm_cache[key])
    writer.add_page(page)
with open(dst, "wb") as f:
    writer.write(f)
`

func previewUnpaidMaxPages() int {
	raw := strings.TrimSpace(os.Getenv("PREVIEW_UNPAID_MAX_PAGES"))
	if raw == "" {
		return defaultPreviewUnpaidMaxPages
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return defaultPreviewUnpaidMaxPages
	}
	if v <= 0 {
		return 0
	}
	return v
}

// previewPDFRenderer 默认复用已升级为 unoserver/unoconvert 优先的高保真无损 PDF 渲染器，单测可注入 mock。
type previewPDFLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	previewPDFRenderer = func(ctx context.Context, docxPath, outputDir string) (renderverify.PDFArtifact, error) {
		return renderverify.LibreOfficeRenderer{}.RenderPDF(ctx, docxPath, outputDir)
	}
	previewPDFWatermarker = applyPreviewPDFWatermarkWithPython
	previewPDFCacheDir    = defaultPreviewPDFCacheDir
	previewPDFLocksMu     sync.Mutex
	previewPDFLocks       = map[string]*previewPDFLockEntry{}
)

func acquirePreviewPDFLock(cacheKey string) *previewPDFLockEntry {
	previewPDFLocksMu.Lock()
	entry, ok := previewPDFLocks[cacheKey]
	if !ok {
		entry = &previewPDFLockEntry{}
		previewPDFLocks[cacheKey] = entry
	}
	entry.refs++
	previewPDFLocksMu.Unlock()
	entry.mu.Lock()
	return entry
}

func releasePreviewPDFLock(cacheKey string, entry *previewPDFLockEntry) {
	if entry == nil {
		return
	}
	entry.mu.Unlock()
	previewPDFLocksMu.Lock()
	entry.refs--
	if entry.refs <= 0 && previewPDFLocks[cacheKey] == entry {
		delete(previewPDFLocks, cacheKey)
	}
	previewPDFLocksMu.Unlock()
}

func sha256FileHex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func moveOrCopyFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmpDst := dst + ".tmp"
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	if err := os.Rename(tmpDst, dst); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	return nil
}

// renderOrLoadPreviewPDF 按源 .docx 内容 SHA256 缓存高清预览 PDF，并发请求共享同一渲染结果。
func renderOrLoadPreviewPDF(ctx context.Context, safeDocxPath string) (string, error) {
	shaHex, err := sha256FileHex(safeDocxPath)
	if err != nil {
		return "", fmt.Errorf("hash preview docx: %w", err)
	}
	cacheDir := strings.TrimSpace(previewPDFCacheDir)
	if cacheDir == "" {
		cacheDir = defaultPreviewPDFCacheDir
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return "", fmt.Errorf("create preview pdf cache dir: %w", err)
	}
	cachePath := filepath.Join(cacheDir, fmt.Sprintf("%s_%s.pdf", shaHex, previewPDFCacheVersion))
	if info, statErr := os.Stat(cachePath); statErr == nil && info.Size() > 0 {
		return cachePath, nil
	}

	lockEntry := acquirePreviewPDFLock(shaHex)
	defer releasePreviewPDFLock(shaHex, lockEntry)

	if info, statErr := os.Stat(cachePath); statErr == nil && info.Size() > 0 {
		return cachePath, nil
	}

	tmpDir, err := os.MkdirTemp(cacheDir, "render-*")
	if err != nil {
		return "", fmt.Errorf("create preview pdf temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	renderCtx, cancel := context.WithTimeout(ctx, previewPDFRenderTimeout)
	defer cancel()

	artifact, err := previewPDFRenderer(renderCtx, safeDocxPath, tmpDir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(artifact.Path)
	if err != nil || info.Size() == 0 {
		return "", fmt.Errorf("preview pdf renderer produced empty file")
	}
	if err := moveOrCopyFile(artifact.Path, cachePath); err != nil {
		_ = os.Remove(cachePath)
		return "", fmt.Errorf("commit preview pdf cache: %w", err)
	}
	return cachePath, nil
}

func resolvePreviewWatermarkPython() string {
	for _, envKey := range []string{"PDF_TEXT_PYTHON", "PDF_PREFLIGHT_PYTHON"} {
		if bin := strings.TrimSpace(os.Getenv(envKey)); bin != "" {
			if path, err := exec.LookPath(bin); err == nil {
				return path
			}
		}
	}
	for _, cand := range []string{"python3", "python"} {
		if path, err := exec.LookPath(cand); err == nil {
			return path
		}
	}
	return ""
}

func applyPreviewPDFWatermarkWithPython(ctx context.Context, srcPDF, dstPDF, text string, maxPages int) error {
	py := resolvePreviewWatermarkPython()
	if py == "" {
		return fmt.Errorf("python interpreter unavailable for pdf watermark")
	}
	wmCtx, cancel := context.WithTimeout(ctx, previewPDFWatermarkTimeout)
	defer cancel()
	cmd := exec.CommandContext(wmCtx, py, "-c", previewPDFWatermarkPythonScript, srcPDF, dstPDF, text, strconv.Itoa(maxPages))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pypdf watermark failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// renderOrLoadWatermarkedPreviewPDF 在独立缓存路径生成带水印（且可限页）的预览 PDF，
// 不污染干净 PDF 缓存；水印生成失败时返回 cleanPDFPath 与 watermarked=false（优雅降级）。
func renderOrLoadWatermarkedPreviewPDF(ctx context.Context, cleanPDFPath string) (string, bool, int) {
	if !strings.HasSuffix(cleanPDFPath, "_"+previewPDFCacheVersion+".pdf") {
		return cleanPDFPath, false, 0
	}
	maxPages := previewUnpaidMaxPages()
	suffix := "_wm.pdf"
	lockSuffix := ":wm"
	if maxPages > 0 {
		suffix = fmt.Sprintf("_wm_p%d.pdf", maxPages)
		lockSuffix = fmt.Sprintf(":wm:p%d", maxPages)
	}
	wmCachePath := strings.TrimSuffix(cleanPDFPath, ".pdf") + suffix
	if info, err := os.Stat(wmCachePath); err == nil && info.Size() > 0 {
		return wmCachePath, true, maxPages
	}

	lockKey := filepath.Base(cleanPDFPath) + lockSuffix
	lockEntry := acquirePreviewPDFLock(lockKey)
	defer releasePreviewPDFLock(lockKey, lockEntry)

	if info, err := os.Stat(wmCachePath); err == nil && info.Size() > 0 {
		return wmCachePath, true, maxPages
	}

	tmpDst := wmCachePath + ".tmp"
	_ = os.Remove(tmpDst)
	if err := previewPDFWatermarker(ctx, cleanPDFPath, tmpDst, previewPDFWatermarkText, maxPages); err != nil {
		_ = os.Remove(tmpDst)
		log.Printf("[WORKFLOW_PREVIEW] watermark fallback to clean pdf path=%s err=%v", cleanPDFPath, err)
		return cleanPDFPath, false, 0
	}
	info, err := os.Stat(tmpDst)
	if err != nil || info.Size() == 0 {
		_ = os.Remove(tmpDst)
		log.Printf("[WORKFLOW_PREVIEW] watermark output empty, fallback to clean pdf path=%s", cleanPDFPath)
		return cleanPDFPath, false, 0
	}
	if err := moveOrCopyFile(tmpDst, wmCachePath); err != nil {
		_ = os.Remove(tmpDst)
		_ = os.Remove(wmCachePath)
		log.Printf("[WORKFLOW_PREVIEW] commit watermark pdf failed, fallback to clean pdf err=%v", err)
		return cleanPDFPath, false, 0
	}
	return wmCachePath, true, maxPages
}

func formatPreviewContentDisposition(safeDocxPath string) string {
	return formatPreviewContentDispositionWithExt(safeDocxPath, ".pdf")
}

func formatPreviewContentDispositionWithExt(safeDocxPath, ext string) string {
	if ext == "" {
		ext = ".pdf"
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	base := filepath.Base(safeDocxPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	var cleanRunes strings.Builder
	var asciiRunes strings.Builder
	for _, r := range stem {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == ';' {
			continue
		}
		cleanRunes.WriteRune(r)
		if r >= 0x20 && r <= 0x7e {
			asciiRunes.WriteRune(r)
		} else {
			asciiRunes.WriteByte('_')
		}
	}
	cleanStem := strings.TrimSpace(cleanRunes.String())
	if cleanStem == "" {
		cleanStem = "preview"
	}
	asciiStem := strings.Trim(strings.TrimSpace(asciiRunes.String()), "._ ")
	if asciiStem == "" {
		asciiStem = "preview"
	}
	return fmt.Sprintf("inline; filename=\"%s%s\"; filename*=UTF-8''%s%s", asciiStem, ext, url.PathEscape(cleanStem), ext)
}

func (h *PaperWorkflowHandler) servePreviewPDF(c *gin.Context, safeDocxPath, side string, watermark bool) {
	pdfPath, err := renderOrLoadPreviewPDF(c.Request.Context(), safeDocxPath)
	if err != nil {
		utils.ErrorResponse(c, http.StatusServiceUnavailable, "preview_pdf_unavailable", err.Error())
		return
	}
	watermarked := false
	maxPages := 0
	if watermark {
		pdfPath, watermarked, maxPages = renderOrLoadWatermarkedPreviewPDF(c.Request.Context(), pdfPath)
	}
	if watermarked {
		c.Header("X-Preview-Watermarked", "true")
		if maxPages > 0 {
			c.Header("X-Preview-Max-Pages", strconv.Itoa(maxPages))
		}
	}
	c.Header("Content-Disposition", formatPreviewContentDispositionWithExt(safeDocxPath, ".pdf"))
	c.Header("Content-Type", "application/pdf")
	c.Header("Cache-Control", "private, max-age=300")
	c.File(pdfPath)
}
