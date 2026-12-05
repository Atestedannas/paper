package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func liveVisualDOCX(t *testing.T) string {
	t.Helper()
	path := os.Getenv("PYTHON_VISUAL_LIVE_DOCX")
	if path == "" {
		path = "..\\..\\tmp_second_fix.docx"
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("live DOCX unavailable: %s", path)
	}
	return path
}

func TestVisualRoleKeepsStableASTRole(t *testing.T) {
	if got := visualRole(paperast.Node{SemanticRole: "heading", LogicalLevel: 2}); got != "heading_2" {
		t.Fatalf("heading visual role = %q", got)
	}
	if got := visualRole(paperast.Node{SemanticRole: "header"}); got != "header" {
		t.Fatalf("non-body visual role = %q", got)
	}
}

func TestPythonVisualClientLiveTemplateRegistration(t *testing.T) {
	if os.Getenv("PYTHON_VISUAL_LIVE") != "1" {
		t.Skip("set PYTHON_VISUAL_LIVE=1 to run against a live Python OCR service")
	}
	client := NewPythonVisualClient(os.Getenv("PYTHON_SERVICE_URL"))
	if err := client.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := client.RegisterTemplate(
		context.Background(),
		liveVisualDOCX(t),
		"go-integration-test",
		map[string]interface{}{"templateId": "go-integration-test", "school": "go", "year": 2026, "major": "test"},
		map[string]interface{}{"specVersion": "1.0", "templateId": "go-integration-test", "rules": []interface{}{}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestPythonVisualClientLiveStudentCheck(t *testing.T) {
	if os.Getenv("PYTHON_VISUAL_LIVE") != "1" {
		t.Skip("set PYTHON_VISUAL_LIVE=1 to run against a live Python OCR service")
	}
	client := NewPythonVisualClient(os.Getenv("PYTHON_SERVICE_URL"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	report, err := client.CheckStudentPaper(ctx, liveVisualDOCX(t), "go-integration-test", 1, "go-live-student")
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || report.Status != "completed" {
		t.Fatalf("unexpected visual report: %#v", report)
	}
}

func TestPythonVisualClientLiveNonEmptyVisualRule(t *testing.T) {
	if os.Getenv("PYTHON_VISUAL_LIVE") != "1" {
		t.Skip("set PYTHON_VISUAL_LIVE=1 to run against a live Python OCR service")
	}
	client := NewPythonVisualClient(os.Getenv("PYTHON_SERVICE_URL"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	spec := map[string]interface{}{
		"specVersion": "1.0",
		"templateId":  "go-integration-visual-rule",
		"rules": []interface{}{map[string]interface{}{
			"ruleId":       "body-center",
			"targetRole":   "body_paragraph",
			"severity":     "error",
			"property":     "visual_horizontal_alignment",
			"expected":     map[string]interface{}{"offsetMm": 0},
			"tolerance":    map[string]interface{}{"offsetMm": -1},
			"verification": []string{"visual"},
		}},
	}
	report, err := client.CheckStudentPaperWithContext(ctx, liveVisualDOCX(t), "go-integration-test", 1, "go-live-visual-rule", spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || report.Status != "completed" {
		t.Fatalf("unexpected visual report: %#v", report)
	}
	if len(report.Violations) == 0 || len(report.ReviewItems) != 0 || report.VisualVerdict != "repairable" {
		t.Fatalf("known visual violation was not deterministically reported: verdict=%s violations=%d reviews=%d", report.VisualVerdict, len(report.Violations), len(report.ReviewItems))
	}
	t.Logf("visual verdict=%s violations=%d reviews=%d", report.VisualVerdict, len(report.Violations), len(report.ReviewItems))
}

func TestPythonVisualClientLiveHeaderPositionRule(t *testing.T) {
	if os.Getenv("PYTHON_VISUAL_LIVE") != "1" {
		t.Skip("set PYTHON_VISUAL_LIVE=1 to run against a live Python OCR service")
	}
	client := NewPythonVisualClient(os.Getenv("PYTHON_SERVICE_URL"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	spec := map[string]interface{}{
		"specVersion": "1.0",
		"templateId":  "go-integration-header-rule",
		"rules": []interface{}{map[string]interface{}{
			"ruleId":       "header-too-low",
			"targetRole":   "header",
			"severity":     "error",
			"property":     "header_footer_position",
			"expected":     map[string]interface{}{"maxBottomMm": 0},
			"verification": []string{"visual"},
		}},
	}
	report, err := client.CheckStudentPaperWithContext(ctx, liveVisualDOCX(t), "go-integration-test", 1, "go-live-header-rule", spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || report.Status != "completed" {
		t.Fatalf("unexpected visual report: %#v", report)
	}
	if len(report.Violations) == 0 || report.VisualVerdict != "repairable" {
		t.Fatalf("header position violation was not reported: verdict=%s violations=%d reviews=%d", report.VisualVerdict, len(report.Violations), len(report.ReviewItems))
	}
}
