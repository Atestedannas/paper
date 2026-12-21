package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/model"
)

func TestWorkflowDiagnosesBeforeFormattingAndSurvivesFailedRun(t *testing.T) {
	t.Setenv("DEEPSEEK_ENABLED", "false")
	db := openPaperWorkflowServiceTestDB(t)
	path := filepath.Join(t.TempDir(), "paper.docx")
	writeMinimalWorkflowDocx(t, path, "原始内容、数据与题目不应被诊断修改")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewPaperWorkflowServiceWithOutputRoot(db, t.TempDir())
	view, err := svc.CreatePaperJob(context.Background(), CreatePaperJobInput{UserID: uuid.New(), FilePath: path, FileName: "paper.docx", FileType: "docx", ComplianceContext: formatcheck.Context{Target: formatcheck.Target{Kind: "school", Name: "示例学校"}}})
	if err != nil {
		t.Fatal(err)
	}
	if view.FormatCompliance == nil || len(view.FormatCompliance.Checks) != 24 || view.FormatCompliance.Source.SHA256 == "" || view.FormatCompliance.Template.SHA256 != "" || view.DownloadReady {
		t.Fatalf("CreatePaperJob()=%+v, want bound diagnosis before any output", view)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Error("CreatePaperJob() modified the manuscript during diagnosis")
	}
	if _, err := svc.RunJob(context.Background(), view.ID.String(), view.UserID); err == nil {
		t.Fatal("RunJob(no independent template) error=nil, want existing independent-template rejection")
	}
	view, err = svc.GetJobForUser(view.ID.String(), view.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if view.FormatCompliance == nil || view.FormatCompliance.Context.Target.Name != "示例学校" || view.FormatCompliance.Accepted || view.FormatCompliance.Checks[0].Status != formatcheck.Missing {
		t.Fatalf("RunJob(no template) diagnosis=%+v, want persisted missing-template diagnosis", view.FormatCompliance)
	}
}

func TestWorkflowChangedSourceRejectsBeforeWritingAndClearsStalePass(t *testing.T) {
	db := openPaperWorkflowServiceTestDB(t)
	path, outputRoot := filepath.Join(t.TempDir(), "paper.docx"), t.TempDir()
	writeMinimalWorkflowDocx(t, path, "原始版本")
	svc := NewPaperWorkflowServiceWithOutputRoot(db, outputRoot)
	view, err := svc.CreatePaperJob(context.Background(), CreatePaperJobInput{UserID: uuid.New(), FilePath: path, FileName: "paper.docx", FileType: "docx"})
	if err != nil {
		t.Fatal(err)
	}
	originalSHA := view.FormatCompliance.Source.SHA256
	if err := db.Model(&model.PaperWorkflowJob{}).Where("id = ?", view.ID).Updates(map[string]any{"download_path": path, "confirmed": true, "result_summary_json": `{"passed":true,"total_changes":8}`}).Error; err != nil {
		t.Fatal(err)
	}
	writeMinimalWorkflowDocx(t, path, "用户在任务建立后替换的版本")
	_, err = svc.RunJob(context.Background(), view.ID.String(), view.UserID)
	if !errors.Is(err, ErrWorkflowInputsChanged) {
		t.Fatalf("RunJob(changed source) error=%v, want ErrWorkflowInputsChanged", err)
	}
	view, err = svc.GetJobForUser(view.ID.String(), view.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if view.FormatCompliance.Checks[23].Status != formatcheck.Conflict || view.FormatCompliance.Source.SHA256 != originalSHA || view.VerifyPass || view.DownloadReady || view.Confirmed {
		t.Fatalf("GetJob(changed source)=%+v, want original binding, conflict and no stale download/pass", view)
	}
	entries, err := os.ReadDir(outputRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("RunJob(changed source) output entries=%v, want no formatter writes", entries)
	}
}

func TestWorkflowFinalEvidenceIsBoundAndDoesNotPromotePartialChecks(t *testing.T) {
	report := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: strings.Repeat("a", 64)}, formatcheck.Artifact{SHA256: strings.Repeat("b", 64)}, "now")
	audit := workflowRuleAudit{OutputSHA: strings.Repeat("c", 64), Entries: []workflowRuleTrace{
		{RuleID: "style.body.font_hansi", Verification: "not_applicable"},
		{RuleID: "style.body.font_ascii", Verification: "pass"},
		{RuleID: "toc.page_tab", Verification: "fail"},
	}}
	completeWorkflowFormatCompliance(&report, audit, verify.Result{Passed: true}, strings.Repeat("c", 64))
	if report.Checks[3].Status != formatcheck.NotVerified || report.Checks[6].Status != formatcheck.Fail || report.Checks[23].Status != formatcheck.NotVerified || report.Accepted || report.ProductionAccuracyClaim {
		t.Fatalf("completeWorkflowFormatCompliance(partial)=%+v, want partial C04/C24 and failed C07", report)
	}
	if report.Output.SHA256 != strings.Repeat("c", 64) || report.Checks[3].Evidence[0].ArtifactSHA256 != report.Output.SHA256 {
		t.Error("completeWorkflowFormatCompliance() did not bind final evidence to final output SHA")
	}
}

func TestWorkflowFinalRecheckRejectsInputsChangedDuringRun(t *testing.T) {
	db := openPaperWorkflowServiceTestDB(t)
	path := filepath.Join(t.TempDir(), "paper.docx")
	writeMinimalWorkflowDocx(t, path, "before")
	svc := NewPaperWorkflowServiceWithOutputRoot(db, t.TempDir())
	view, err := svc.CreatePaperJob(context.Background(), CreatePaperJobInput{UserID: uuid.New(), FilePath: path, FileType: "docx"})
	if err != nil {
		t.Fatal(err)
	}
	job := loadWorkflowJob(t, db, view.ID)
	if err := db.Preload("Paper").Preload("CompiledTemplate").First(&job, "id = ?", view.ID).Error; err != nil {
		t.Fatal(err)
	}
	report, err := svc.(*paperWorkflowService).preflightWorkflowFormatCompliance(context.Background(), &job)
	if err != nil {
		t.Fatal(err)
	}
	writeMinimalWorkflowDocx(t, path, "changed mid-run")
	err = svc.(*paperWorkflowService).verifyWorkflowFormatBindings(context.Background(), &job, report)
	if !errors.Is(err, ErrWorkflowInputsChanged) {
		t.Fatalf("verifyWorkflowFormatBindings(changed mid-run)=%v, want conflict", err)
	}
	job = loadWorkflowJob(t, db, view.ID)
	var stored verify.Result
	if err := json.Unmarshal([]byte(job.VerifyResultJSON), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.FormatCompliance == nil || stored.FormatCompliance.Checks[23].Status != formatcheck.Conflict || job.Status != string(workflow.StatusManualReview) {
		t.Fatalf("stored mid-run diagnosis=%+v, want conflict and manual review", stored)
	}
}

// This exercises the live service with an existing repository manuscript, not
// a human-labelled accuracy evaluation. It never calls an external renderer.
func TestWorkflowComplianceRealSample(t *testing.T) {
	input, template, output := os.Getenv("PAPER_DIAGNOSIS_INPUT"), os.Getenv("PAPER_DIAGNOSIS_TEMPLATE"), os.Getenv("PAPER_DIAGNOSIS_OUTPUT")
	if input == "" && template == "" && output == "" {
		t.Skip("set PAPER_DIAGNOSIS_INPUT, TEMPLATE and OUTPUT to existing local samples")
	}
	if input == "" || template == "" || output == "" {
		t.Fatal("all three PAPER_DIAGNOSIS paths are required")
	}
	t.Setenv("DEEPSEEK_ENABLED", "false")
	t.Setenv("PYTHON_SERVICE_URL", "")
	db := openPaperWorkflowServiceTestDB(t)
	if err := db.Exec(`CREATE TABLE format_templates (
		id text PRIMARY KEY, template_id text, name text, university_id integer, owner_user_id text,
		document_type text, subject text, file_path text, source text, version text,
		is_public integer, is_active integer, format_rules text,
		parsed_from_paper_id text, parse_confidence real, usage_count integer,
		success_rate real, golden_template_path text, description text,
		created_at datetime, updated_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	owner := uuid.New()
	if err := db.Create(&model.FormatTemplate{ID: id, TemplateID: "repository-engineering-sample", Name: filepath.Base(template), OwnerUserID: &owner, FilePath: template, GoldenTemplatePath: template, Version: "repository-sample", IsActive: true, IsPublic: false, FormatRules: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewPaperWorkflowServiceWithOutputRoot(db, output)
	created, err := svc.CreatePaperJob(context.Background(), CreatePaperJobInput{UserID: owner, FormatTemplateID: id, FilePath: input, FileName: filepath.Base(input), FileType: "docx"})
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.RunJob(context.Background(), created.ID.String(), created.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if view.FormatCompliance == nil || view.FormatCompliance.Phase != "post_format" || len(view.FormatCompliance.Checks) != 24 || view.FormatCompliance.Accepted || view.FormatCompliance.ProductionAccuracyClaim {
		t.Fatalf("RunJob(real sample) diagnosis=%+v, want 24 post-format checks without acceptance", view.FormatCompliance)
	}
	sha, err := workflowTemplateSHA(view.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if sha != view.FormatCompliance.Output.SHA256 {
		t.Fatalf("real output SHA=%s, diagnosis=%s", sha, view.FormatCompliance.Output.SHA256)
	}
	for _, check := range view.FormatCompliance.Checks {
		if check.Status == formatcheck.Pass {
			t.Errorf("RunJob(real sample) promoted incomplete group to pass: %+v", check)
		}
	}
	job := loadWorkflowJob(t, db, view.ID)
	if err := os.WriteFile(filepath.Join(output, "job-verification.json"), []byte(job.VerifyResultJSON), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(view, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "job-view.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("real sample output=%s status=%s; 24 groups, final SHA=%s, no production accuracy claim", view.DownloadPath, view.Status, sha)
}

func TestWorkflowPreflightClearsJobAndPaperDownloadReferences(t *testing.T) {
	svc, job, oldOutput := seedWorkflowPreflightOutputs(t)
	report, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job)
	if err != nil {
		t.Fatal(err)
	}
	if report.Source.SHA256 == "" || report.Template.SHA256 == "" {
		t.Fatalf("preflightWorkflowFormatCompliance() report=%+v, want both server-read bindings", report)
	}
	stored := loadWorkflowJob(t, svc.db, job.ID)
	var paper model.Paper
	if err := svc.db.First(&paper, "id = ?", job.PaperID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.DownloadPath != "" || stored.Confirmed || stored.ResultSummaryJSON != "{}" || paper.CorrectedFilePath != "" || paper.Status != string(workflow.StatusUploaded) {
		t.Errorf("preflightWorkflowFormatCompliance(valid rerun) download=%q confirmed=%t summary=%q paperDownload=%q paperStatus=%s, want empty references/summary, false confirmation and uploaded state", stored.DownloadPath, stored.Confirmed, stored.ResultSummaryJSON, paper.CorrectedFilePath, paper.Status)
	}
	if _, err := os.Stat(oldOutput); err != nil {
		t.Errorf("preflightWorkflowFormatCompliance(valid rerun) old output stat=%v, want retained file", err)
	}
}

func TestWorkflowPreflightMissingInputsClearAllOldResults(t *testing.T) {
	for _, kind := range []string{"source", "template"} {
		t.Run(kind, func(t *testing.T) {
			svc, job, oldOutput := seedWorkflowPreflightOutputs(t)
			var previous verify.Result
			if err := json.Unmarshal([]byte(job.VerifyResultJSON), &previous); err != nil {
				t.Fatal(err)
			}
			path, checkIndex := job.Paper.FilePath, 23
			if kind == "template" {
				path, checkIndex = job.CompiledTemplate.SourceFilePath, 0
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			_, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job)
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preflightWorkflowFormatCompliance(missing %s) error=%v, want wrapped os.ErrNotExist", kind, err)
			}
			stored := loadWorkflowJob(t, svc.db, job.ID)
			var result verify.Result
			if err := json.Unmarshal([]byte(stored.VerifyResultJSON), &result); err != nil {
				t.Fatal(err)
			}
			if result.FormatCompliance == nil {
				t.Fatal("preflightWorkflowFormatCompliance(missing input) has no persisted diagnosis")
			}
			check := result.FormatCompliance.Checks[checkIndex]
			if check.Status != formatcheck.Missing || len(check.Evidence) == 0 || check.Evidence[len(check.Evidence)-1].Actual != "unavailable" || result.Passed || result.FormatCompliance.Source.SHA256 != previous.FormatCompliance.Source.SHA256 || result.FormatCompliance.Template.SHA256 != previous.FormatCompliance.Template.SHA256 {
				t.Errorf("preflightWorkflowFormatCompliance(missing %s) result=%+v check=%+v, want missing evidence, original bindings and no old pass", kind, result, check)
			}
			var paper model.Paper
			if err := svc.db.First(&paper, "id = ?", job.PaperID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.DownloadPath != "" || stored.Confirmed || paper.CorrectedFilePath != "" || stored.Status != string(workflow.StatusManualReview) || paper.Status != string(workflow.StatusManualReview) {
				t.Errorf("preflightWorkflowFormatCompliance(missing %s) download=%q confirmed=%t paperDownload=%q jobStatus=%s paperStatus=%s, want empty references, false confirmation and manual review states", kind, stored.DownloadPath, stored.Confirmed, paper.CorrectedFilePath, stored.Status, paper.Status)
			}
			if _, err := os.Stat(oldOutput); err != nil {
				t.Errorf("preflightWorkflowFormatCompliance(missing %s) output stat=%v, want previous file preserved", kind, err)
			}
		})
	}
}

func TestWorkflowFinalRecheckPersistsMissingInputs(t *testing.T) {
	for _, kind := range []string{"source", "template"} {
		t.Run(kind, func(t *testing.T) {
			svc, job, _ := seedWorkflowPreflightOutputs(t)
			report, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job)
			if err != nil {
				t.Fatal(err)
			}
			path, checkIndex := job.Paper.FilePath, 23
			if kind == "template" {
				path, checkIndex = job.CompiledTemplate.SourceFilePath, 0
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := svc.verifyWorkflowFormatBindings(context.Background(), &job, report); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("verifyWorkflowFormatBindings(missing %s) error=%v, want wrapped os.ErrNotExist", kind, err)
			}
			stored := loadWorkflowJob(t, svc.db, job.ID)
			var result verify.Result
			if err := json.Unmarshal([]byte(stored.VerifyResultJSON), &result); err != nil {
				t.Fatal(err)
			}
			if result.FormatCompliance.Checks[checkIndex].Status != formatcheck.Missing || stored.Status != string(workflow.StatusManualReview) {
				t.Errorf("verifyWorkflowFormatBindings(missing %s) result=%+v status=%s, want persisted missing diagnosis and manual review", kind, result, stored.Status)
			}
		})
	}
}

func TestWorkflowPreflightSupportsLegacyResultAndRejectsCorruptJSON(t *testing.T) {
	svc, job, _ := seedWorkflowPreflightOutputs(t)
	job.VerifyResultJSON = `{"passed":true}`
	report, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job)
	if err != nil || report == nil || report.Source.SHA256 == "" || report.Template.SHA256 == "" || report.Accepted {
		t.Errorf("preflightWorkflowFormatCompliance(legacy result) report=%+v error=%v, want current server bindings and no acceptance", report, err)
	}
	job.VerifyResultJSON = `{"passed":true`
	if _, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job); err == nil {
		t.Error("preflightWorkflowFormatCompliance(corrupt JSON) error=nil, want explicit decode error")
	}
}

func TestWorkflowPreflightRollsBackWhenPaperInvalidationFails(t *testing.T) {
	svc, job, oldOutput := seedWorkflowPreflightOutputs(t)
	if err := svc.db.Exec(`CREATE TRIGGER fail_paper_result_clear BEFORE UPDATE OF corrected_file_path ON papers BEGIN SELECT RAISE(ABORT, 'paper invalidation failed'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job); err == nil {
		t.Fatal("preflightWorkflowFormatCompliance(paper update error) error=nil, want transactional invalidation failure")
	}
	stored := loadWorkflowJob(t, svc.db, job.ID)
	if stored.DownloadPath != oldOutput || !stored.Confirmed || stored.VerifyResultJSON != job.VerifyResultJSON {
		t.Errorf("preflightWorkflowFormatCompliance(paper update error) download=%q confirmed=%t originalVerifyRetained=%t, want original output %q, true confirmation and retained verification", stored.DownloadPath, stored.Confirmed, stored.VerifyResultJSON == job.VerifyResultJSON, oldOutput)
	}
}

func seedWorkflowPreflightOutputs(t *testing.T) (*paperWorkflowService, model.PaperWorkflowJob, string) {
	t.Helper()
	db := openPaperWorkflowServiceTestDB(t)
	dir := t.TempDir()
	input, template, output := filepath.Join(dir, "paper.docx"), filepath.Join(dir, "template.docx"), filepath.Join(dir, "previous.docx")
	writeMinimalWorkflowDocx(t, input, "原稿")
	writeMinimalWorkflowDocx(t, template, "模板规范")
	writeMinimalWorkflowDocx(t, output, "上次输出必须保留文件，但旧引用应失效")
	svc := NewPaperWorkflowServiceWithOutputRoot(db, t.TempDir()).(*paperWorkflowService)
	view, err := svc.CreatePaperJob(context.Background(), CreatePaperJobInput{UserID: uuid.New(), FilePath: input, FileName: "paper.docx", FileType: "docx"})
	if err != nil {
		t.Fatal(err)
	}
	templateSHA, err := workflowTemplateSHA(template)
	if err != nil {
		t.Fatal(err)
	}
	view.FormatCompliance.Template = formatcheck.Artifact{Name: "template.docx", SHA256: templateSHA}
	data, err := json.Marshal(verify.Result{Passed: true, FormatCompliance: view.FormatCompliance})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.CompiledTemplate{}).Where("id = ?", view.CompiledTemplateID).Updates(map[string]any{"school_id": "preflight-school", "source_file_path": template}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.PaperWorkflowJob{}).Where("id = ?", view.ID).Updates(map[string]any{"verify_result_json": string(data), "result_summary_json": `{"passed":true}`, "download_path": output, "confirmed": true, "status": string(workflow.StatusVerifiedPass), "stage": workflow.StageVerified}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Paper{}).Where("id = ?", view.PaperID).Updates(map[string]any{"corrected_file_path": output, "status": string(workflow.StatusVerifiedPass)}).Error; err != nil {
		t.Fatal(err)
	}
	var job model.PaperWorkflowJob
	if err := db.Preload("Paper").Preload("CompiledTemplate").First(&job, "id = ?", view.ID).Error; err != nil {
		t.Fatal(err)
	}
	return svc, job, output
}

func TestWorkflowPreflightBindsLegacyPaperToCurrentJob(t *testing.T) {
	svc, job, _ := seedWorkflowPreflightOutputs(t)
	if err := svc.db.Model(&model.Paper{}).Where("id = ?", job.PaperID).Update("latest_job_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.preflightWorkflowFormatCompliance(context.Background(), &job); err != nil {
		t.Fatal(err)
	}
	var paper model.Paper
	if err := svc.db.First(&paper, "id = ?", job.PaperID).Error; err != nil {
		t.Fatal(err)
	}
	if paper.LatestJobID == nil || *paper.LatestJobID != job.ID || paper.CorrectedFilePath != "" {
		t.Errorf("preflightWorkflowFormatCompliance(legacy paper) latestJobID=%v correctedPath=%q, want current job %s and empty path to disable filename fallback", paper.LatestJobID, paper.CorrectedFilePath, job.ID)
	}
}
