package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
)

func TestFormatTemplateDocumentPathResolvesStoredUploadWhenColumnsAreEmpty(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	id := uuid.New()
	path := filepath.Join("uploads", "templates", id.String(), "template.docx")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("docx"), 0644); err != nil {
		t.Fatal(err)
	}

	got := formatTemplateDocumentPath(model.FormatTemplate{ID: id})
	if got != path {
		t.Fatalf("formatTemplateDocumentPath() = %q, want %q", got, path)
	}
}
