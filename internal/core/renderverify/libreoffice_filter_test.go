package renderverify

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestLibreOfficeEvidenceExportRequestsBookmarksAndTaggedFooter(t *testing.T) {
	const prefix = "pdf:writer_pdf_Export:"

	// 普通导出也应启用无损图片、禁降采样、嵌入标准字体、书签导出与 PDF 1.7
	baseFilter := (LibreOfficeRenderer{}).conversionFilter()
	if !strings.HasPrefix(baseFilter, prefix) {
		t.Fatalf("default conversion filter=%q, want high-fidelity Writer PDF export", baseFilter)
	}
	var baseProps map[string]struct{ Type, Value string }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(baseFilter, prefix)), &baseProps); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]struct{ typ, val string }{
		"UseLosslessCompression": {"boolean", "true"},
		"ReduceImageResolution":  {"boolean", "false"},
		"EmbedStandardFonts":     {"boolean", "true"},
		"ExportBookmarks":        {"boolean", "true"},
		"ExportNotes":            {"boolean", "false"},
		"ExportNotesInMargin":    {"boolean", "false"},
		"SelectPdfVersion":       {"long", "17"},
	} {
		if got := baseProps[key]; got.Type != want.typ || got.Value != want.val {
			t.Errorf("default export property %s=%+v, want %s %s", key, got, want.typ, want.val)
		}
	}
	if _, exists := baseProps["UseTaggedPDF"]; exists {
		t.Errorf("default export should not enable UseTaggedPDF: %+v", baseProps)
	}

	// BookmarkDestinations=true 时叠加 PDF 命名目标与 Tagged Footer
	filter := (LibreOfficeRenderer{BookmarkDestinations: true}).conversionFilter()
	if !strings.HasPrefix(filter, prefix) {
		t.Fatalf("evidence conversion filter=%q, want Writer PDF export", filter)
	}
	var properties map[string]struct{ Type, Value string }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(filter, prefix)), &properties); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ExportBookmarksToPDFDestination", "UseTaggedPDF", "UseLosslessCompression", "EmbedStandardFonts"} {
		if got := properties[key]; got.Type != "boolean" || got.Value != "true" {
			t.Errorf("evidence export property %s=%+v, want boolean true", key, got)
		}
	}
	if got := properties["SelectPdfVersion"]; got.Type != "long" || got.Value != "17" {
		t.Errorf("evidence export PDF version=%+v, want PDF 1.7 for Pagination/Footer subtypes", got)
	}
}

func TestUnoconvertArgsAndFallbackToSoffice(t *testing.T) {
	r := LibreOfficeRenderer{BookmarkDestinations: true}
	args := r.buildUnoconvertArgs("127.0.0.1", "2003", "in.docx", "out.pdf")
	for _, want := range []string{
		"--host", "127.0.0.1",
		"--port", "2003",
		"--convert-to", "pdf",
		"UseLosslessCompression=true",
		"ReduceImageResolution=false",
		"EmbedStandardFonts=true",
		"ExportBookmarks=true",
		"ExportNotes=false",
		"ExportNotesInMargin=false",
		"SelectPdfVersion=17",
		"ExportBookmarksToPDFDestination=true",
		"UseTaggedPDF=true",
		"in.docx", "out.pdf",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("buildUnoconvertArgs missing %q in %v", want, args)
		}
	}

	// 启动一个本地 TCP 监听模拟 unoserver 端口可达，但 unoconvert 脚本直接返回非零退出码，验证自动回退到 soffice 脚本
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	tmp := t.TempDir()
	inFile := filepath.Join(tmp, "sample.docx")
	if err := os.WriteFile(inFile, []byte("docx"), 0600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(tmp, "out")
	var unoStub, sofficeStub string
	if runtime.GOOS == "windows" {
		unoStub = filepath.Join(tmp, "unoconvert.cmd")
		sofficeStub = filepath.Join(tmp, "soffice.cmd")
		_ = os.WriteFile(unoStub, []byte("@echo off\r\nexit /b 1\r\n"), 0700)
		_ = os.WriteFile(sofficeStub, []byte("@echo off\r\necho %%PDF-1.7 > \""+filepath.Join(outDir, "sample.pdf")+"\"\r\nexit /b 0\r\n"), 0700)
	} else {
		unoStub = filepath.Join(tmp, "unoconvert.sh")
		sofficeStub = filepath.Join(tmp, "soffice.sh")
		_ = os.WriteFile(unoStub, []byte("#!/bin/sh\nexit 1\n"), 0700)
		_ = os.WriteFile(sofficeStub, []byte("#!/bin/sh\nprintf '%%PDF-1.7' > \""+filepath.Join(outDir, "sample.pdf")+"\"\nexit 0\n"), 0700)
	}

	renderer := LibreOfficeRenderer{
		Binary:           sofficeStub,
		UnoconvertBinary: unoStub,
		UnoserverAddr:    ln.Addr().String(),
	}
	artifact, err := renderer.RenderPDF(context.Background(), inFile, outDir)
	if err != nil {
		t.Fatalf("RenderPDF expected fallback to soffice, got err: %v", err)
	}
	if artifact.Path != filepath.Join(outDir, "sample.pdf") {
		t.Fatalf("unexpected pdf path: %s", artifact.Path)
	}
}

func TestSanitizeDocxDuplicateZipEntries(t *testing.T) {
	tmp := t.TempDir()
	dupDocx := filepath.Join(tmp, "dup.docx")
	f, err := os.Create(dupDocx)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, entry := range []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", "<Types/>"},
		{"docProps/core.xml", "<core>old</core>"},
		{"docProps/core.xml", "<core>new</core>"},
	} {
		w, err := zw.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	got, cleanup, err := sanitizeDocxDuplicateZipEntries(dupDocx)
	if err != nil {
		t.Fatalf("sanitizeDocxDuplicateZipEntries failed: %v", err)
	}
	defer cleanup()
	if got == dupDocx {
		t.Fatalf("expected temporary sanitized copy for duplicate zip entries")
	}
	if filepath.Base(got) != "dup.docx" {
		t.Fatalf("expected preserved basename dup.docx, got %s", filepath.Base(got))
	}

	zr, err := zip.OpenReader(got)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 2 {
		t.Fatalf("expected 2 deduplicated entries, got %d", len(zr.File))
	}
	for _, zf := range zr.File {
		if zf.Name == "docProps/core.xml" {
			rc, err := zf.Open()
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			if string(body) != "<core>new</core>" {
				t.Fatalf("expected last duplicate entry to win, got %q", string(body))
			}
		}
	}

	// 无重复条目时应直接复用原路径
	cleanGot, cleanCleanup, err := sanitizeDocxDuplicateZipEntries(got)
	if err != nil {
		t.Fatalf("unexpected error on clean docx: %v", err)
	}
	defer cleanCleanup()
	if cleanGot != got {
		t.Fatalf("expected clean docx to be returned directly, got %s != %s", cleanGot, got)
	}
}

func TestSharedPDFCacheStoreAndLoad(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "rendered.pdf")
	want := []byte("%PDF-1.7 test content")
	if err := os.WriteFile(src, want, 0600); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	const sha = "abcdef123456"

	dstMiss := filepath.Join(dir, "miss.pdf")
	if ok, err := LoadSharedPDFCache(cacheDir, sha, dstMiss); err != nil || ok {
		t.Fatalf("expected cache miss, got ok=%v err=%v", ok, err)
	}
	if err := StoreSharedPDFCache(cacheDir, sha, src); err != nil {
		t.Fatalf("StoreSharedPDFCache error = %v", err)
	}
	dstHit := filepath.Join(dir, "hit.pdf")
	ok, err := LoadSharedPDFCache(cacheDir, sha, dstHit)
	if err != nil || !ok {
		t.Fatalf("expected cache hit, got ok=%v err=%v", ok, err)
	}
	got, err := os.ReadFile(dstHit)
	if err != nil || string(got) != string(want) {
		t.Fatalf("cached pdf mismatch: got=%q err=%v", string(got), err)
	}
}
