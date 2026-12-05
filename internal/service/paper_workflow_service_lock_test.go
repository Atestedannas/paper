package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/model"
)

func TestWorkflowJobLockSerializesSameJob(t *testing.T) {
	s := &paperWorkflowService{jobGates: make(map[string]*workflowJobGate)}
	unlock := s.lockJob("job-1")
	deferred := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		secondUnlock := s.lockJob("job-1")
		close(deferred)
		secondUnlock()
	}()

	select {
	case <-deferred:
		t.Fatal("same job ran concurrently")
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	select {
	case <-deferred:
	case <-time.After(time.Second):
		t.Fatal("waiting job did not resume")
	}
	wg.Wait()
	if len(s.jobGates) != 0 {
		t.Fatalf("stale job gates: %#v", s.jobGates)
	}
}

func TestWorkflowVisualDiagnosticPathPrefersGeneratedOutput(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.docx")
	output := filepath.Join(dir, "final.docx")
	if err := os.WriteFile(source, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := workflowVisualDiagnosticPath(output, source); got != source {
		t.Fatalf("without output = %q, want source %q", got, source)
	}
	if err := os.WriteFile(output, []byte("output"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := workflowVisualDiagnosticPath(output, source); got != output {
		t.Fatalf("with output = %q, want output %q", got, output)
	}
}

func TestWorkflowPythonVisualTimeout(t *testing.T) {
	t.Setenv("PYTHON_VISUAL_TIMEOUT", "20m")
	if got := workflowPythonVisualTimeout(); got != 20*time.Minute {
		t.Fatalf("configured timeout = %s, want 20m", got)
	}

	t.Setenv("PYTHON_VISUAL_TIMEOUT", "not-a-duration")
	if got := workflowPythonVisualTimeout(); got != defaultPythonVisualTimeout {
		t.Fatalf("invalid timeout = %s, want default %s", got, defaultPythonVisualTimeout)
	}
}

func TestEnsureWorkflowTemplateBaselineRegistersMissingTemplate(t *testing.T) {
	t.Setenv("OCR_ENABLED", "true")
	var registrations int
	var submittedSpec map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/templates":
			registrations++
			defer r.Body.Close()
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(r.FormValue("compliance_spec")), &submittedSpec); err != nil {
				t.Fatal(err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":"OK","data":{}}`))
		default:
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "template.docx")
	if err := os.WriteFile(path, []byte("template"), 0o600); err != nil {
		t.Fatal(err)
	}
	record := model.CompiledTemplate{TemplateName: "tpl", TemplateVersion: "1", SchoolID: "school", SourceFilePath: path}
	profile := &templateprofile.Profile{PageSetup: templateprofile.PageSetupRule{MarginTopTwips: "1417", MarginRightTwips: "1417", MarginBottomTwips: "1417", MarginLeftTwips: "1417"}}
	if err := ensureWorkflowTemplateBaseline(context.Background(), server.URL, record, profile); err != nil {
		t.Fatal(err)
	}
	if registrations != 1 {
		t.Fatalf("registrations = %d, want 1", registrations)
	}
	rules, ok := submittedSpec["rules"].([]any)
	if !ok || len(rules) == 0 {
		t.Fatalf("baseline registration dropped visual rules: %#v", submittedSpec)
	}
}
