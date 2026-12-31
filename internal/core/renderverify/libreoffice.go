package renderverify

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultUnoserverAddr = "127.0.0.1:2003"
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
// 参考 Stirling-PDF 架构：优先通过常驻 unoserver/unoconvert 通道执行高保真
// writer_pdf_Export 无损导出，不可用或失败时自动无缝回退到独立 profile 的 soffice --headless。
type LibreOfficeRenderer struct {
	Binary           string
	UnoconvertBinary string
	UnoserverAddr    string
	// BookmarkDestinations requests named bookmark targets and tagged footer
	// artifacts for evidence-based pagination. Missing output remains review.
	BookmarkDestinations bool
}

type pdfExportOption struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (r LibreOfficeRenderer) exportFilterOptionsMap() map[string]pdfExportOption {
	opts := map[string]pdfExportOption{
		"UseLosslessCompression": {Type: "boolean", Value: "true"},
		"ReduceImageResolution":  {Type: "boolean", Value: "false"},
		"EmbedStandardFonts":     {Type: "boolean", Value: "true"},
		"ExportBookmarks":        {Type: "boolean", Value: "true"},
		"ExportNotes":            {Type: "boolean", Value: "false"},
		"ExportNotesInMargin":    {Type: "boolean", Value: "false"},
		"SelectPdfVersion":       {Type: "long", Value: "17"},
	}
	if r.BookmarkDestinations {
		opts["ExportBookmarksToPDFDestination"] = pdfExportOption{Type: "boolean", Value: "true"}
		opts["UseTaggedPDF"] = pdfExportOption{Type: "boolean", Value: "true"}
	}
	return opts
}

func (r LibreOfficeRenderer) conversionFilter() string {
	data, err := json.Marshal(r.exportFilterOptionsMap())
	if err != nil {
		return "pdf"
	}
	return "pdf:writer_pdf_Export:" + string(data)
}

func (r LibreOfficeRenderer) unoconvertFilterOptionArgs() []string {
	opts := r.exportFilterOptionsMap()
	keys := []string{
		"UseLosslessCompression",
		"ReduceImageResolution",
		"EmbedStandardFonts",
		"ExportBookmarks",
		"ExportNotes",
		"ExportNotesInMargin",
		"SelectPdfVersion",
	}
	if r.BookmarkDestinations {
		keys = append(keys, "ExportBookmarksToPDFDestination", "UseTaggedPDF")
	}
	args := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		args = append(args, "--filter-option", k+"="+opts[k].Value)
	}
	return args
}

func (r LibreOfficeRenderer) unoserverEnabled() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PAPER_UNOSERVER_ENABLED")), "false") {
		return false
	}
	return true
}

func (r LibreOfficeRenderer) resolveUnoserverAddr() string {
	addr := strings.TrimSpace(r.UnoserverAddr)
	if addr == "" {
		addr = strings.TrimSpace(os.Getenv("UNOSERVER_ADDR"))
	}
	if addr == "" {
		addr = defaultUnoserverAddr
	}
	return addr
}

func (r LibreOfficeRenderer) resolveUnoconvertBinary() string {
	if !r.unoserverEnabled() {
		return ""
	}
	binary := strings.TrimSpace(r.UnoconvertBinary)
	if binary == "" {
		binary = strings.TrimSpace(os.Getenv("UNOCONVERT_BIN"))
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
	for _, name := range []string{"unoconvert"} {
		if found, err := exec.LookPath(name); err == nil {
			return found
		}
	}
	if runtime.GOOS != "windows" {
		for _, candidate := range []string{"/usr/local/bin/unoconvert", "/usr/bin/unoconvert"} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func unoserverReachable(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Available reports whether either a reachable unoserver/unoconvert daemon
// or a local LibreOffice binary can be located on this host.
func (r LibreOfficeRenderer) Available() bool {
	if bin := r.resolveUnoconvertBinary(); bin != "" && unoserverReachable(r.resolveUnoserverAddr()) {
		return true
	}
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

func buildLocaleEnv(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra)+3)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "LC_ALL=") || strings.HasPrefix(kv, "SAL_USE_VCLPLUGIN=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "LANG=zh_CN.UTF-8", "LC_ALL=zh_CN.UTF-8", "SAL_USE_VCLPLUGIN=svp")
	env = append(env, extra...)
	return env
}

func (r LibreOfficeRenderer) buildUnoconvertArgs(host, port, inputPath, outputPDF string) []string {
	args := []string{
		"--host", host,
		"--port", port,
		"--convert-to", "pdf",
	}
	args = append(args, r.unoconvertFilterOptionArgs()...)
	args = append(args, inputPath, outputPDF)
	return args
}

func (r LibreOfficeRenderer) renderViaUnoconvert(ctx context.Context, binary, addr, absoluteInput, outputPDF string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid unoserver addr %q: %w", addr, err)
	}
	args := r.buildUnoconvertArgs(host, port, absoluteInput, outputPDF)
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = buildLocaleEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("unoconvert: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if info, err := os.Stat(outputPDF); err != nil || info.Size() == 0 {
		return fmt.Errorf("unoconvert did not produce non-empty PDF")
	}
	return nil
}

// sanitizeDocxDuplicateZipEntries 在 .docx 存在重复 ZIP 条目（如部分 WPS/Word 稿件重复写入 docProps/core.xml）时
// 生成去重后的临时副本（保留同名，确保 --outdir 输出 PDF 文件名一致），避免 LibreOffice/unoserver 报错无法加载。
func sanitizeDocxDuplicateZipEntries(path string) (string, func(), error) {
	noop := func() {}
	if !strings.EqualFold(filepath.Ext(path), ".docx") {
		return path, noop, nil
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return path, noop, nil
	}
	defer zr.Close()

	lastIdx := make(map[string]int, len(zr.File))
	hasDup := false
	for i, f := range zr.File {
		if _, exists := lastIdx[f.Name]; exists {
			hasDup = true
		}
		lastIdx[f.Name] = i
	}
	if !hasDup {
		return path, noop, nil
	}

	tmpDir, err := os.MkdirTemp("", "paper-docx-dedup-")
	if err != nil {
		return "", noop, fmt.Errorf("create dedup temp dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	dstPath := filepath.Join(tmpDir, filepath.Base(path))
	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		cleanup()
		return "", noop, fmt.Errorf("create dedup docx: %w", err)
	}
	zw := zip.NewWriter(outFile)
	for i, f := range zr.File {
		if lastIdx[f.Name] != i {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			cleanup()
			return "", noop, fmt.Errorf("open zip entry %q: %w", f.Name, err)
		}
		hdr := &zip.FileHeader{
			Name:     f.Name,
			Method:   f.Method,
			Modified: f.Modified,
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = rc.Close()
			_ = zw.Close()
			_ = outFile.Close()
			cleanup()
			return "", noop, fmt.Errorf("create zip entry %q: %w", f.Name, err)
		}
		if _, err := io.Copy(w, rc); err != nil {
			_ = rc.Close()
			_ = zw.Close()
			_ = outFile.Close()
			cleanup()
			return "", noop, fmt.Errorf("copy zip entry %q: %w", f.Name, err)
		}
		_ = rc.Close()
	}
	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		cleanup()
		return "", noop, fmt.Errorf("finalize dedup docx: %w", err)
	}
	if err := outFile.Close(); err != nil {
		cleanup()
		return "", noop, fmt.Errorf("close dedup docx: %w", err)
	}
	return dstPath, cleanup, nil
}

func (r LibreOfficeRenderer) RenderPDF(ctx context.Context, path, output string) (PDFArtifact, error) {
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
	pdf := filepath.Join(output, strings.TrimSuffix(filepath.Base(absolute), filepath.Ext(absolute))+".pdf")

	renderInput, cleanupInput, err := sanitizeDocxDuplicateZipEntries(absolute)
	if err != nil {
		return PDFArtifact{}, err
	}
	defer cleanupInput()

	sem := getLibreOfficeSemaphore()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return PDFArtifact{}, ctx.Err()
	}

	var unoconvertErr error
	if unoBin := r.resolveUnoconvertBinary(); unoBin != "" {
		addr := r.resolveUnoserverAddr()
		if unoserverReachable(addr) {
			if err := r.renderViaUnoconvert(ctx, unoBin, addr, renderInput, pdf); err == nil {
				return PDFArtifact{Path: pdf}, nil
			} else {
				unoconvertErr = err
				_ = os.Remove(pdf)
			}
		}
	}

	binary := r.resolveBinary()
	if binary == "" {
		if unoconvertErr != nil {
			return PDFArtifact{}, fmt.Errorf("local LibreOffice engine unavailable (unoconvert failed: %w)", unoconvertErr)
		}
		return PDFArtifact{}, fmt.Errorf("local LibreOffice engine unavailable")
	}
	lastLog, err := r.runSofficeOnce(ctx, binary, renderInput, output, pdf)
	if err != nil {
		if unoconvertErr != nil {
			return PDFArtifact{}, fmt.Errorf("local pagination: %w (unoconvert fallback: %v)", err, unoconvertErr)
		}
		return PDFArtifact{}, fmt.Errorf("local pagination: %w", err)
	}
	if info, statErr := os.Stat(pdf); statErr == nil && info.Size() > 0 {
		return PDFArtifact{Path: pdf}, nil
	}
	// 冷启动/临时 profile 竞态偶发退出码 0 但未落盘 PDF，短暂退避后自动重试 1 次
	if ctx.Err() == nil {
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return PDFArtifact{}, ctx.Err()
		}
		retryLog, retryErr := r.runSofficeOnce(ctx, binary, renderInput, output, pdf)
		if retryLog != "" {
			lastLog = retryLog
		}
		if retryErr != nil {
			return PDFArtifact{}, fmt.Errorf("local pagination retry: %w", retryErr)
		}
		if info, statErr := os.Stat(pdf); statErr == nil && info.Size() > 0 {
			return PDFArtifact{Path: pdf}, nil
		}
	}
	if lastLog != "" {
		if len(lastLog) > 500 {
			lastLog = lastLog[:500]
		}
		return PDFArtifact{}, fmt.Errorf("local pagination did not produce PDF (soffice output: %s)", lastLog)
	}
	return PDFArtifact{}, fmt.Errorf("local pagination did not produce PDF")
}

func (r LibreOfficeRenderer) runSofficeOnce(ctx context.Context, binary, renderInput, output, _ string) (string, error) {
	profile, err := os.MkdirTemp("", "paper-lo-profile-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(profile)
	profilePath := filepath.ToSlash(profile)
	if !strings.HasPrefix(profilePath, "/") {
		profilePath = "/" + profilePath
	}
	profileURL := (&url.URL{Scheme: "file", Path: profilePath}).String()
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
		renderInput,
	)
	command.Env = buildLocaleEnv("HOME=" + profile)
	out, err := command.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		return trimmed, fmt.Errorf("%w: %s", err, trimmed)
	}
	return trimmed, nil
}

const (
	// DefaultPDFCacheDir 与预览接口共享按源 DOCX SHA256 索引的渲染 PDF 缓存目录。
	DefaultPDFCacheDir = "uploads/workflow_outputs/.preview_pdf_cache"
	PDFCacheVersion    = "v1"
)

// SharedCachedPDFPath 返回源 DOCX SHA256 对应的共享 PDF 缓存路径。
func SharedCachedPDFPath(cacheDir, docxSHA string) string {
	dir := strings.TrimSpace(cacheDir)
	if dir == "" {
		dir = DefaultPDFCacheDir
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s.pdf", strings.TrimSpace(docxSHA), PDFCacheVersion))
}

// StoreSharedPDFCache 将已渲染的非空 PDF 原子写入共享缓存，供后续预检与预览秒开复用。
func StoreSharedPDFCache(cacheDir, docxSHA, srcPDF string) error {
	sha := strings.TrimSpace(docxSHA)
	if sha == "" || strings.TrimSpace(srcPDF) == "" {
		return nil
	}
	info, err := os.Stat(srcPDF)
	if err != nil || info.Size() == 0 {
		return fmt.Errorf("cache source pdf missing or empty")
	}
	dst := SharedCachedPDFPath(cacheDir, sha)
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	if existInfo, statErr := os.Stat(dst); statErr == nil && existInfo.Size() > 0 {
		return nil
	}
	return copyPDFAtomically(srcPDF, dst)
}

// LoadSharedPDFCache 若存在匹配源 DOCX SHA256 的非空缓存 PDF，则拷贝到 dstPDF 并返回 true。
func LoadSharedPDFCache(cacheDir, docxSHA, dstPDF string) (bool, error) {
	sha := strings.TrimSpace(docxSHA)
	if sha == "" || strings.TrimSpace(dstPDF) == "" {
		return false, nil
	}
	src := SharedCachedPDFPath(cacheDir, sha)
	info, err := os.Stat(src)
	if err != nil || info.Size() == 0 {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(dstPDF), 0700); err != nil {
		return false, err
	}
	if err := copyPDFAtomically(src, dstPDF); err != nil {
		return false, err
	}
	return true, nil
}

func copyPDFAtomically(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmpDst := dst + fmt.Sprintf(".%d.tmp", time.Now().UnixNano())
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
