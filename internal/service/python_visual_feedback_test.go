package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/pkg/formatchecker"
)

func TestPythonVisualNotFound(t *testing.T) {
	err := &pythonVisualHTTPError{StatusCode: http.StatusNotFound, Body: "missing"}
	if !isPythonVisualNotFound(err) {
		t.Fatal("404 must be identified as a missing Python visual resource")
	}
	if isPythonVisualNotFound(errors.New("other failure")) {
		t.Fatal("ordinary errors must not be treated as a missing baseline")
	}
}

func TestBuildPythonVisualSpec(t *testing.T) {
	spec := buildPythonVisualSpec("tpl", map[string]interface{}{
		"body":      map[string]interface{}{"alignment": "center"},
		"heading_1": map[string]interface{}{"alignment": "left"},
	})
	rules, ok := spec["rules"].([]interface{})
	if !ok || len(rules) != 1 {
		t.Fatalf("visual rules = %#v, want one concrete center rule", spec["rules"])
	}
}

func TestVisualRoleMapsBodyToPythonRole(t *testing.T) {
	if got := visualRole(paperast.Node{SemanticRole: "body_paragraph"}); got != "body_paragraph" {
		t.Fatalf("visualRole(body) = %q", got)
	}
}

func TestVisualDocumentNodesIncludesTextlessImage(t *testing.T) {
	nodes := visualDocumentNodesFromAST(paperast.Snapshot{Nodes: []paperast.Node{
		{NodeID: "body:image:000001", SemanticRole: "image", NodeType: "image", SourcePart: "word/document.xml"},
		{NodeID: "empty", SemanticRole: "body_paragraph", NodeType: "paragraph", SourcePart: "word/document.xml"},
	}})
	if len(nodes) != 1 || nodes[0]["nodeId"] != "body:image:000001" || nodes[0]["role"] != "image" {
		t.Fatalf("visual nodes = %#v", nodes)
	}
}

func TestPythonVisualReportPreservesTypedObservations(t *testing.T) {
	report := &PythonVisualReport{Observations: []PythonVisualObservation{{EvidenceID: "pdf:1:1:size", SourceType: "pdf_observation", SourceNodeID: "p:1", Property: "size_pt", Value: 16.0, Unit: "pt", Page: 1, BBox: []float64{1, 2, 3, 4}, Confidence: .98}}}
	items := report.EvidenceForNode("p:1")
	if len(items) != 1 || items[0].Normalized != 16.0 || items[0].Page != 1 || items[0].Confidence != .98 {
		t.Fatalf("typed observations lost: %#v", items)
	}
}

func TestPythonVisualReportPreservesRenderedFontObservation(t *testing.T) {
	report := &PythonVisualReport{Observations: []PythonVisualObservation{{EvidenceID: "pdf:1:1:font", SourceType: "pdf_observation", SourceNodeID: "p:1", Property: "font.rendered", Value: "Times", Unit: "font_name", Page: 1, BBox: []float64{1, 2, 3, 4}, Confidence: .98}}}
	items := report.EvidenceForNode("p:1")
	if len(items) != 1 || items[0].Property != "font.rendered" || items[0].RawValue != "Times" || items[0].SourceNodeID != "p:1" {
		t.Fatalf("rendered font evidence lost: %#v", items)
	}
}

func TestMatchTemplatePDFNodeRequiresUniqueNormalizedText(t *testing.T) {
	nodes := []paperast.Node{
		{NodeID: "p:1", NodeType: "paragraph", Text: "Chapter One"},
		{NodeID: "p:2", NodeType: "paragraph", Text: "Different"},
	}
	if got := matchTemplatePDFNode("Chapter   One", nodes); got != "p:1" {
		t.Fatalf("mapped node=%q", got)
	}
	nodes = append(nodes, paperast.Node{NodeID: "p:3", NodeType: "paragraph", Text: "Chapter One"})
	if got := matchTemplatePDFNode("Chapter One", nodes); got != "" {
		t.Fatalf("ambiguous mapping=%q", got)
	}
}

func TestMatchTemplatePDFNodeIncludesInstructionTextbox(t *testing.T) {
	nodes := []paperast.Node{{NodeID: "textbox:1", NodeType: "instruction_textbox", Text: "Leave one line"}}
	if got := matchTemplatePDFNode("Leave one line", nodes); got != "textbox:1" {
		t.Fatalf("instruction textbox mapped node=%q", got)
	}
}

func TestPythonVisualIssueCarriesConservativeRepair(t *testing.T) {
	issue := pythonVisualIssue(map[string]interface{}{
		"violationId": "vio-1",
		"nodeId":      "para-3",
		"page":        float64(1),
		"confidence":  float64(0.95),
		"message":     "not centered",
		"suggestedRepair": map[string]interface{}{
			"action":   "set_paragraph_alignment",
			"property": "alignment",
			"value":    "center",
		},
	}, "error")
	if issue.Suggestion == nil || issue.Details["auto_repair"] != true {
		t.Fatalf("expected auto repair metadata: %#v", issue)
	}
	repairs := visualRepairsFromIssues([]formatchecker.FormatIssue{issue}, map[string]struct{}{"vio-1": {}})
	if len(repairs) != 1 || repairs[0]["node_id"] != "para-3" {
		t.Fatalf("repairs = %#v", repairs)
	}
}

func TestPythonVisualIssueDoesNotAutoRepairReviewOnly(t *testing.T) {
	issue := pythonVisualIssue(map[string]interface{}{
		"reviewId":   "review-1",
		"nodeId":     "",
		"confidence": float64(0.99),
		"reason":     "baseline drift",
	}, "warning")
	if issue.Suggestion != nil || issue.Details["auto_repair"] == true {
		t.Fatalf("review item became auto repair: %#v", issue)
	}
}
