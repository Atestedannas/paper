package fileprocessor

import (
	"archive/zip"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestD5ManualRetentionOnRealFixture(t *testing.T) {
	tmpDir := t.TempDir()
	userPath := filepath.Join(tmpDir, "user.docx")
	templatePath := filepath.Join(tmpDir, "template.docx")
	outputPath := filepath.Join(tmpDir, "formatted.docx")

	copyFile(t, repoFixturePath(t, "uploads", "user.docx"), userPath)
	copyFile(t, repoFixturePath(t, "uploads", "template.docx"), templatePath)

	formatter := NewStrictTemplateFormatter()
	if _, err := formatter.Format(context.Background(), SingleTemplateFormatConfig{
		UserPaperPath: userPath,
		TemplatePath:  templatePath,
		OutputPath:    outputPath,
	}); err != nil {
		t.Fatalf("Format() error = %v", err)
	}

	// Student-authored, non-empty header/footer content must survive: it is
	// retained with its original part bytes instead of being overwritten.
	for _, want := range []struct{ name, text string }{
		{"word/header8.xml", "重庆人文科技学院"},
		{"word/footer6.xml", "11"},
		{"word/footer8.xml", "1"},
	} {
		xmlText := readDocxEntry(t, outputPath, want.name)
		joined := strings.Join(extractDocxTextNodes(xmlText), "")
		if !strings.Contains(joined, want.text) {
			t.Fatalf("D5: student content in %s was lost (want %q inside %q): %s", want.name, want.text, joined, xmlText)
		}
	}

	// The reference-aware merge must still activate the template-adoption
	// path: a slot whose student part is an empty placeholder adopts the
	// template part (copied under a fresh, non-conflicting part name).
	adopted := 0
	for name := range readAllHeaderFooterParts(outputPath) {
		if strings.Contains(name, "_template1") {
			adopted++
		}
	}
	if adopted == 0 {
		t.Fatalf("D5: template adoption path did not copy any header/footer part into the output package")
	}
}

func readAllHeaderFooterParts(docxPath string) map[string]string {
	parts := map[string]string{}
	zr, err := zip.OpenReader(docxPath)
	if err != nil {
		return parts
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "word/") {
			continue
		}
		if !strings.HasPrefix(filepath.Base(f.Name), "header") && !strings.HasPrefix(filepath.Base(f.Name), "footer") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			continue
		}
		parts[f.Name] = string(b)
	}
	return parts
}
