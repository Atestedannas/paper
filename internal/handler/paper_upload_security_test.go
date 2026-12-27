package handler

import (
	"archive/zip"
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/paper-format-checker/backend/internal/config"
)

func buildMultipartFileHeader(t *testing.T, filename string, content []byte) (*gin.Context, *multipart.FileHeader) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/paper/upload", &buf)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	fh, err := c.FormFile("file")
	if err != nil {
		t.Fatal(err)
	}
	return c, fh
}

func TestSanitizeUploadedFilenameBlocksTraversal(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{raw: "thesis.docx", want: "thesis.docx", ok: true},
		{raw: "../../../etc/evil.docx", want: "evil.docx", ok: true},
		{raw: `..\..\windows\system32\evil.docx`, want: "evil.docx", ok: true},
		{raw: "..", ok: false},
		{raw: ".", ok: false},
		{raw: "   ", ok: false},
		{raw: "bad\x00name.docx", ok: false},
	}

	for _, tc := range cases {
		got, err := sanitizeUploadedFilename(tc.raw)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Fatalf("sanitizeUploadedFilename(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
			}
		} else if err == nil {
			t.Fatalf("sanitizeUploadedFilename(%q) succeeded with %q, want error", tc.raw, got)
		}
	}
}

func TestSaveUploadedFilePreventsPathTraversalAndRejectsBadPaperID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	uploadRoot := filepath.Join(root, "uploads")
	if err := os.MkdirAll(uploadRoot, 0755); err != nil {
		t.Fatal(err)
	}

	h := &PaperHandler{config: &config.Config{File: config.FileConfig{UploadPath: uploadRoot, MaxSize: 10 << 20}}}
	docxBytes := makeTestDocxPayload(t)

	// 恶意文件名会被清洗为纯基名并加上 UUID 前缀，严格落盘在 uploadRoot/<paperID> 内
	c, fh := buildMultipartFileHeader(t, "../../../escaped.docx", docxBytes)
	savedPath, err := h.saveUploadedFile(c, fh, "paper-123")
	if err != nil {
		t.Fatalf("saveUploadedFile failed unexpectedly: %v", err)
	}
	expectedDir, _ := filepath.Abs(filepath.Join(uploadRoot, "paper-123"))
	if !pathWithinRoot(savedPath, expectedDir) {
		t.Fatalf("savedPath %q escaped expected dir %q", savedPath, expectedDir)
	}
	if _, statErr := os.Stat(filepath.Join(root, "escaped.docx")); !os.IsNotExist(statErr) {
		t.Fatalf("traversal file should never be written outside uploadRoot")
	}
	if !strings.HasSuffix(filepath.Base(savedPath), "_escaped.docx") {
		t.Fatalf("saved filename %q should use uuid prefix + sanitized base name", filepath.Base(savedPath))
	}

	// 非法 paperID 直接拒绝
	c2, fh2 := buildMultipartFileHeader(t, "thesis.docx", docxBytes)
	if _, err := h.saveUploadedFile(c2, fh2, ".."); err == nil {
		t.Fatalf("expected saveUploadedFile to reject paperID=..")
	}
}

func makeTestDocxPayload(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>hello</w:t></w:r></w:p></w:body></w:document>`,
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
