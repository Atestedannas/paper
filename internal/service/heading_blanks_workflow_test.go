package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/model"
)

// Run with PAPER_REAL_INPUT_DOCX and PAPER_REAL_TEMPLATE_DOCX to reproduce the
// reported local workflow, using an isolated database and a separate output.
func TestRealWorkflowHeadingBlanksWithOCRDisabled(t *testing.T) {
	input, template := os.Getenv("PAPER_REAL_INPUT_DOCX"), os.Getenv("PAPER_REAL_TEMPLATE_DOCX")
	if input == "" || template == "" {
		t.Skip("set PAPER_REAL_INPUT_DOCX and PAPER_REAL_TEMPLATE_DOCX")
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "OCR must be disabled", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	t.Setenv("OCR_ENABLED", "false")
	t.Setenv("PYTHON_SERVICE_URL", server.URL)
	t.Setenv("PDF_VALIDATION_ENABLED", "true")
	t.Setenv("DEEPSEEK_ENABLED", "false")
	t.Setenv("PAPER_TEMPLATE_TRANSPLANT_ONLY", "0")
	db := openPaperWorkflowServiceTestDB(t)
	if err := db.Exec(`CREATE TABLE format_templates (
		id text PRIMARY KEY, template_id text, name text, university_id integer,
		document_type text, subject text, file_path text, source text, version text,
		is_public integer, is_active integer, format_rules text,
		parsed_from_paper_id text, parse_confidence real, usage_count integer,
		success_rate real, golden_template_path text, description text,
		created_at datetime, updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	templateID, userID := uuid.New(), uuid.New()
	if err := db.Create(&model.FormatTemplate{ID: templateID, TemplateID: "heading-blank-regression", Name: "CQIE", FilePath: template,
		GoldenTemplatePath: template, Version: "1", IsActive: true, IsPublic: true, FormatRules: `{"styles":{"heading_1":{"before_twips":"9999"}}}`}).Error; err != nil {
		t.Fatal(err)
	}
	output := os.Getenv("PAPER_REAL_OUTPUT_ROOT")
	if output == "" {
		output = t.TempDir()
	}
	svc := NewPaperWorkflowServiceWithOutputRoot(db, output)
	created, err := svc.CreatePaperJob(context.Background(), CreatePaperJobInput{
		UserID: userID, FormatTemplateID: templateID, Title: filepath.Base(input), FilePath: input, FileName: filepath.Base(input), FileType: "docx",
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.RunJob(context.Background(), created.ID.String(), userID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(output, created.ID.String(), "final.docx")
	ast, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for i, node := range ast.Nodes {
		if node.CurrentStyle != "Heading1" {
			continue
		}
		count++
		if i == 0 || i+1 == len(ast.Nodes) {
			t.Fatalf("heading %q lacks neighbors", node.Text)
		}
		for _, blank := range []paperast.Node{ast.Nodes[i-1], ast.Nodes[i+1]} {
			if blank.NodeType != "paragraph" || strings.TrimSpace(blank.Text) != "" || blank.EffectiveStyle == nil || blank.EffectiveStyle.Line != "400" {
				t.Errorf("heading %q adjacent node = %#v, want real blank with template line height 400", node.Text, blank)
			}
		}
		if count > 1 && (!ast.Nodes[i-1].PageBreakBefore || node.PageBreakBefore) {
			t.Errorf("heading %q page break does not precede the leading blank", node.Text)
		}
	}
	if count != 5 {
		t.Errorf("chapter count = %d, want 5 for reported paper", count)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("OCR requests = %d, want 0", got)
	}
	assertRealReferencesRepaired(t, path)
	t.Logf("output=%s status=%s chapters=%d OCR requests=%d", path, view.Status, count, requests.Load())
}
