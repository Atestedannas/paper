package fileprocessor

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeZipForPackageTest(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatalf("create zip entry %q: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatalf("write zip entry %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	return path
}

func TestOoxmlReadDocxEntriesSuccessAndSecurityLimits(t *testing.T) {
	t.Run("reads valid package entries", func(t *testing.T) {
		path := writeZipForPackageTest(t, map[string]string{
			"[Content_Types].xml": "<Types/>",
			"_rels/.rels":         "<Relationships/>",
			"word/document.xml":   "<w:document/>",
		})
		got, err := ooxmlReadDocxEntries(path)
		if err != nil {
			t.Fatalf("ooxmlReadDocxEntries() error = %v", err)
		}
		if len(got) != 3 || string(got["word/document.xml"]) != "<w:document/>" {
			t.Fatalf("unexpected entries: %#v", got)
		}
	})

	t.Run("rejects unsafe path traversal entry", func(t *testing.T) {
		path := writeZipForPackageTest(t, map[string]string{
			"word/../evil.xml": "payload",
		})
		if _, err := ooxmlReadDocxEntries(path); err == nil || !strings.Contains(err.Error(), "unsafe zip entry") {
			t.Fatalf("expected unsafe entry error, got %v", err)
		}
	})

	t.Run("rejects entry count exceeding limit", func(t *testing.T) {
		path := writeZipForPackageTest(t, map[string]string{
			"a.xml": "1",
			"b.xml": "2",
			"c.xml": "3",
		})
		if _, err := ooxmlReadDocxEntriesWithLimits(path, 2, 1024, 4096); err == nil || !strings.Contains(err.Error(), "entry count") {
			t.Fatalf("expected entry count error, got %v", err)
		}
	})

	t.Run("rejects single entry exceeding byte limit", func(t *testing.T) {
		path := writeZipForPackageTest(t, map[string]string{
			"word/document.xml": strings.Repeat("a", 64),
		})
		if _, err := ooxmlReadDocxEntriesWithLimits(path, 10, 32, 1024); err == nil || !strings.Contains(err.Error(), "exceeds max entry size") {
			t.Fatalf("expected max entry size error, got %v", err)
		}
	})

	t.Run("rejects total uncompressed size exceeding limit", func(t *testing.T) {
		path := writeZipForPackageTest(t, map[string]string{
			"word/a.xml": strings.Repeat("a", 40),
			"word/b.xml": strings.Repeat("b", 40),
		})
		if _, err := ooxmlReadDocxEntriesWithLimits(path, 10, 64, 60); err == nil || !strings.Contains(err.Error(), "exceeds max total") {
			t.Fatalf("expected max total size error, got %v", err)
		}
	})
}
