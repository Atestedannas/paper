package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareRoleEvidenceUsesOriginalUploadUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "student.docx")
	want := []byte("original upload must remain the rendered evidence")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := prepareRoleEvidenceDOCX(path)
	if err != nil || got != path {
		t.Fatalf("prepareRoleEvidenceDOCX() = %q, %v", got, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(want) {
		t.Fatalf("role evidence altered original: %q, %v", after, err)
	}
}
