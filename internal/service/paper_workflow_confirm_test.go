package service

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPaperWorkflowConfirmJobValidatesDeliverableState(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ddls := []string{
		`CREATE TABLE papers (id text PRIMARY KEY, user_id text, title text, description text, file_path text, file_name text, file_size integer, file_type text, selected_template_id text, parsed_info text, auto_detected_templates text, corrected_file_path text, latest_job_id text, status text, deleted_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE compiled_templates (id text PRIMARY KEY, school_id text, template_name text, template_version text, source_file_path text, skeleton_path text, manifest_json text, block_catalog_json text, style_profiles_json text, mapping_contract_json text, verification_rules_json text, patch_targets_json text, status text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE paper_workflow_jobs (id text PRIMARY KEY, paper_id text, user_id text, compiled_template_id text, status text, stage text, download_path text, verify_result_json text, result_summary_json text, confirmed integer DEFAULT 0, created_at datetime, updated_at datetime)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}

	userID := uuid.New()
	paperID := uuid.New()
	tmplID := uuid.New()
	docxPath := filepath.Join(t.TempDir(), "out.docx")
	if err := os.WriteFile(docxPath, []byte("mock"), 0600); err != nil {
		t.Fatal(err)
	}

	_ = db.Create(&model.Paper{ID: paperID, UserID: userID, FileName: "src.docx"})
	_ = db.Create(&model.CompiledTemplate{ID: tmplID, SchoolID: "test", TemplateName: "t", TemplateVersion: "1"})

	uploadedJobID := uuid.New()
	failedJobID := uuid.New()
	manualReviewJobID := uuid.New()
	verifiedJobID := uuid.New()

	for _, job := range []model.PaperWorkflowJob{
		{ID: uploadedJobID, PaperID: paperID, UserID: userID, CompiledTemplateID: tmplID, Status: string(workflow.StatusUploaded), Stage: "queued", DownloadPath: docxPath, VerifyResultJSON: "{}", ResultSummaryJSON: "{}"},
		{ID: failedJobID, PaperID: paperID, UserID: userID, CompiledTemplateID: tmplID, Status: string(workflow.StatusFailed), Stage: workflow.StagePatchAttempted, DownloadPath: docxPath, VerifyResultJSON: "{}", ResultSummaryJSON: "{}"},
		{ID: manualReviewJobID, PaperID: paperID, UserID: userID, CompiledTemplateID: tmplID, Status: string(workflow.StatusManualReview), Stage: workflow.StageManualReview, DownloadPath: docxPath, VerifyResultJSON: "{}", ResultSummaryJSON: "{}"},
		{ID: verifiedJobID, PaperID: paperID, UserID: userID, CompiledTemplateID: tmplID, Status: string(workflow.StatusVerifiedPass), Stage: workflow.StageVerified, DownloadPath: docxPath, VerifyResultJSON: "{}", ResultSummaryJSON: "{}"},
	} {
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
	}

	svc := &paperWorkflowService{db: db}

	// 中间态/失败态必须拒绝确认
	for _, id := range []uuid.UUID{uploadedJobID, failedJobID} {
		if _, err := svc.ConfirmJob(id.String(), userID, true); !errors.Is(err, ErrJobNotReadyForConfirm) {
			t.Fatalf("ConfirmJob(%s) err = %v, want ErrJobNotReadyForConfirm", id, err)
		}
	}

	// 终态 manual_review / verified_pass 允许确认并持久化 confirmed=true
	for _, id := range []uuid.UUID{manualReviewJobID, verifiedJobID} {
		view, err := svc.ConfirmJob(id.String(), userID, true)
		if err != nil {
			t.Fatalf("ConfirmJob(%s) unexpected err: %v", id, err)
		}
		if view == nil || !view.Confirmed || !view.DownloadReady {
			t.Fatalf("ConfirmJob(%s) view = %+v, want confirmed=true and download_ready=true", id, view)
		}
	}
}
