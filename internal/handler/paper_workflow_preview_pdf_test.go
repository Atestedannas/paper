package handler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paper-format-checker/backend/internal/core/renderverify"
)

func TestRenderOrLoadPreviewPDFCachesBySHA256AndClearsOnFailure(t *testing.T) {
	origDir := previewPDFCacheDir
	origRenderer := previewPDFRenderer
	defer func() {
		previewPDFCacheDir = origDir
		previewPDFRenderer = origRenderer
	}()

	tmp := t.TempDir()
	previewPDFCacheDir = filepath.Join(tmp, "cache")
	docxPath := filepath.Join(tmp, "sample.docx")
	if err := os.WriteFile(docxPath, []byte("mock-docx-bytes-v1"), 0600); err != nil {
		t.Fatal(err)
	}

	var calls int32
	previewPDFRenderer = func(ctx context.Context, path, outDir string) (renderverify.PDFArtifact, error) {
		atomic.AddInt32(&calls, 1)
		pdfPath := filepath.Join(outDir, "sample.pdf")
		if err := os.WriteFile(pdfPath, []byte("%PDF-1.7 mock-body"), 0600); err != nil {
			return renderverify.PDFArtifact{}, err
		}
		return renderverify.PDFArtifact{Path: pdfPath}, nil
	}

	first, err := renderOrLoadPreviewPDF(context.Background(), docxPath)
	if err != nil {
		t.Fatalf("first renderOrLoadPreviewPDF() err = %v", err)
	}
	second, err := renderOrLoadPreviewPDF(context.Background(), docxPath)
	if err != nil {
		t.Fatalf("second renderOrLoadPreviewPDF() err = %v", err)
	}
	if first != second {
		t.Fatalf("expected identical cached path, got %q vs %q", first, second)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected renderer called once due to disk cache, got %d", got)
	}

	// 新内容渲染失败时应返回错误且不写入损坏的空缓存文件
	badDocx := filepath.Join(tmp, "bad.docx")
	if err := os.WriteFile(badDocx, []byte("bad-docx-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	previewPDFRenderer = func(ctx context.Context, path, outDir string) (renderverify.PDFArtifact, error) {
		return renderverify.PDFArtifact{}, errors.New("lo failed")
	}
	if _, err := renderOrLoadPreviewPDF(context.Background(), badDocx); err == nil {
		t.Fatal("expected error when renderer fails")
	}
	badSHA, err := sha256FileHex(badDocx)
	if err != nil {
		t.Fatal(err)
	}
	badCache := filepath.Join(previewPDFCacheDir, badSHA+"_"+previewPDFCacheVersion+".pdf")
	if _, err := os.Stat(badCache); !os.IsNotExist(err) {
		t.Fatalf("expected no stale cache file after failed render, stat err=%v", err)
	}
}

func TestPreviewPDFLocksCleanedUpAfterConcurrentRender(t *testing.T) {
	origDir := previewPDFCacheDir
	origRenderer := previewPDFRenderer
	defer func() {
		previewPDFCacheDir = origDir
		previewPDFRenderer = origRenderer
	}()

	tmp := t.TempDir()
	previewPDFCacheDir = filepath.Join(tmp, "cache")
	docxPath := filepath.Join(tmp, "concurrent.docx")
	if err := os.WriteFile(docxPath, []byte("mock-concurrent-docx"), 0600); err != nil {
		t.Fatal(err)
	}

	var calls int32
	previewPDFRenderer = func(ctx context.Context, path, outDir string) (renderverify.PDFArtifact, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(25 * time.Millisecond)
		pdfPath := filepath.Join(outDir, "concurrent.pdf")
		if err := os.WriteFile(pdfPath, []byte("%PDF-1.7 concurrent"), 0600); err != nil {
			return renderverify.PDFArtifact{}, err
		}
		return renderverify.PDFArtifact{Path: pdfPath}, nil
	}

	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := renderOrLoadPreviewPDF(context.Background(), docxPath)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent renderOrLoadPreviewPDF() err = %v", err)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected renderer called exactly once under concurrency, got %d", got)
	}
	previewPDFLocksMu.Lock()
	remaining := len(previewPDFLocks)
	previewPDFLocksMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected previewPDFLocks cleaned up after release, remaining=%d", remaining)
	}
}

func TestFormatPreviewContentDisposition(t *testing.T) {
	got := formatPreviewContentDisposition(`/tmp/毕业论文"2026";v1.docx`)
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("header must not contain CR/LF: %q", got)
	}
	if !strings.Contains(got, `filename="2026v1.pdf"`) && !strings.Contains(got, `filename="_`) {
		t.Fatalf("expected sanitized ASCII fallback filename, got %q", got)
	}
	if !strings.Contains(got, `filename*=UTF-8''`) {
		t.Fatalf("expected RFC 5987 UTF-8 filename*, got %q", got)
	}
	if strings.Contains(got, `"2026"`) {
		t.Fatalf("expected inner double quotes stripped, got %q", got)
	}
}

func TestRenderOrLoadWatermarkedPreviewPDFCachesAndFallsBack(t *testing.T) {
	origWM := previewPDFWatermarker
	defer func() { previewPDFWatermarker = origWM }()

	tmp := t.TempDir()
	cleanPDF := filepath.Join(tmp, "abc123_v1.pdf")
	if err := os.WriteFile(cleanPDF, []byte("%PDF-1.7 clean"), 0600); err != nil {
		t.Fatal(err)
	}

	var calls int32
	var gotMaxPages int
	previewPDFWatermarker = func(ctx context.Context, src, dst, text string, maxPages int) error {
		atomic.AddInt32(&calls, 1)
		gotMaxPages = maxPages
		return os.WriteFile(dst, []byte("%PDF-1.7 wm"), 0600)
	}

	firstPath, firstWM, firstMax := renderOrLoadWatermarkedPreviewPDF(context.Background(), cleanPDF)
	if !firstWM || !strings.HasSuffix(firstPath, "_v1_wm_p8.pdf") || firstMax != 8 || gotMaxPages != 8 {
		t.Fatalf("first watermark = (%q, %t, %d) gotMaxPages=%d, want *_v1_wm_p8.pdf / true / 8", firstPath, firstWM, firstMax, gotMaxPages)
	}
	secondPath, secondWM, secondMax := renderOrLoadWatermarkedPreviewPDF(context.Background(), cleanPDF)
	if !secondWM || secondPath != firstPath || secondMax != 8 || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected cached watermark reuse: (%q, %t, %d) calls=%d", secondPath, secondWM, secondMax, atomic.LoadInt32(&calls))
	}

	// 水印失败时应优雅降级返回干净 PDF
	failPDF := filepath.Join(tmp, "def456_v1.pdf")
	if err := os.WriteFile(failPDF, []byte("%PDF-1.7 clean-2"), 0600); err != nil {
		t.Fatal(err)
	}
	previewPDFWatermarker = func(ctx context.Context, src, dst, text string, maxPages int) error {
		return errors.New("pypdf unavailable")
	}
	fallbackPath, fallbackWM, fallbackMax := renderOrLoadWatermarkedPreviewPDF(context.Background(), failPDF)
	if fallbackWM || fallbackPath != failPDF || fallbackMax != 0 {
		t.Fatalf("expected fallback to clean pdf, got (%q, %t, %d)", fallbackPath, fallbackWM, fallbackMax)
	}
}
