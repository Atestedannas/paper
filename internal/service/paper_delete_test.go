package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func TestDeletePaperRemovesOwnedFiles(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE papers (
		id TEXT PRIMARY KEY, user_id TEXT NOT NULL, title TEXT NOT NULL, description TEXT,
		file_path TEXT NOT NULL, file_name TEXT NOT NULL, file_size INTEGER NOT NULL,
		file_type TEXT NOT NULL, selected_template_id TEXT, latest_job_id TEXT, corrected_file_path TEXT, parsed_info TEXT,
		auto_detected_templates TEXT, status TEXT, deleted_at DATETIME,
		created_at DATETIME, updated_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	database.DB = db

	dir := t.TempDir()
	original := filepath.Join(dir, "original.docx")
	corrected := filepath.Join(dir, "corrected.docx")
	if err := os.WriteFile(original, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corrected, []byte("corrected"), 0o600); err != nil {
		t.Fatal(err)
	}
	userID := uuid.New()
	paper := model.Paper{
		ID: uuid.New(), UserID: userID, Title: "paper", FilePath: original,
		FileName: "paper.docx", FileSize: 8, FileType: "docx", CorrectedFilePath: corrected,
	}
	if err := db.Create(&paper).Error; err != nil {
		t.Fatal(err)
	}
	if err := (PaperService{}).DeletePaper(userID, paper.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{original, corrected} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("paper file still exists: %s", path)
		}
	}
}
