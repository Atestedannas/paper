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
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/service"
)

type captureComplianceWorkflowService struct {
	fakePaperWorkflowService
	input service.CreatePaperJobInput
	calls int
}

func (s *captureComplianceWorkflowService) CreatePaperJob(_ context.Context, input service.CreatePaperJobInput) (*service.WorkflowJobView, error) {
	s.input, s.calls = input, s.calls+1
	return s.job, s.err
}

func TestWorkflowUploadCarriesDiagnosisAndRejectsClientVerdicts(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		code      int
	}{
		{"legacy upload", "", http.StatusCreated},
		{"declared target", `{"target":{"kind":"journal","name":"Example Journal","article_type":"research","stage":"initial","language":"en"},"materials":[{"kind":"guide","source_url":"https://example.org/guide"}]}`, http.StatusCreated},
		{"forged acceptance", `{"accepted":true}`, http.StatusBadRequest},
		{"forged checks", `{"checks":[{"id":"C24","status":"pass"}]}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			report := formatcheck.Diagnose(formatcheck.Context{}, formatcheck.Artifact{SHA256: strings.Repeat("a", 64)}, formatcheck.Artifact{}, "now")
			svc := &captureComplianceWorkflowService{fakePaperWorkflowService: fakePaperWorkflowService{job: &service.WorkflowJobView{ID: uuid.New(), FormatCompliance: &report}}}
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			if err := writer.WriteField("compliance_context", tc.raw); err != nil {
				t.Fatal(err)
			}
			if err := writer.WriteField("template_id", uuid.New().String()); err != nil {
				t.Fatal(err)
			}
			part, err := writer.CreateFormFile("paper", "paper.docx")
			if err != nil {
				t.Fatal(err)
			}
			var doc bytes.Buffer
			z := zip.NewWriter(&doc)
			for name, data := range map[string]string{"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`, "word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body/></w:document>`} {
				entry, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write([]byte(data)); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(doc.Bytes()); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("user_id", uuid.New()); c.Next() })
			router.POST("/jobs", NewPaperWorkflowHandler(svc).CreatePaperJob)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/jobs", &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			router.ServeHTTP(rec, req)
			if rec.Code != tc.code {
				t.Fatalf("POST /jobs(%s) status=%d body=%s, want %d", tc.name, rec.Code, rec.Body.String(), tc.code)
			}
			if tc.code == http.StatusBadRequest {
				if svc.calls != 0 {
					t.Error("invalid compliance context reached job creation")
				}
				if _, err := os.Stat("uploads"); !os.IsNotExist(err) {
					t.Errorf("invalid compliance context wrote upload directory, stat error=%v", err)
				}
				return
			}
			if tc.name == "declared target" && svc.input.ComplianceContext.Target.Name != "Example Journal" {
				t.Errorf("CreatePaperJob input context=%+v, want declared target", svc.input.ComplianceContext)
			}
			var response struct {
				Data struct {
					Job struct {
						FormatCompliance *formatcheck.Report `json:"format_compliance"`
					} `json:"job"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			got := response.Data.Job.FormatCompliance
			if got == nil || len(got.Checks) != 24 || got.Accepted || got.ProductionAccuracyClaim {
				t.Fatalf("POST /jobs diagnosis=%+v, want 24 checks without acceptance", got)
			}
		})
	}
}

func TestWorkflowBindingConflictReturns409(t *testing.T) {
	rec := performPaperWorkflowRunAsUser(t, NewPaperWorkflowHandler(fakePaperWorkflowService{err: service.ErrWorkflowInputsChanged}), uuid.New().String(), uuid.New())
	if rec.Code != http.StatusConflict {
		t.Errorf("POST run(binding conflict)=%d, want 409; body=%s", rec.Code, rec.Body.String())
	}
}
