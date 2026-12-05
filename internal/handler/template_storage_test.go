package handler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"gorm.io/gorm"
)

func TestPersistTemplateDOCXUsesStableTemplateDirectory(t *testing.T) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	testDirectory := t.TempDir()
	t.Cleanup(func() { _ = os.Chdir(workingDirectory) })
	if err := os.Chdir(testDirectory); err != nil {
		t.Fatal(err)
	}

	source := filepath.Join(t.TempDir(), "upload.docx")
	if err := os.WriteFile(source, []byte("docx bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	templateID := uuid.New()
	path, err := persistTemplateDOCX(templateID, source)
	if err != nil {
		t.Fatalf("persistTemplateDOCX() error = %v", err)
	}
	want := filepath.Join("uploads", "templates", templateID.String(), "template.docx")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "docx bytes" {
		t.Fatalf("stored content = %q, err = %v", content, err)
	}
}

func TestResolveWorkflowFormatTemplateIDRejectsZeroUUID(t *testing.T) {
	const zero = "00000000-0000-0000-0000-000000000000"
	if id, err := resolveWorkflowFormatTemplateID(zero, ""); err == nil {
		t.Errorf("resolveWorkflowFormatTemplateID(%q) = %s, nil, want invalid selected template error", zero, id)
	}
}

func TestResolveWorkflowFormatTemplateIDAcceptsUniversityID(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (
		id text PRIMARY KEY, template_id text, name text, university_id integer,
		document_type text, subject text, file_path text, source text, version text,
		is_public integer DEFAULT 1, is_active integer, format_rules text, owner_user_id text,
		parsed_from_paper_id text, parse_confidence real, usage_count integer,
		success_rate real, golden_template_path text, description text,
		created_at datetime, updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	database.DB = db
	templatePath := filepath.Join(t.TempDir(), "template.docx")
	if err := os.WriteFile(templatePath, []byte("docx bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	templateID := uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, name, university_id, document_type, is_active, format_rules, file_path)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, templateID, "school-template", "School template", 3, "本科论文", true, `{}`, templatePath).Error; err != nil {
		t.Fatal(err)
	}
	for _, public := range []bool{false, true} {
		if err := db.Exec(`INSERT INTO format_templates
			(id, university_id, document_type, is_active, is_public, owner_user_id, file_path, updated_at)
			VALUES (?, 3, '本科论文', 1, ?, ?, ?, '2027-01-01')`, uuid.New(), public, uuid.New(), templatePath).Error; err != nil {
			t.Fatal(err)
		}
	}

	resolved, err := resolveWorkflowFormatTemplateID("3", "")
	if err != nil {
		t.Fatalf("resolve university template: %v", err)
	}
	if resolved != templateID {
		t.Fatalf("resolved = %s, want %s", resolved, templateID)
	}
}

func TestResolveWorkflowFormatTemplateIDSkipsLatestTemplateWithoutDOCX(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (
		id text PRIMARY KEY, university_id integer, document_type text, is_active integer,
		file_path text, golden_template_path text, updated_at datetime, is_public integer DEFAULT 1, owner_user_id text
	)`).Error; err != nil {
		t.Fatal(err)
	}
	database.DB = db
	templatePath := filepath.Join(t.TempDir(), "template.docx")
	if err := os.WriteFile(templatePath, []byte("docx bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	usableID := uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, university_id, document_type, is_active, file_path, updated_at)
		VALUES (?, 5, '本科论文', 1, ?, '2026-07-22')`, usableID, templatePath).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO format_templates
		(id, university_id, document_type, is_active, updated_at)
		VALUES (?, 5, '本科论文', 1, '2026-07-23')`, uuid.New()).Error; err != nil {
		t.Fatal(err)
	}

	resolved, err := resolveWorkflowFormatTemplateID("5", "")
	if err != nil {
		t.Fatal(err)
	}
	if resolved != usableID {
		t.Fatalf("resolved = %s, want usable template %s", resolved, usableID)
	}
}

func TestResolveWorkflowFormatTemplateIDRejectsRulesOnlyTemplate(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (
		id text PRIMARY KEY, university_id integer, document_type text, is_active integer,
		file_path text, golden_template_path text, updated_at datetime, is_public integer DEFAULT 1, owner_user_id text
	)`).Error; err != nil {
		t.Fatal(err)
	}
	database.DB = db
	templateID := uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, university_id, document_type, is_active, updated_at)
		VALUES (?, 5, '本科论文', 1, '2026-07-23')`, templateID).Error; err != nil {
		t.Fatal(err)
	}

	_, err = resolveWorkflowFormatTemplateID("5", "")
	if err == nil || !strings.Contains(err.Error(), "模板文件缺失") {
		t.Fatalf("rules-only template must be rejected, got %v", err)
	}
}
