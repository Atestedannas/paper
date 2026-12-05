package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestDisabledOCRBlocksDirectClientIncludingTemplateUpload(t *testing.T) {
	t.Setenv("OCR_ENABLED", "false")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	client := NewPythonVisualClient(server.URL)
	if err := client.RegisterTemplate(context.Background(), "missing.docx", "tpl", nil, nil); err != nil {
		t.Errorf("disabled RegisterTemplate = %v, want nil without reading file", err)
	}
	if _, err := client.CheckStudentPaper(context.Background(), "missing.docx", "tpl", 1, "paper"); err == nil {
		t.Error("disabled CheckStudentPaper returned success, want disabled error")
	}
	if err := client.Health(context.Background()); err == nil {
		t.Error("disabled Health returned success, want disabled error")
	}
	if _, err := client.TemplateBaseline(context.Background(), "tpl"); err == nil {
		t.Error("disabled TemplateBaseline returned success, want disabled error")
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("disabled OCR sent %d requests, want 0", got)
	}
	t.Setenv("OCR_ENABLED", "true")
	if err := client.Health(context.Background()); err != nil {
		t.Errorf("enabled Health = %v, want nil", err)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("enabled OCR sent %d requests, want 1", got)
	}
}

func TestPythonVisualServiceURLSwitch(t *testing.T) {
	t.Setenv("OCR_ENABLED", "true")
	for _, flag := range []string{"true", "True", "false", "False", "invalid", ""} {
		t.Run(flag, func(t *testing.T) {
			t.Setenv("PDF_VALIDATION_ENABLED", flag)
			t.Setenv("PYTHON_SERVICE_URL", " http://127.0.0.1:8000 ")
			want := ""
			if flag == "true" || flag == "True" {
				want = "http://127.0.0.1:8000"
			}
			if got := PythonVisualServiceURL(); got != want {
				t.Errorf("PythonVisualServiceURL(%q) = %q, want %q", flag, got, want)
			}
		})
	}
}

func TestDisabledPDFValidationSkipsLegacyVisualCheck(t *testing.T) {
	t.Setenv("PDF_VALIDATION_ENABLED", "false")
	t.Setenv("PYTHON_SERVICE_URL", "http://127.0.0.1:1")
	report, err := (PaperService{}).CheckPythonVisualFile("does-not-exist.docx", 0, "test")
	if err != nil || report != nil {
		t.Fatalf("disabled visual check = %#v, %v; want nil, nil without file, DB or network access", report, err)
	}
}

func TestDisabledOCRSkipsVisualService(t *testing.T) {
	t.Setenv("OCR_ENABLED", "false")
	t.Setenv("PDF_VALIDATION_ENABLED", "true")
	t.Setenv("PYTHON_SERVICE_URL", "http://localhost:8000")
	if PythonVisualServiceURL() != "" || ocrEnhancementEnabled() {
		t.Fatal("disabled OCR must disable optional visual service calls")
	}
	report, err := (PaperService{}).CheckPythonVisualFile("does-not-exist.docx", 0, "test")
	if err != nil || report != nil {
		t.Fatalf("disabled OCR check = %#v, %v; want nil, nil", report, err)
	}
}
