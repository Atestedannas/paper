package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func legacyTemplateAccessTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openPaperServiceTestDB(t)
	previousDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previousDB })
	for _, query := range []string{
		`CREATE TABLE universities (id integer PRIMARY KEY, name text, abbr text)`,
		`CREATE TABLE format_templates (id text PRIMARY KEY, template_id text, name text, university_id integer,
			is_active integer, is_public integer, owner_user_id text, format_rules text, file_path text, updated_at datetime)`,
		`CREATE TABLE check_results (id text PRIMARY KEY, paper_id text, user_id text, template_id text,
			status text, issues text, differences text)`,
		`CREATE TABLE format_corrections (id text PRIMARY KEY, check_result_id text, created_at datetime)`,
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatalf("legacyTemplateAccessTestDB() create table: %v", err)
		}
	}
	return db
}

func TestLegacyUniversityTemplateSelectionExcludesStudentUploads(t *testing.T) {
	db := legacyTemplateAccessTestDB(t)
	publicID, privateID, ownerID := uuid.New(), uuid.New(), uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, university_id, is_active, is_public, owner_user_id, format_rules, updated_at)
		VALUES (?, ?, 1, 1, 1, NULL, '{}', '2026-01-01'),
		       (?, ?, 1, 1, 1, ?, '{}', '2030-01-01'),
		       (?, ?, 2, 1, 0, ?, '{}', '2030-01-01')`,
		publicID, uuid.NewString(), privateID, uuid.NewString(), ownerID, uuid.New(), uuid.NewString(), ownerID).Error; err != nil {
		t.Fatal(err)
	}
	got, err := activeTemplateForUniversity(1)
	if err != nil || got.ID != publicID {
		t.Errorf("activeTemplateForUniversity(1) = %s, %v, want official %s, nil", got.ID, err, publicID)
	}
	if got, err := activeTemplateForUniversity(2); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("activeTemplateForUniversity(2) = %s, %v, want record not found", got.ID, err)
	}
}

func TestLegacyTemplateUseAndReportRespectTemplateOwner(t *testing.T) {
	db := legacyTemplateAccessTestDB(t)
	userID, otherUserID := uuid.New(), uuid.New()
	paper := model.Paper{ID: uuid.New(), UserID: userID, Title: "Paper", FileName: "paper.docx",
		FilePath: "unopened.docx", FileType: "docx", FileSize: 1}
	if err := db.Create(&paper).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		owner         *uuid.UUID
		public        bool
		active        bool
		useAllowed    bool
		reportAllowed bool
	}{
		{name: "official public", public: true, active: true, useAllowed: true, reportAllowed: true},
		{name: "own private", owner: &userID, active: true, useAllowed: true, reportAllowed: true},
		{name: "other private", owner: &otherUserID, active: true},
		{name: "other owned with public flag", owner: &otherUserID, public: true, active: true},
		{name: "unowned private", active: true},
		{name: "inactive own archive", owner: &userID, active: false, reportAllowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			templateID, checkID := uuid.New(), uuid.New()
			// Authorized checks reach parsing; denied templates must be rejected before consuming private rules.
			if err := db.Exec(`INSERT INTO format_templates
				(id, template_id, name, is_active, is_public, owner_user_id, format_rules)
				VALUES (?, ?, ?, ?, ?, ?, 'not-json')`, templateID, uuid.NewString(), tc.name, tc.active, tc.public, tc.owner).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.Paper{}).Where("id = ?", paper.ID).Update("selected_template_id", templateID).Error; err != nil {
				t.Fatal(err)
			}
			for _, selected := range []uuid.UUID{templateID, uuid.Nil} {
				_, err := (PaperService{}).CheckPaperFormat(userID, paper.ID, selected)
				if tc.useAllowed {
					if err == nil || !strings.Contains(err.Error(), "unmarshal format rules") {
						t.Errorf("CheckPaperFormat(%s, %q) error = %v, want authorized parser error", selected, tc.name, err)
					}
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Errorf("CheckPaperFormat(%s, %q) error = %v, want inaccessible template", selected, tc.name, err)
				}
			}
			if err := db.Exec(`INSERT INTO check_results
				(id, paper_id, user_id, template_id, status, issues, differences)
				VALUES (?, ?, ?, ?, 'completed', '[]', '[]')`, checkID, paper.ID, userID, templateID).Error; err != nil {
				t.Fatal(err)
			}
			report, err := (PaperService{}).buildCheckReportData(userID, checkID)
			if tc.reportAllowed {
				if err != nil || report == nil || report.Template.ID != templateID {
					t.Errorf("buildCheckReportData(%q) = %v, %v, want accessible historical template", tc.name, report, err)
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) || report != nil {
				t.Errorf("buildCheckReportData(%q) = %v, %v, want inaccessible template", tc.name, report, err)
			}
		})
	}
}
