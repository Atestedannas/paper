package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/service"
	"gorm.io/gorm"
)

type fakePaperWorkflowService struct {
	job      *service.WorkflowJobView
	template *service.CompiledTemplateView
	diff     *service.WorkflowDiffPage
	err      error
}

func (f fakePaperWorkflowService) GetJobDiffForUser(id string, userID uuid.UUID, opts service.WorkflowDiffOptions) (*service.WorkflowDiffPage, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.diff, nil
}

func (f fakePaperWorkflowService) ConfirmJob(id string, userID uuid.UUID, confirmed bool) (*service.WorkflowJobView, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.job, nil
}

func (f fakePaperWorkflowService) GetTemplateProfileForReview(ctx context.Context, templateID string, userID uuid.UUID, isAdmin bool) (*service.TemplateProfileReviewView, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &service.TemplateProfileReviewView{TemplateCode: templateID, TemplateName: "demo-template"}, nil
}

func (f fakePaperWorkflowService) ConfirmTemplateProfile(ctx context.Context, input service.ConfirmTemplateProfileInput) (*service.TemplateProfileReviewView, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &service.TemplateProfileReviewView{TemplateCode: input.TemplateID, HasConfirmedOverrides: true}, nil
}

func (f fakePaperWorkflowService) CompileTemplate(context.Context, service.CompileTemplateInput) (*service.CompiledTemplateView, error) {
	return f.template, f.err
}

func (f fakePaperWorkflowService) CreatePaperJob(context.Context, service.CreatePaperJobInput) (*service.WorkflowJobView, error) {
	return f.job, f.err
}

func (f fakePaperWorkflowService) RunJob(context.Context, string, uuid.UUID) (*service.WorkflowJobView, error) {
	return f.job, f.err
}

func (f fakePaperWorkflowService) GetJob(id string) (*service.WorkflowJobView, error) {
	return f.job, f.err
}

func (f fakePaperWorkflowService) GetJobForUser(id string, userID uuid.UUID) (*service.WorkflowJobView, error) {
	return f.job, f.err
}

type fakeAsyncMetaWorkflowService struct {
	fakePaperWorkflowService
	metaCalls  int
	asyncCalls int
}

func (f *fakeAsyncMetaWorkflowService) GetJobMetaForUser(id string, userID uuid.UUID) (*service.WorkflowJobView, error) {
	f.metaCalls++
	return f.job, f.err
}

func (f *fakeAsyncMetaWorkflowService) RunJobAsync(ctx context.Context, id string, userID uuid.UUID) (*service.WorkflowJobView, error) {
	f.asyncCalls++
	return f.job, f.err
}

func TestPaperWorkflowHandlerAsyncRunAndMetaLoader(t *testing.T) {
	jobID := uuid.New()
	userID := uuid.New()
	svc := &fakeAsyncMetaWorkflowService{
		fakePaperWorkflowService: fakePaperWorkflowService{
			job: &service.WorkflowJobView{
				ID:     jobID,
				UserID: userID,
				Status: "running",
				Stage:  "running",
			},
		},
	}
	h := NewPaperWorkflowHandler(svc)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Next()
	})
	router.POST("/jobs/:job_id/run", h.RunJob)
	router.GET("/jobs/:job_id/download-status", h.GetDownloadStatus)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/jobs/"+jobID.String()+"/run?async=true", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async run status = %d, want 202; body=%s", rec.Code, rec.Body.String())
	}
	if svc.asyncCalls != 1 {
		t.Fatalf("expected RunJobAsync called once, got %d", svc.asyncCalls)
	}

	// 验证轻量下载状态接口走 GetJobMetaForUser
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/jobs/"+jobID.String()+"/download-status", nil)
	router.ServeHTTP(rec2, req2)
	if svc.metaCalls != 1 {
		t.Fatalf("expected GetJobMetaForUser called once, got %d", svc.metaCalls)
	}
}

func TestPaperWorkflowHandlerRunJobReturnsFrontendDownloadURL(t *testing.T) {
	jobID := uuid.New()
	userID := uuid.New()
	downloadURL := "/api/v2/jobs/" + jobID.String() + "/download"
	rec := performPaperWorkflowRunAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:          jobID,
			UserID:      userID,
			Status:      string(workflow.StatusVerifiedPass),
			Stage:       workflow.StageVerified,
			DownloadURL: downloadURL,
		},
	}), jobID.String(), userID)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if body := rec.Body.String(); !containsWorkflowHandlerText(body, `"job_id":"`+jobID.String()+`"`) || !containsWorkflowHandlerText(body, `"download_url":"`+downloadURL+`"`) {
		t.Fatalf("body = %q, want frontend job_id and download_url", body)
	}
}

func TestPaperWorkflowHandlerCompileTemplateReturnsFrontendTemplateID(t *testing.T) {
	templateID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowCompileAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		template: &service.CompiledTemplateView{
			ID:              templateID,
			SchoolID:        "school",
			TemplateName:    "template.docx",
			TemplateVersion: "runtime",
			Status:          "compiled",
		},
	}), userID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if body := rec.Body.String(); !containsWorkflowHandlerText(body, `"template_id":"`+templateID.String()+`"`) {
		t.Fatalf("body = %q, want frontend template_id", body)
	}
}

func TestPaperWorkflowHandlerDownloadJobServiceNilReturnsConflict(t *testing.T) {
	rec := performPaperWorkflowDownload(t, NewPaperWorkflowHandler(nil), uuid.New().String())

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
	if body := rec.Body.String(); body == "" || !containsWorkflowHandlerText(body, "job not ready for download") {
		t.Fatalf("body = %q, want job not ready message", body)
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsNonVerifiedPass(t *testing.T) {
	jobID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       uuid.New(),
			Status:       string(workflow.StatusPatched),
			Stage:        workflow.StagePatchAttempted,
			DownloadPath: "out/final.docx",
		},
	}), jobID.String(), uuid.New())

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestPaperWorkflowHandlerDownloadJobReturnsFileForVerifiedPass(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "final.docx")
	if err := os.WriteFile(path, []byte("docx bytes"), 0644); err != nil {
		t.Fatalf("write docx: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusVerifiedPass),
			Stage:        workflow.StageVerified,
			DownloadPath: "final.docx",
			Confirmed:    true,
		},
	}, root), jobID.String(), userID)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if rec.Body.String() != "docx bytes" {
		t.Fatalf("body = %q, want file bytes", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !containsWorkflowHandlerText(got, "final.docx") {
		t.Fatalf("Content-Disposition = %q, want final.docx", got)
	}
}

func TestPaperWorkflowHandlerDownloadJobAllowsManualReviewArtifact(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "draft.docx")
	if err := os.WriteFile(path, []byte("draft bytes"), 0644); err != nil {
		t.Fatalf("write draft docx: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusManualReview),
			Stage:        workflow.StageManualReview,
			DownloadPath: "draft.docx",
			Confirmed:    true,
		},
	}, root), jobID.String(), userID)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if rec.Body.String() != "draft bytes" {
		t.Fatalf("body = %q, want downloadable artifact", rec.Body.String())
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsMissingFile(t *testing.T) {
	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusVerifiedPass),
			Stage:        workflow.StageVerified,
			DownloadPath: "missing.docx",
		},
	}, t.TempDir()), jobID.String(), userID)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsInvalidID(t *testing.T) {
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		err: service.ErrInvalidJobID,
	}), "not-a-uuid", uuid.New())

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestPaperWorkflowHandlerDownloadJobReturnsNotFound(t *testing.T) {
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		err: gorm.ErrRecordNotFound,
	}), uuid.New().String(), uuid.New())

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestPaperWorkflowHandlerDownloadJobRequiresAuthenticatedUser(t *testing.T) {
	rec := performPaperWorkflowDownload(t, NewPaperWorkflowHandler(fakePaperWorkflowService{}), uuid.New().String())

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsRootEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatalf("create root: %v", err)
	}
	if err := os.WriteFile(filepath.Join(parent, "outside.docx"), []byte("outside"), 0644); err != nil {
		t.Fatalf("write outside docx: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusVerifiedPass),
			Stage:        workflow.StageVerified,
			DownloadPath: "../outside.docx",
		},
	}, root), jobID.String(), userID)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsNonDocx(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "final.pdf"), []byte("pdf bytes"), 0644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusVerifiedPass),
			Stage:        workflow.StageVerified,
			DownloadPath: "final.pdf",
		},
	}, root), jobID.String(), userID)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.docx")
	link := filepath.Join(root, "linked.docx")
	if err := os.WriteFile(target, []byte("docx bytes"), 0644); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusVerifiedPass),
			Stage:        workflow.StageVerified,
			DownloadPath: "linked.docx",
		},
	}, root), jobID.String(), userID)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsUnconfirmedArtifacts(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "artifact.docx")
	if err := os.WriteFile(path, []byte("docx bytes"), 0644); err != nil {
		t.Fatalf("write docx: %v", err)
	}

	cases := []struct {
		name   string
		status string
		stage  string
	}{
		{name: "verified_pass", status: string(workflow.StatusVerifiedPass), stage: workflow.StageVerified},
		{name: "manual_review", status: string(workflow.StatusManualReview), stage: workflow.StageManualReview},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobID := uuid.New()
			userID := uuid.New()
			rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
				job: &service.WorkflowJobView{
					ID:           jobID,
					UserID:       userID,
					Status:       tc.status,
					Stage:        tc.stage,
					DownloadPath: "artifact.docx",
					Confirmed:    false,
				},
			}, root), jobID.String(), userID)

			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusConflict, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "job_not_confirmed") {
				t.Fatalf("body = %q, want job_not_confirmed detail", rec.Body.String())
			}
		})
	}
}

func TestPaperWorkflowHandlerDownloadJobRejectsNonTerminalStatusEvenWhenConfirmedAndFileExists(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "artifact.docx")
	if err := os.WriteFile(path, []byte("docx bytes"), 0644); err != nil {
		t.Fatalf("write docx: %v", err)
	}

	cases := []struct {
		name   string
		status string
		stage  string
	}{
		{name: "patched", status: string(workflow.StatusPatched), stage: workflow.StagePatchAttempted},
		{name: "failed", status: string(workflow.StatusFailed), stage: workflow.StagePatchAttempted},
		{name: "uploaded", status: string(workflow.StatusUploaded), stage: "queued"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobID := uuid.New()
			userID := uuid.New()
			rec := performPaperWorkflowDownloadAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
				job: &service.WorkflowJobView{
					ID:           jobID,
					UserID:       userID,
					Status:       tc.status,
					Stage:        tc.stage,
					DownloadPath: "artifact.docx",
					Confirmed:    true,
				},
			}, root), jobID.String(), userID)

			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusConflict, rec.Body.String())
			}
		})
	}
}

// ── 差异明细接口 ──

func TestPaperWorkflowHandlerGetJobDiffReturnsPage(t *testing.T) {
	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowDiffAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		diff: &service.WorkflowDiffPage{
			JobID:      jobID.String(),
			Total:      2,
			Page:       1,
			PageSize:   20,
			TotalPages: 1,
			Entries: []service.WorkflowDiffEntry{
				{RuleID: "style.body.font_size_half_pt", Category: "font", Severity: "error", Changed: true},
			},
		},
	}), jobID.String(), userID, "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !containsWorkflowHandlerText(body, "style.body.font_size_half_pt") {
		t.Fatalf("body = %q, want diff entries", body)
	}
}

func TestPaperWorkflowHandlerGetJobDiffRequiresAuth(t *testing.T) {
	jobID := uuid.New()
	rec := performPaperWorkflowDiffWithUserValue(t, NewPaperWorkflowHandler(fakePaperWorkflowService{}), jobID.String(), nil, "")

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestPaperWorkflowHandlerGetJobDiffPropagatesNotFound(t *testing.T) {
	jobID := uuid.New()
	rec := performPaperWorkflowDiffAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		err: gorm.ErrRecordNotFound,
	}), jobID.String(), uuid.New(), "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func performPaperWorkflowDiffAsUser(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID uuid.UUID, query string) *httptest.ResponseRecorder {
	t.Helper()
	return performPaperWorkflowDiffWithUserValue(t, handler, jobID, userID, query)
}

func performPaperWorkflowDiffWithUserValue(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID any, query string) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if userID != nil {
			c.Set("user_id", userID)
		}
		c.Next()
	})
	router.GET("/jobs/:job_id/diff", handler.GetJobDiff)

	target := "/jobs/" + jobID + "/diff"
	if query != "" {
		target += "?" + query
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	router.ServeHTTP(rec, req)
	return rec
}

// ── 预览接口 ──
// 预览不收费，因此更要守住路径边界；这几条是防路径穿越的回归测试。

func TestSafePreviewPathRejectsEscapesAndNonDocx(t *testing.T) {
	workDir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	uploads := filepath.Join(workDir, "uploads", "workflow_inputs", "u")
	if err := os.MkdirAll(uploads, 0755); err != nil {
		t.Fatalf("mkdir uploads: %v", err)
	}
	goodDocx := filepath.Join(uploads, "paper.docx")
	if err := os.WriteFile(goodDocx, []byte("PK"), 0644); err != nil {
		t.Fatalf("write docx: %v", err)
	}
	notDocx := filepath.Join(uploads, "paper.pdf")
	if err := os.WriteFile(notDocx, []byte("%PDF"), 0644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}
	outside := filepath.Join(workDir, "secret.docx")
	if err := os.WriteFile(outside, []byte("PK"), 0644); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	h := &PaperWorkflowHandler{}

	if _, ok := h.safePreviewPath(goodDocx); !ok {
		t.Fatalf("safePreviewPath(%q) = false, want true", goodDocx)
	}
	if _, ok := h.safePreviewPath(outside); ok {
		t.Fatalf("safePreviewPath(%q) = true, want false (outside uploads)", outside)
	}
	if _, ok := h.safePreviewPath(notDocx); ok {
		t.Fatalf("safePreviewPath(%q) = true, want false (not docx)", notDocx)
	}
	if _, ok := h.safePreviewPath(""); ok {
		t.Fatal("safePreviewPath(empty) = true, want false")
	}
	if _, ok := h.safePreviewPath(filepath.Join(uploads, "missing.docx")); ok {
		t.Fatal("safePreviewPath(missing) = true, want false")
	}
}

func TestPaperWorkflowHandlerPreviewRejectsInvalidSide(t *testing.T) {
	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowPreviewAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		job: &service.WorkflowJobView{ID: jobID, UserID: userID},
	}), jobID.String(), userID, "sideways")

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestPaperWorkflowHandlerPreviewCorrectedNotReadyReturnsConflict(t *testing.T) {
	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowPreviewAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{
		job: &service.WorkflowJobView{ID: jobID, UserID: userID, Status: string(workflow.StatusUploaded)},
	}), jobID.String(), userID, "corrected")

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusConflict, rec.Body.String())
	}
}

func TestPaperWorkflowHandlerPreviewRequiresAuthenticatedUser(t *testing.T) {
	jobID := uuid.New()
	rec := performPaperWorkflowPreviewWithUserValue(t, NewPaperWorkflowHandler(fakePaperWorkflowService{}), jobID.String(), nil, "original")

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestPaperWorkflowHandlerPreviewServiceNilReturnsConflict(t *testing.T) {
	rec := performPaperWorkflowPreviewAsUser(t, NewPaperWorkflowHandler(nil), uuid.New().String(), uuid.New(), "original")

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestPaperWorkflowHandlerPreviewReturnsInlineNotAttachment(t *testing.T) {
	// 预览接口要求产物位于 uploads/ 之下（safePreviewPath 的边界），
	// 因此这里构造真实的 uploads/workflow_outputs/<job>/final.docx 布局。
	workDir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	root := filepath.Join(workDir, "uploads", "workflow_outputs")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatalf("mkdir workflow_outputs: %v", err)
	}
	path := filepath.Join(root, "final.docx")
	if err := os.WriteFile(path, []byte("docx bytes"), 0644); err != nil {
		t.Fatalf("write docx: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	rec := performPaperWorkflowPreviewAsUser(t, NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{
		job: &service.WorkflowJobView{
			ID:           jobID,
			UserID:       userID,
			Status:       string(workflow.StatusVerifiedPass),
			Stage:        workflow.StageVerified,
			DownloadPath: path,
		},
	}, root), jobID.String(), userID, "corrected&format=docx")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
	}
	disposition := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "inline") {
		t.Fatalf("Content-Disposition = %q, want inline (preview must not trigger download)", disposition)
	}
	if strings.HasPrefix(disposition, "attachment") {
		t.Fatalf("Content-Disposition = %q, preview must never be attachment", disposition)
	}
	if rec.Body.String() != "docx bytes" {
		t.Fatalf("body = %q, want file bytes", rec.Body.String())
	}
}

func performPaperWorkflowPreviewAsUser(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID uuid.UUID, side string) *httptest.ResponseRecorder {
	t.Helper()
	return performPaperWorkflowPreviewWithUserValue(t, handler, jobID, userID, side)
}

func performPaperWorkflowPreviewWithUserValue(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID any, side string) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if userID != nil {
			c.Set("user_id", userID)
		}
		c.Next()
	})
	router.GET("/jobs/:job_id/preview", handler.PreviewJob)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/jobs/"+jobID+"/preview?side="+side, nil)
	router.ServeHTTP(rec, req)
	return rec
}

func performPaperWorkflowDownload(t *testing.T, handler *PaperWorkflowHandler, jobID string) *httptest.ResponseRecorder {
	return performPaperWorkflowDownloadWithUserValue(t, handler, jobID, nil)
}

func performPaperWorkflowDownloadAsUser(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID uuid.UUID) *httptest.ResponseRecorder {
	return performPaperWorkflowDownloadWithUserValue(t, handler, jobID, userID)
}

func performPaperWorkflowRunAsUser(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Next()
	})
	router.POST("/jobs/:job_id/run", handler.RunJob)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/jobs/"+jobID+"/run", nil)
	router.ServeHTTP(rec, req)
	return rec
}

func performPaperWorkflowCompileAsUser(t *testing.T, handler *PaperWorkflowHandler, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir temp: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("template", "template.docx")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	var docx bytes.Buffer
	zipWriter := zip.NewWriter(&docx)
	for name, content := range map[string]string{
		"[Content_Types].xml": `<?xml version="1.0"?><Types/>`,
		"word/document.xml":   `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body/></w:document>`,
	} {
		entry, createErr := zipWriter.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write([]byte(content)); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(docx.Bytes()); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Next()
	})
	router.POST("/templates/compile", handler.CompileTemplate)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/templates/compile", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(rec, req)
	return rec
}

func performPaperWorkflowDownloadWithUserValue(t *testing.T, handler *PaperWorkflowHandler, jobID string, userID any) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if userID != nil {
			c.Set("user_id", userID)
		}
		c.Next()
	})
	router.GET("/jobs/:job_id/download", handler.DownloadJob)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/jobs/"+jobID+"/download", nil)
	router.ServeHTTP(rec, req)
	return rec
}

func containsWorkflowHandlerText(s string, substr string) bool {
	return strings.Contains(s, substr)
}

func TestGetAndConfirmTemplateProfileHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	userID := uuid.New()
	handler := NewPaperWorkflowHandler(fakePaperWorkflowService{})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Next()
	})
	router.GET("/api/v2/templates/:template_id/profile", handler.GetTemplateProfile)
	router.PUT("/api/v2/templates/:template_id/profile/confirm", handler.ConfirmTemplateProfile)

	getRec := httptest.NewRecorder()
	getReq := httptest.NewRequest(http.MethodGet, "/api/v2/templates/tpl-001/profile", nil)
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "tpl-001") {
		t.Fatalf("GET template profile = %d %s", getRec.Code, getRec.Body.String())
	}

	putRec := httptest.NewRecorder()
	putReq := httptest.NewRequest(http.MethodPut, "/api/v2/templates/tpl-001/profile/confirm", strings.NewReader(`{"note":"confirmed"}`))
	putReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK || !strings.Contains(putRec.Body.String(), "has_confirmed_overrides") {
		t.Fatalf("PUT template profile confirm = %d %s", putRec.Code, putRec.Body.String())
	}
}

func TestIsWorkflowAdminRole(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{
		{role: "admin", want: true},
		{role: "super_admin", want: true},
		{role: " ADMIN ", want: true},
		{role: " SUPER_ADMIN ", want: true},
		{role: "Super_Admin", want: true},
		{role: "user", want: false},
		{role: "", want: false},
		{role: "   ", want: false},
		{role: "admin_user", want: false},
	}
	for _, tc := range cases {
		if got := isWorkflowAdminRole(tc.role); got != tc.want {
			t.Errorf("isWorkflowAdminRole(%q) = %t, want %t", tc.role, got, tc.want)
		}
	}
}

func TestConfirmTemplateProfileRoleAndOwnershipBoundaries(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := createUploadTemplateTestTables(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join("uploads", "tpl.docx")
	if err := os.WriteFile(tplPath, templateUploadDOCX(t, "24"), 0644); err != nil {
		t.Fatal(err)
	}

	publicID := uuid.New()
	privateID := uuid.New()
	ownerID := uuid.New()
	otherID := uuid.New()
	adminID := uuid.New()
	superAdminID := uuid.New()

	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,golden_template_path,version) VALUES (?,NULL,'pub-tpl-001','公开模板',1,'本科论文','综合',1,1,'{}',?,?,'1.0')`,
		publicID.String(), tplPath, tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,golden_template_path,version) VALUES (?,?,'priv-tpl-001','私有模板',1,'本科论文','综合',0,1,'{}',?,?,'1.0')`,
		privateID.String(), ownerID.String(), tplPath, tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	h := NewPaperWorkflowHandler(service.NewPaperWorkflowService(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if rawUID := c.GetHeader("X-Test-User"); rawUID != "" {
			c.Set("user_id", uuid.MustParse(rawUID))
		}
		c.Set("role", c.GetHeader("X-Test-Role"))
		c.Next()
	})
	router.GET("/api/v2/templates/:template_id/profile", h.GetTemplateProfile)
	router.PUT("/api/v2/templates/:template_id/profile/confirm", h.ConfirmTemplateProfile)

	cases := []struct {
		name               string
		templateParam      string
		actorID            uuid.UUID
		role               string
		wantStatus         int
		wantHasConfirmed   bool
	}{
		{
			name:             "super_admin confirms public template",
			templateParam:    publicID.String(),
			actorID:          superAdminID,
			role:             "super_admin",
			wantStatus:       http.StatusOK,
			wantHasConfirmed: true,
		},
		{
			name:             "admin confirms public template",
			templateParam:    publicID.String(),
			actorID:          adminID,
			role:             "admin",
			wantStatus:       http.StatusOK,
			wantHasConfirmed: true,
		},
		{
			name:          "regular user cannot confirm public template",
			templateParam: publicID.String(),
			actorID:       otherID,
			role:          "user",
			wantStatus:    http.StatusForbidden,
		},
		{
			name:             "private template owner confirms own template",
			templateParam:    privateID.String(),
			actorID:          ownerID,
			role:             "user",
			wantStatus:       http.StatusOK,
			wantHasConfirmed: true,
		},
		{
			name:          "other user cannot confirm private template",
			templateParam: privateID.String(),
			actorID:       otherID,
			role:          "user",
			wantStatus:    http.StatusNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := `{"styles":{"body":{"font_east_asia":"宋体","font_size_half_pt":"24","bold":false,"bold_set":true}},"note":"confirm test"}`
			req := httptest.NewRequest(http.MethodPut, "/api/v2/templates/"+tc.templateParam+"/profile/confirm", strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", tc.actorID.String())
			req.Header.Set("X-Test-Role", tc.role)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus == http.StatusOK {
				var resp struct {
					Data struct {
						HasConfirmedOverrides bool `json:"has_confirmed_overrides"`
					} `json:"data"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("unmarshal response: %v; body=%s", err, rec.Body.String())
				}
				if resp.Data.HasConfirmedOverrides != tc.wantHasConfirmed {
					t.Fatalf("has_confirmed_overrides = %t, want %t", resp.Data.HasConfirmedOverrides, tc.wantHasConfirmed)
				}

				var rawResp map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &rawResp); err != nil {
					t.Fatalf("unmarshal raw response: %v", err)
				}
				dataObj := rawResp["data"].(map[string]any)
				profileObj := dataObj["profile"].(map[string]any)
				stylesObj := profileObj["styles"].(map[string]any)
				bodyObj := stylesObj["body"].(map[string]any)
				boldVal, hasBold := bodyObj["bold"]
				if !hasBold {
					t.Fatalf("PUT confirm response missing explicit bold=false key in body: %v", bodyObj)
				}
				if b, isBool := boldVal.(bool); !isBool || b {
					t.Fatalf("PUT confirm body.bold = %#v, want false", boldVal)
				}
				if bodyObj["bold_set"] != true {
					t.Fatalf("PUT confirm body.bold_set = %#v, want true", bodyObj["bold_set"])
				}

				// 随后回读 GET /profile 验证显式 false 同样保留
				getReq := httptest.NewRequest(http.MethodGet, "/api/v2/templates/"+tc.templateParam+"/profile", nil)
				getReq.Header.Set("X-Test-User", tc.actorID.String())
				getReq.Header.Set("X-Test-Role", tc.role)
				getRec := httptest.NewRecorder()
				router.ServeHTTP(getRec, getReq)
				if getRec.Code != http.StatusOK {
					t.Fatalf("GET after confirm status = %d, want 200; body=%s", getRec.Code, getRec.Body.String())
				}
				var rawGet map[string]any
				if err := json.Unmarshal(getRec.Body.Bytes(), &rawGet); err != nil {
					t.Fatalf("unmarshal GET response: %v", err)
				}
				getBodyObj := rawGet["data"].(map[string]any)["profile"].(map[string]any)["styles"].(map[string]any)["body"].(map[string]any)
				getBoldVal, getHasBold := getBodyObj["bold"]
				if !getHasBold || getBoldVal != false {
					t.Fatalf("GET after confirm body.bold = %#v (exists=%t), want false", getBoldVal, getHasBold)
				}
			}
		})
	}

	// 验证数字 university_id 不支持作为 template_id 查询
	nonUUIDReq := httptest.NewRequest(http.MethodGet, "/api/v2/templates/115/profile", nil)
	nonUUIDReq.Header.Set("X-Test-User", otherID.String())
	nonUUIDReq.Header.Set("X-Test-Role", "user")
	nonUUIDRec := httptest.NewRecorder()
	router.ServeHTTP(nonUUIDRec, nonUUIDReq)
	if nonUUIDRec.Code != http.StatusNotFound {
		t.Fatalf("GET numeric university_id status = %d, want %d; body = %s", nonUUIDRec.Code, http.StatusNotFound, nonUUIDRec.Body.String())
	}
}

func TestAuthorizePaperJobSupportsCaseInsensitiveAdminAndRBACRoles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE system_settings (id integer PRIMARY KEY AUTOINCREMENT, key text UNIQUE, value text, description text, is_secret integer DEFAULT 0, created_at datetime, updated_at datetime)`,
		`CREATE TABLE users (id text PRIMARY KEY, username text, email text, password_hash text, full_name text, avatar text, status text, role text, free_checks integer DEFAULT 0, is_free_user integer DEFAULT 0, wechat_open_id text, alipay_open_id text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE roles (id text PRIMARY KEY, name text, description text, type text, parent_id text, code text, sort_order integer DEFAULT 0, created_at datetime, updated_at datetime)`,
		`CREATE TABLE user_roles (user_id text NOT NULL, role_id text NOT NULL, created_at datetime, PRIMARY KEY (user_id, role_id))`,
		`INSERT INTO system_settings (key, value) VALUES ('payment_config', '{"is_check_free":false,"paper_download":19.9}')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup schema: %v", err)
		}
	}

	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	superAdminUser := uuid.New()
	rbacAdminUser := uuid.New()
	regularUser := uuid.New()
	superRoleID := uuid.New()

	if err := db.Exec(`INSERT INTO users (id, username, role, is_free_user) VALUES (?, 'u1', 'SUPER_ADMIN', 0)`, superAdminUser.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO users (id, username, role, is_free_user) VALUES (?, 'u2', 'user', 0)`, rbacAdminUser.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO users (id, username, role, is_free_user) VALUES (?, 'u3', 'user', 0)`, regularUser.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO roles (id, name, code) VALUES (?, 'SuperAdmin', 'super_admin')`, superRoleID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, rbacAdminUser.String(), superRoleID.String()).Error; err != nil {
		t.Fatal(err)
	}

	h := NewPaperWorkflowHandler(nil)
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name    string
		userID  uuid.UUID
		ctxRole string
		wantErr bool
	}{
		{name: "DB SUPER_ADMIN", userID: superAdminUser, ctxRole: "", wantErr: false},
		{name: "RBAC super_admin", userID: rbacAdminUser, ctxRole: "", wantErr: false},
		{name: "context SUPER_ADMIN", userID: regularUser, ctxRole: " SUPER_ADMIN ", wantErr: false},
		{name: "regular user denied", userID: regularUser, ctxRole: "user", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v2/jobs", nil)
			if tc.ctxRole != "" {
				c.Set("role", tc.ctxRole)
			}
			_, _, authErr := h.authorizePaperJob(c, tc.userID)
			if (authErr != nil) != tc.wantErr {
				t.Fatalf("authorizePaperJob(%s) err=%v, wantErr=%t", tc.name, authErr, tc.wantErr)
			}
		})
	}
}

func TestConfirmTemplateProfileRejectsNullAndMalformedRules(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := createUploadTemplateTestTables(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join("uploads", "tpl_validate.docx")
	if err := os.WriteFile(tplPath, templateUploadDOCX(t, "24"), 0644); err != nil {
		t.Fatal(err)
	}
	tplID := uuid.New()
	adminID := uuid.New()
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,version) VALUES (?,NULL,'pub-val-001','校验测试模板',1,'本科论文','综合',1,1,'{}',?,'1.0')`,
		tplID.String(), tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	h := NewPaperWorkflowHandler(service.NewPaperWorkflowService(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", adminID)
		c.Set("role", "super_admin")
		c.Next()
	})
	router.PUT("/api/v2/templates/:template_id/profile/confirm", h.ConfirmTemplateProfile)

	invalidPayloads := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "json null", body: `null`, wantStatus: http.StatusBadRequest},
		{name: "empty body", body: `   `, wantStatus: http.StatusBadRequest},
		{name: "json array", body: `[]`, wantStatus: http.StatusBadRequest},
		{name: "invalid font_size_half_pt unit", body: `{"styles":{"body":{"font_size_half_pt":"12pt"}}}`, wantStatus: http.StatusBadRequest},
		{name: "negative font_size_half_pt", body: `{"styles":{"body":{"font_size_half_pt":"-24"}}}`, wantStatus: http.StatusBadRequest},
		{name: "invalid alignment", body: `{"styles":{"body":{"alignment":"bogus"}}}`, wantStatus: http.StatusBadRequest},
		{name: "invalid line_rule", body: `{"styles":{"body":{"line_rule":"invalid"}}}`, wantStatus: http.StatusBadRequest},
		{name: "invalid line value", body: `{"styles":{"body":{"line":"1.5x"}}}`, wantStatus: http.StatusBadRequest},
		{name: "negative page_setup twips", body: `{"page_setup":{"margin_top_twips":"-1418"}}`, wantStatus: http.StatusBadRequest},
		{name: "invalid page_setup orientation", body: `{"page_setup":{"orientation":"diagonal"}}`, wantStatus: http.StatusBadRequest},
		{name: "oversized body > 1MB", body: `{"note":"` + strings.Repeat("a", (1<<20)+16) + `"}`, wantStatus: http.StatusRequestEntityTooLarge},
	}

	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v2/templates/"+tplID.String()+"/profile/confirm", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d; body = %s", tc.name, rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}

	// 确保上述拦截后模板未被错误标记为已确认
	var rawRules string
	if err := db.Raw(`SELECT format_rules FROM format_templates WHERE id = ?`, tplID.String()).Scan(&rawRules).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawRules, "v2_confirmed_profile") {
		t.Fatalf("invalid requests should not persist v2_confirmed_profile, got %s", rawRules)
	}
}

func TestGetAndConfirmUnpublishedSchoolTemplateForAdminVsUser(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := createUploadTemplateTestTables(db); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`,
		`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT, email TEXT, password_hash TEXT, full_name TEXT, avatar TEXT, status TEXT, role TEXT, free_checks INTEGER DEFAULT 0, is_free_user INTEGER DEFAULT 0, wechat_open_id TEXT, alipay_open_id TEXT, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE roles (id TEXT PRIMARY KEY, name TEXT, description TEXT, type TEXT, parent_id TEXT, code TEXT, sort_order INTEGER DEFAULT 0, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE user_roles (user_id TEXT NOT NULL, role_id TEXT NOT NULL, created_at DATETIME, PRIMARY KEY (user_id, role_id))`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join("uploads", "unpublished_school.docx")
	if err := os.WriteFile(tplPath, templateUploadDOCX(t, "24"), 0644); err != nil {
		t.Fatal(err)
	}

	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	unpublishedSchoolID := uuid.New()
	privateOtherID := uuid.New()
	privateOwnerID := uuid.New()
	regularUserID := uuid.New()
	adminID := uuid.New()
	rbacAdminID := uuid.New()
	superRoleID := uuid.New()

	if err := db.Exec(`INSERT INTO users (id, username, role) VALUES (?, 'rbac-admin', 'user')`, rbacAdminID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO roles (id, name, code) VALUES (?, 'SuperAdmin', 'SUPER_ADMIN')`, superRoleID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, rbacAdminID.String(), superRoleID.String()).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,version) VALUES (?,NULL,'unpub-school-001','未公开校级模板',1,'本科论文','综合',0,1,'{}',?,'1.0')`,
		unpublishedSchoolID.String(), tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,version) VALUES (?,?,'priv-other-001','他人私有模板',1,'本科论文','综合',0,1,'{}',?,'1.0')`,
		privateOtherID.String(), privateOwnerID.String(), tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	h := NewPaperWorkflowHandler(service.NewPaperWorkflowService(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", uuid.MustParse(c.GetHeader("X-Test-User")))
		c.Set("role", c.GetHeader("X-Test-Role"))
		c.Next()
	})
	router.GET("/api/v2/templates/:template_id/profile", h.GetTemplateProfile)
	router.PUT("/api/v2/templates/:template_id/profile/confirm", h.ConfirmTemplateProfile)

	// 1. 管理员（大小写/空白/RBAC）可访问并确认未公开校级模板
	for _, actor := range []struct {
		name string
		uid  uuid.UUID
		role string
	}{
		{"admin", adminID, "admin"},
		{"uppercase super_admin", adminID, " SUPER_ADMIN "},
		{"RBAC SUPER_ADMIN with user primary role", rbacAdminID, "user"},
	} {
		t.Run("get & confirm unpublished school as "+actor.name, func(t *testing.T) {
			getReq := httptest.NewRequest(http.MethodGet, "/api/v2/templates/"+unpublishedSchoolID.String()+"/profile", nil)
			getReq.Header.Set("X-Test-User", actor.uid.String())
			getReq.Header.Set("X-Test-Role", actor.role)
			getRec := httptest.NewRecorder()
			router.ServeHTTP(getRec, getReq)
			if getRec.Code != http.StatusOK {
				t.Fatalf("GET status = %d, want 200; body = %s", getRec.Code, getRec.Body.String())
			}

			putReq := httptest.NewRequest(http.MethodPut, "/api/v2/templates/"+unpublishedSchoolID.String()+"/profile/confirm", strings.NewReader(`{"note":"admin unpublished ok"}`))
			putReq.Header.Set("Content-Type", "application/json")
			putReq.Header.Set("X-Test-User", actor.uid.String())
			putReq.Header.Set("X-Test-Role", actor.role)
			putRec := httptest.NewRecorder()
			router.ServeHTTP(putRec, putReq)
			if putRec.Code != http.StatusOK {
				t.Fatalf("PUT status = %d, want 200; body = %s", putRec.Code, putRec.Body.String())
			}
		})
	}

	// 2. 普通用户访问/确认未公开校级模板返回 404 且文案为 "template not found"
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		target := "/api/v2/templates/" + unpublishedSchoolID.String() + "/profile"
		var bodyReader *strings.Reader
		if method == http.MethodPut {
			target += "/confirm"
			bodyReader = strings.NewReader(`{"note":"should fail"}`)
		} else {
			bodyReader = strings.NewReader("")
		}
		req := httptest.NewRequest(method, target, bodyReader)
		if method == http.MethodPut {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Test-User", regularUserID.String())
		req.Header.Set("X-Test-Role", "user")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"template not found"`) {
			t.Fatalf("%s unpublished school as regular user: status=%d body=%s, want 404 with template not found", method, rec.Code, rec.Body.String())
		}
	}

	// 3. 管理员访问/确认他人私有模板仍严格返回 404（template not found）
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		target := "/api/v2/templates/" + privateOtherID.String() + "/profile"
		var bodyReader *strings.Reader
		if method == http.MethodPut {
			target += "/confirm"
			bodyReader = strings.NewReader(`{"note":"should fail"}`)
		} else {
			bodyReader = strings.NewReader("")
		}
		req := httptest.NewRequest(method, target, bodyReader)
		if method == http.MethodPut {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Test-User", adminID.String())
		req.Header.Set("X-Test-Role", "super_admin")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"template not found"`) {
			t.Fatalf("%s other private template as admin: status=%d body=%s, want 404 with template not found", method, rec.Code, rec.Body.String())
		}
	}
}

type spyConfirmWorkflowService struct {
	fakePaperWorkflowService
	confirmCalls int
	lastConfirm  bool
}

func (s *spyConfirmWorkflowService) ConfirmJob(id string, userID uuid.UUID, confirmed bool) (*service.WorkflowJobView, error) {
	s.confirmCalls++
	s.lastConfirm = confirmed
	if s.job != nil {
		cp := *s.job
		cp.Confirmed = confirmed
		s.job = &cp
	}
	return s.job, s.err
}

func TestPaperWorkflowHandlerUnlockDownloadAutoConfirmsDeliverableJob(t *testing.T) {
	oldDB := database.DB
	database.DB = nil
	t.Cleanup(func() { database.DB = oldDB })

	root := t.TempDir()
	path := filepath.Join(root, "artifact.docx")
	if err := os.WriteFile(path, []byte("docx bytes"), 0644); err != nil {
		t.Fatalf("write docx: %v", err)
	}

	jobID := uuid.New()
	userID := uuid.New()
	spy := &spyConfirmWorkflowService{
		fakePaperWorkflowService: fakePaperWorkflowService{
			job: &service.WorkflowJobView{
				ID:            jobID,
				UserID:        userID,
				Status:        string(workflow.StatusManualReview),
				Stage:         workflow.StageManualReview,
				DownloadPath:  "artifact.docx",
				DownloadReady: true,
				Confirmed:     false,
			},
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewPaperWorkflowHandlerWithDownloadRoot(spy, root)
	r.POST("/api/v2/jobs/:job_id/unlock", func(c *gin.Context) {
		c.Set("user_id", userID)
		h.UnlockDownload(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v2/jobs/"+jobID.String()+"/unlock", strings.NewReader(`{"mode":"direct"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"unlocked":true`) {
		t.Fatalf("body = %s, want unlocked:true", rec.Body.String())
	}
	if spy.confirmCalls != 1 || !spy.lastConfirm {
		t.Fatalf("ConfirmJob calls=%d lastConfirm=%v, want calls=1 lastConfirm=true", spy.confirmCalls, spy.lastConfirm)
	}
}

func TestPaperWorkflowUploadEnforcesMaxSizeLimit(t *testing.T) {
	t.Setenv("MAX_WORKFLOW_UPLOAD_BYTES", "1024")
	workDir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	gin.SetMode(gin.TestMode)
	userID := uuid.New()
	h := NewPaperWorkflowHandler(&fakePaperWorkflowService{})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Next()
	})
	router.POST("/api/v2/templates/compile", h.CompileTemplate)
	router.POST("/api/v2/papers", h.CreatePaperJob)

	oversized := bytes.Repeat([]byte("A"), 2048)
	for _, tc := range []struct {
		name  string
		path  string
		field string
	}{
		{"compile template", "/api/v2/templates/compile", "template"},
		{"create paper job", "/api/v2/papers", "paper"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile(tc.field, "oversized.docx")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(oversized); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, tc.path, &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413; body = %s", rec.Code, rec.Body.String())
			}
		})
	}

	for _, rel := range []string{
		filepath.Join("uploads", "workflow_templates"),
		filepath.Join("uploads", "workflow_inputs"),
	} {
		if _, err := os.Stat(rel); !os.IsNotExist(err) {
			t.Fatalf("oversized upload should not create %s (stat err=%v)", rel, err)
		}
	}
}

func setupPreviewPaywallTestDB(t *testing.T, userID, paperID, jobID uuid.UUID, origPath, correctedPath string, withGrant bool) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	stmts := []string{
		`CREATE TABLE users (id text PRIMARY KEY, role text, is_free_user numeric DEFAULT 0, free_checks integer DEFAULT 0, paper_quota integer DEFAULT 0)`,
		`CREATE TABLE papers (id text PRIMARY KEY, user_id text, file_path text, deleted_at datetime)`,
		`CREATE TABLE paper_workflow_jobs (id text PRIMARY KEY, paper_id text, user_id text, status text, stage text, download_path text)`,
		`CREATE TABLE system_settings (key text PRIMARY KEY, value text, group_name text)`,
		`CREATE TABLE download_grants (id text PRIMARY KEY, job_id text, user_id text, source text, granted_at datetime, expires_at datetime, download_count integer DEFAULT 0)`,
		`CREATE TABLE orders (id text PRIMARY KEY, user_id text, payment_status text, used_at datetime, service_type text, paper_id text)`,
		`CREATE TABLE members (id text PRIMARY KEY, user_id text, status text, end_date datetime, remaining_checks integer DEFAULT 0)`,
		`CREATE TABLE user_roles (user_id text, role_id text)`,
		`CREATE TABLE roles (id text PRIMARY KEY, name text, code text)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema %s: %v", s, err)
		}
	}
	if err := db.Exec(`INSERT INTO users (id, role, is_free_user, free_checks, paper_quota) VALUES (?, 'user', 0, 0, 0)`, userID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO papers (id, user_id, file_path) VALUES (?, ?, ?)`, paperID.String(), userID.String(), origPath).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO paper_workflow_jobs (id, paper_id, user_id, status, stage, download_path) VALUES (?, ?, ?, 'verified_pass', 'verified', ?)`, jobID.String(), paperID.String(), userID.String(), correctedPath).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO system_settings (key, value, group_name) VALUES ('paper_download', '9.9', 'payment'), ('is_check_free', 'false', 'payment')`).Error; err != nil {
		t.Fatal(err)
	}
	if withGrant {
		if err := db.Exec(`INSERT INTO download_grants (id, job_id, user_id, source, granted_at, expires_at, download_count) VALUES (?, ?, ?, 'order', datetime('now'), datetime('now', '+30 minutes'), 0)`, uuid.New().String(), jobID.String(), userID.String()).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestPaperWorkflowHandlerPreviewPaywall(t *testing.T) {
	workDir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	origDir := previewPDFCacheDir
	origRenderer := previewPDFRenderer
	origWM := previewPDFWatermarker
	origDB := database.DB
	t.Cleanup(func() {
		previewPDFCacheDir = origDir
		previewPDFRenderer = origRenderer
		previewPDFWatermarker = origWM
		database.DB = origDB
	})

	previewPDFCacheDir = filepath.Join(workDir, "pdf_cache")
	previewPDFRenderer = func(ctx context.Context, docxPath, outputDir string) (renderverify.PDFArtifact, error) {
		pdfPath := filepath.Join(outputDir, "out.pdf")
		if err := os.WriteFile(pdfPath, []byte("%PDF-1.7 clean"), 0600); err != nil {
			return renderverify.PDFArtifact{}, err
		}
		return renderverify.PDFArtifact{Path: pdfPath}, nil
	}
	previewPDFWatermarker = func(ctx context.Context, srcPDF, dstPDF, text string, maxPages int) error {
		return os.WriteFile(dstPDF, []byte("%PDF-1.7 watermarked"), 0600)
	}

	inDir := filepath.Join(workDir, "uploads", "workflow_inputs")
	outDir := filepath.Join(workDir, "uploads", "workflow_outputs")
	if err := os.MkdirAll(inDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outDir, 0755); err != nil {
		t.Fatal(err)
	}
	origPath := filepath.Join(inDir, "orig.docx")
	correctedPath := filepath.Join(outDir, "final.docx")
	if err := os.WriteFile(origPath, []byte("orig-docx"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(correctedPath, []byte("corrected-docx"), 0644); err != nil {
		t.Fatal(err)
	}

	userID := uuid.New()
	paperID := uuid.New()
	jobID := uuid.New()
	view := &service.WorkflowJobView{
		ID:           jobID,
		PaperID:      paperID,
		UserID:       userID,
		Status:       string(workflow.StatusVerifiedPass),
		Stage:        workflow.StageVerified,
		DownloadPath: correctedPath,
	}

	t.Run("unpaid corrected docx blocked and pdf watermarked", func(t *testing.T) {
		database.DB = setupPreviewPaywallTestDB(t, userID, paperID, jobID, origPath, correctedPath, false)
		h := NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{job: view}, outDir)

		// 未解锁请求 corrected docx 必须返回 402
		docxRec := performPaperWorkflowPreviewAsUser(t, h, jobID.String(), userID, "corrected&format=docx")
		if docxRec.Code != http.StatusPaymentRequired {
			t.Fatalf("unpaid corrected docx status = %d, want 402; body = %s", docxRec.Code, docxRec.Body.String())
		}
		if !strings.Contains(docxRec.Body.String(), "docx_preview_requires_unlock") {
			t.Fatalf("expected docx_preview_requires_unlock error code, got %s", docxRec.Body.String())
		}

		// 未解锁默认 side=corrected 自动返回带水印 PDF
		pdfRec := performPaperWorkflowPreviewAsUser(t, h, jobID.String(), userID, "corrected")
		if pdfRec.Code != http.StatusOK {
			t.Fatalf("unpaid corrected default preview status = %d, want 200; body = %s", pdfRec.Code, pdfRec.Body.String())
		}
		if pdfRec.Header().Get("Content-Type") != "application/pdf" {
			t.Fatalf("Content-Type = %q, want application/pdf", pdfRec.Header().Get("Content-Type"))
		}
		if pdfRec.Header().Get("X-Preview-Watermarked") != "true" || pdfRec.Body.String() != "%PDF-1.7 watermarked" {
			t.Fatalf("expected watermarked pdf, header=%q body=%q", pdfRec.Header().Get("X-Preview-Watermarked"), pdfRec.Body.String())
		}
		if pdfRec.Header().Get("X-Preview-Max-Pages") != "8" {
			t.Fatalf("X-Preview-Max-Pages = %q, want 8", pdfRec.Header().Get("X-Preview-Max-Pages"))
		}

		// 未解锁原稿 docx 仍可正常预览
		origRec := performPaperWorkflowPreviewAsUser(t, h, jobID.String(), userID, "original")
		if origRec.Code != http.StatusOK || origRec.Body.String() != "orig-docx" {
			t.Fatalf("unpaid original preview status=%d body=%q, want 200 orig-docx", origRec.Code, origRec.Body.String())
		}
	})

	t.Run("unlocked corrected docx allowed and pdf clean", func(t *testing.T) {
		database.DB = setupPreviewPaywallTestDB(t, userID, paperID, jobID, origPath, correctedPath, true)
		h := NewPaperWorkflowHandlerWithDownloadRoot(fakePaperWorkflowService{job: view}, outDir)

		docxRec := performPaperWorkflowPreviewAsUser(t, h, jobID.String(), userID, "corrected&format=docx")
		if docxRec.Code != http.StatusOK || docxRec.Body.String() != "corrected-docx" {
			t.Fatalf("unlocked corrected docx status=%d body=%q, want 200 corrected-docx", docxRec.Code, docxRec.Body.String())
		}
		if !strings.HasPrefix(docxRec.Header().Get("Content-Disposition"), "inline;") {
			t.Fatalf("Content-Disposition = %q, want inline", docxRec.Header().Get("Content-Disposition"))
		}

		pdfRec := performPaperWorkflowPreviewAsUser(t, h, jobID.String(), userID, "corrected&format=pdf")
		if pdfRec.Code != http.StatusOK || pdfRec.Body.String() != "%PDF-1.7 clean" {
			t.Fatalf("unlocked corrected pdf status=%d body=%q, want 200 clean pdf", pdfRec.Code, pdfRec.Body.String())
		}
		if pdfRec.Header().Get("X-Preview-Watermarked") == "true" {
			t.Fatalf("unlocked corrected pdf must not be watermarked")
		}
	})
}
