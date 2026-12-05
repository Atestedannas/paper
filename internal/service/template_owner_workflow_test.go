package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func TestCreatePaperJobUsesOnlyOwnerOrPublicSchoolTemplate(t *testing.T) {
	owner, other := uuid.New(), uuid.New()
	for _, tc := range []struct {
		name    string
		owner   *uuid.UUID
		public  bool
		user    uuid.UUID
		allowed bool
	}{
		{name: "student uses own private upload", owner: &owner, user: owner, allowed: true},
		{name: "another student cannot use private upload", owner: &owner, user: other},
		{name: "public flag cannot publish another student upload", owner: &owner, public: true, user: other},
		{name: "public school catalogue remains available", public: true, user: other, allowed: true},
		{name: "unowned private catalogue is not public", user: other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openPaperWorkflowServiceTestDB(t)
			if err := db.Exec(`CREATE TABLE format_templates (
				id text PRIMARY KEY, template_id text, name text, university_id integer, owner_user_id text,
				document_type text, subject text, file_path text, source text, version text,
				is_public integer, is_active integer, format_rules text,
				parsed_from_paper_id text, parse_confidence real, usage_count integer,
				success_rate real, golden_template_path text, description text,
				created_at datetime, updated_at datetime
			)`).Error; err != nil {
				t.Fatalf("create template fixture: %v", err)
			}
			templatePath := filepath.Join(t.TempDir(), "uploaded-template.docx")
			writeWorkflowTemplateDocxWithReferenceBreak(t, templatePath)
			templateID := uuid.New()
			if err := db.Exec(`INSERT INTO format_templates
				(id, template_id, name, owner_user_id, file_path, golden_template_path, version, is_active, is_public, format_rules)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, templateID, templateID.String(), "Uploaded school template", tc.owner,
				templatePath, templatePath, "1.0", true, tc.public, "{}").Error; err != nil {
				t.Fatalf("insert template fixture: %v", err)
			}
			input := filepath.Join(t.TempDir(), "paper.docx")
			writeMinimalWorkflowDocx(t, input, "1 Introduction")
			view, err := NewPaperWorkflowService(db).CreatePaperJob(context.Background(), CreatePaperJobInput{
				UserID: tc.user, FormatTemplateID: templateID, FilePath: input, FileName: "paper.docx", FileType: "docx",
			})
			if !tc.allowed {
				if view != nil || !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Errorf("CreatePaperJob(%s) = view:%v, err:%v, want nil and unavailable template", tc.name, view, err)
				}
				return
			}
			if err != nil || view == nil || view.FormatCompliance == nil {
				t.Fatalf("CreatePaperJob(%s) = view:%v, err:%v, want bound job", tc.name, view, err)
			}
			data, err := os.ReadFile(templatePath)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := view.FormatCompliance.Template.SHA256, fmt.Sprintf("%x", sha256.Sum256(data)); got != want {
				t.Errorf("CreatePaperJob(%s) template SHA = %q, want uploaded bytes %q", tc.name, got, want)
			}
			var paper model.Paper
			if err := db.First(&paper, "id = ?", view.PaperID).Error; err != nil {
				t.Fatal(err)
			}
			if paper.SelectedTemplateID == nil || *paper.SelectedTemplateID != templateID {
				t.Errorf("CreatePaperJob(%s) selected ID = %v, want %s", tc.name, paper.SelectedTemplateID, templateID)
			}
		})
	}
}
