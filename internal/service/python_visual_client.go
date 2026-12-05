package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// PythonVisualClient is the Go-side adapter for the Python OCR/visual service.
type PythonVisualClient struct {
	BaseURL string
	HTTP    *http.Client
}

type pythonVisualHTTPError struct {
	StatusCode int
	Body       string
}

func (e *pythonVisualHTTPError) Error() string {
	return fmt.Sprintf("python visual service HTTP %d: %s", e.StatusCode, e.Body)
}

func isPythonVisualNotFound(err error) bool {
	var httpErr *pythonVisualHTTPError
	return errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound
}

type PythonVisualReport struct {
	Status        string                    `json:"status"`
	VisualVerdict string                    `json:"visualVerdict"`
	Violations    []map[string]interface{}  `json:"violations"`
	ReviewItems   []map[string]interface{}  `json:"reviewItems"`
	Observations  []PythonVisualObservation `json:"observations"`
}

// PythonVisualObservation preserves the source-specific facts collected by
// PyMuPDF, OCR or layout analysis. Go turns these into Evidence only after the
// node ID is known; a rendered PDF font is never treated as an OOXML font.
type PythonVisualObservation struct {
	EvidenceID   string    `json:"evidenceId"`
	SourceType   string    `json:"sourceType"`
	SourceNodeID string    `json:"sourceNodeId"`
	Property     string    `json:"property"`
	Value        any       `json:"value"`
	Unit         string    `json:"unit"`
	Text         string    `json:"text"`
	Page         int       `json:"page"`
	BBox         []float64 `json:"bbox"`
	Confidence   float64   `json:"confidence"`
}

func (report *PythonVisualReport) EvidenceForNode(nodeID string) []evidence.Item {
	if report == nil || strings.TrimSpace(nodeID) == "" {
		return nil
	}
	items := make([]evidence.Item, 0)
	for _, observation := range report.Observations {
		if observation.SourceNodeID != nodeID || observation.EvidenceID == "" {
			continue
		}
		item := evidence.Item{EvidenceID: observation.EvidenceID, SourceType: observation.SourceType, SourceNodeID: nodeID, Property: observation.Property, RawValue: observation.Value, Unit: observation.Unit, Text: observation.Text, Page: observation.Page, BBox: append([]float64(nil), observation.BBox...), Confidence: observation.Confidence}
		if observation.Property == "size_pt" {
			item.Normalized = observation.Value
			item.Unit = "pt"
		}
		items = append(items, item)
	}
	return items
}

type pythonEnvelope struct {
	Code string          `json:"code"`
	Data json.RawMessage `json:"data"`
}

func NewPythonVisualClient(baseURL string) *PythonVisualClient {
	return &PythonVisualClient{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 10 * time.Minute},
	}
}

func (c *PythonVisualClient) enabled() bool {
	return c != nil && c.BaseURL != "" && ocrEnhancementEnabled()
}

func (c *PythonVisualClient) Health(ctx context.Context) error {
	if !c.enabled() {
		return fmt.Errorf("python visual service is disabled or not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("python health returned HTTP %d", resp.StatusCode)
	}
	log.Printf("[PYTHON_VISUAL] health ok url=%s", c.BaseURL)
	return nil
}

func (c *PythonVisualClient) RegisterTemplate(ctx context.Context, docxPath, templateID string, metadata, spec map[string]interface{}) error {
	if !c.enabled() {
		log.Printf("[PYTHON_VISUAL] register skipped template=%s reason=disabled or PYTHON_SERVICE_URL is empty", templateID)
		return nil
	}
	log.Printf("[PYTHON_VISUAL] register start template=%s url=%s file=%s", templateID, c.BaseURL, docxPath)
	body, contentType, err := multipartPayload(docxPath, "template_file", map[string]string{
		"metadata":        marshalString(metadata),
		"compliance_spec": marshalString(spec),
	})
	if err != nil {
		return err
	}
	var envelope pythonEnvelope
	if err := c.post(ctx, "/api/v1/templates", body, contentType, &envelope); err != nil {
		return err
	}
	if envelope.Code != "OK" {
		return fmt.Errorf("python template registration failed: %s", envelope.Code)
	}
	log.Printf("[PYTHON_VISUAL] register completed template=%s", templateID)
	return nil
}

func (c *PythonVisualClient) TemplateBaseline(ctx context.Context, templateID string) (map[string]interface{}, error) {
	if !c.enabled() {
		return nil, fmt.Errorf("python visual service is disabled or not configured")
	}
	var envelope pythonEnvelope
	if err := c.get(ctx, "/api/v1/templates/"+url.PathEscape(templateID)+"/baseline", &envelope); err != nil {
		return nil, err
	}
	if envelope.Code != "OK" {
		return nil, fmt.Errorf("python template baseline failed: %s", envelope.Code)
	}
	var baseline map[string]interface{}
	if err := json.Unmarshal(envelope.Data, &baseline); err != nil {
		return nil, err
	}
	return baseline, nil
}

// TemplatePDFEvidence maps saved template PDF lines back to their OOXML nodes.
// It is intentionally conservative: ambiguous text remains unmapped.
func (c *PythonVisualClient) TemplatePDFEvidence(ctx context.Context, templateID string, nodes []paperast.Node) (map[string][]evidence.Item, error) {
	baseline, err := c.TemplateBaseline(ctx, templateID)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(baseline)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		PDFPages []struct {
			Page    int `json:"page"`
			PDFText []struct {
				Text       string    `json:"text"`
				BBox       []float64 `json:"bbox"`
				Normalized []float64 `json:"normalized"`
				Font       string    `json:"font"`
				SizePt     float64   `json:"sizePt"`
				Alignment  string    `json:"alignment"`
			} `json:"pdfText"`
		} `json:"pdfPages"`
		Pages []struct {
			Page    int `json:"page"`
			PDFText []struct {
				Text       string    `json:"text"`
				BBox       []float64 `json:"bbox"`
				Normalized []float64 `json:"normalized"`
				Font       string    `json:"font"`
				SizePt     float64   `json:"sizePt"`
				Alignment  string    `json:"alignment"`
			} `json:"pdfText"`
		} `json:"pages"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.PDFPages) > 0 {
		parsed.Pages = parsed.PDFPages
	}
	result := map[string][]evidence.Item{}
	for _, page := range parsed.Pages {
		for index, line := range page.PDFText {
			nodeID := matchTemplatePDFNode(line.Text, nodes)
			if nodeID == "" || len(line.BBox) != 4 {
				continue
			}
			base := fmt.Sprintf("template-pdf:%d:%d", page.Page, index+1)
			result[nodeID] = append(result[nodeID], evidence.Item{EvidenceID: base + ":bbox", SourceType: "pdf_observation", SourceNodeID: nodeID, Property: "bbox", RawValue: line.BBox, Page: page.Page, BBox: line.BBox, Confidence: 1})
			if len(line.Normalized) == 4 {
				result[nodeID] = append(result[nodeID], evidence.Item{EvidenceID: base + ":normalized-bbox", SourceType: "pdf_observation", SourceNodeID: nodeID, Property: "normalized_bbox", RawValue: line.Normalized, Unit: "page_fraction", Page: page.Page, BBox: line.BBox, Confidence: 1})
			}
			if line.Font != "" {
				result[nodeID] = append(result[nodeID], evidence.Item{EvidenceID: base + ":font", SourceType: "pdf_observation", SourceNodeID: nodeID, Property: "font.rendered", RawValue: line.Font, Page: page.Page, BBox: line.BBox, Confidence: 1})
			}
			if line.SizePt > 0 {
				result[nodeID] = append(result[nodeID], evidence.Item{EvidenceID: base + ":size", SourceType: "pdf_observation", SourceNodeID: nodeID, Property: "size_pt", RawValue: line.SizePt, Normalized: line.SizePt, Unit: "pt", Page: page.Page, BBox: line.BBox, Confidence: 1})
			}
			if line.Alignment != "" {
				result[nodeID] = append(result[nodeID], evidence.Item{EvidenceID: base + ":alignment", SourceType: "pdf_observation", SourceNodeID: nodeID, Property: "alignment", RawValue: line.Alignment, Page: page.Page, BBox: line.BBox, Confidence: 1})
			}
		}
	}
	return result, nil
}

func matchTemplatePDFNode(text string, nodes []paperast.Node) string {
	want := normalizeVisualNodeText(text)
	if want == "" {
		return ""
	}
	matched := ""
	for _, node := range nodes {
		if node.NodeType != "paragraph" && node.NodeType != "instruction_textbox" {
			continue
		}
		got := normalizeVisualNodeText(node.Text)
		if got == want {
			if matched != "" {
				return ""
			}
			matched = node.NodeID
		}
	}
	return matched
}

func normalizeVisualNodeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\u3000' {
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(text)))
}

func (c *PythonVisualClient) CheckStudentPaper(ctx context.Context, docxPath, templateID string, templateVersion int, documentID string) (*PythonVisualReport, error) {
	nodes, err := visualDocumentNodes(docxPath)
	if err != nil {
		return nil, err
	}
	return c.CheckStudentPaperWithContext(ctx, docxPath, templateID, templateVersion, documentID, nil, nodes)
}

func visualDocumentNodes(path string) ([]map[string]interface{}, error) {
	ast, err := paperast.Extract(path)
	if err != nil {
		return nil, err
	}
	return visualDocumentNodesFromAST(ast), nil
}

func visualDocumentNodesFromAST(ast paperast.Snapshot) []map[string]interface{} {
	nodes := make([]map[string]interface{}, 0, len(ast.Nodes))
	for _, node := range ast.Nodes {
		// Image nodes intentionally have no visible text, but Python needs their
		// stable OOXML IDs to attach PP-Structure figure regions to a repairable
		// document object. Other empty nodes remain irrelevant to visual mapping.
		if strings.TrimSpace(node.Text) == "" && node.SemanticRole != "image" {
			continue
		}
		nodes = append(nodes, map[string]interface{}{
			"nodeId":         node.NodeID,
			"role":           visualRole(node),
			"text":           node.Text,
			"paragraphIndex": node.Index,
			"sectionIndex":   0,
			"sectionId":      node.SectionID,
			"confidence":     node.Confidence,
			"source":         "go_paper_ast",
			"sourcePart":     node.SourcePart,
			"nodeType":       node.NodeType,
			"parentNodeId":   node.ParentNodeID,
		})
	}
	return nodes
}

func visualRole(node paperast.Node) string {
	if node.SemanticRole == "heading" && node.LogicalLevel >= 1 && node.LogicalLevel <= 4 {
		return fmt.Sprintf("heading_%d", node.LogicalLevel)
	}
	return node.SemanticRole
}

func (c *PythonVisualClient) CheckStudentPaperWithContext(ctx context.Context, docxPath, templateID string, templateVersion int, documentID string, spec map[string]interface{}, nodes []map[string]interface{}) (*PythonVisualReport, error) {
	return c.checkStudentPaperWithContextMode(ctx, docxPath, templateID, templateVersion, documentID, spec, nodes, "full")
}

// CollectStudentPDFEvidence renders the unmodified student DOCX and returns
// only mapped PDF positions. It is the pre-format structural input for role
// recognition, so it never asks OCR/layout models or compliance rules to make
// a formatting decision.
func (c *PythonVisualClient) CollectStudentPDFEvidence(ctx context.Context, docxPath, templateID string, templateVersion int, documentID string, ast paperast.Snapshot) (map[string][]evidence.Item, error) {
	report, err := c.checkStudentPaperWithContextMode(ctx, docxPath, templateID, templateVersion, documentID+"-role-evidence", nil, visualDocumentNodesFromAST(ast), "pdf_evidence_only")
	if err != nil {
		return nil, err
	}
	result := make(map[string][]evidence.Item)
	for _, observation := range report.Observations {
		if observation.SourceType != "pdf_observation" || observation.SourceNodeID == "" || observation.Page <= 0 || (observation.Property != "bbox" && observation.Property != "normalized_bbox" && observation.Property != "bbox_union" && observation.Property != "normalized_bbox_union" && observation.Property != "page_region") || len(observation.BBox) != 4 {
			continue
		}
		result[observation.SourceNodeID] = append(result[observation.SourceNodeID], evidence.Item{
			EvidenceID: observation.EvidenceID, SourceType: observation.SourceType, SourceNodeID: observation.SourceNodeID,
			Property: observation.Property, RawValue: observation.Value, Unit: observation.Unit,
			Text: observation.Text, Page: observation.Page, BBox: append([]float64(nil), observation.BBox...), Confidence: observation.Confidence,
		})
	}
	return result, nil
}

func evidenceItemCount(byNode map[string][]evidence.Item) int {
	count := 0
	for _, items := range byNode {
		count += len(items)
	}
	return count
}

func (c *PythonVisualClient) checkStudentPaperWithContextMode(ctx context.Context, docxPath, templateID string, templateVersion int, documentID string, spec map[string]interface{}, nodes []map[string]interface{}, checkMode string) (*PythonVisualReport, error) {
	if !c.enabled() {
		err := fmt.Errorf("python visual service is disabled or not configured")
		log.Printf("[PYTHON_VISUAL] check skipped document=%s template=%s reason=%v", documentID, templateID, err)
		return nil, err
	}
	if spec == nil {
		spec = map[string]interface{}{"specVersion": "1.0", "templateId": templateID, "rules": []interface{}{}}
	}
	var err error
	if nodes == nil {
		nodes, err = visualDocumentNodes(docxPath)
		if err != nil {
			log.Printf("[PYTHON_VISUAL] node extraction failed document=%s file=%s err=%v", documentID, docxPath, err)
			return nil, fmt.Errorf("extract document nodes: %w", err)
		}
	}
	body, contentType, err := multipartPayload(docxPath, "student_file", map[string]string{
		"template_id":      templateID,
		"template_version": fmt.Sprintf("%d", templateVersion),
		"request_meta": marshalString(map[string]interface{}{
			"taskId":       "go-" + documentID,
			"paperId":      documentID,
			"paperVersion": 1,
			"checkMode":    checkMode,
			"ocrEnabled":   ocrEnhancementEnabled(),
		}),
		"compliance_spec": marshalString(spec),
		"document_nodes": marshalString(map[string]interface{}{
			"documentId": documentID, "nodes": nodes,
		}),
	})
	if err != nil {
		log.Printf("[PYTHON_VISUAL] multipart build failed document=%s file=%s err=%v", documentID, docxPath, err)
		return nil, err
	}
	var accepted pythonEnvelope
	ruleCount := 0
	if rules, ok := spec["rules"].([]interface{}); ok {
		ruleCount = len(rules)
	}
	log.Printf("[PYTHON_VISUAL] check start document=%s template=%s url=%s nodes=%d rules=%d file=%s", documentID, templateID, c.BaseURL, len(nodes), ruleCount, docxPath)
	if err := c.post(ctx, "/api/v1/visual-checks", body, contentType, &accepted); err != nil {
		log.Printf("[PYTHON_VISUAL] check request failed document=%s url=%s err=%v", documentID, c.BaseURL, err)
		return nil, err
	}
	var job struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(accepted.Data, &job); err != nil || job.JobID == "" {
		return nil, fmt.Errorf("python visual service returned invalid job: %s", string(accepted.Data))
	}
	log.Printf("[PYTHON_VISUAL] check accepted document=%s job=%s", documentID, job.JobID)

	// The workflow context owns the deadline (PYTHON_VISUAL_TIMEOUT).  A fixed
	// poll count used to impose a hidden six-minute limit before that context.
	for attempts := 0; ; attempts++ {
		if attempts > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		var result pythonEnvelope
		if err := c.get(ctx, "/api/v1/visual-checks/"+url.PathEscape(job.JobID), &result); err != nil {
			log.Printf("[PYTHON_VISUAL] result poll failed document=%s job=%s err=%v", documentID, job.JobID, err)
			return nil, err
		}
		var report PythonVisualReport
		if len(result.Data) > 0 {
			_ = json.Unmarshal(result.Data, &report)
		}
		if report.Status == "completed" {
			log.Printf("[PYTHON_VISUAL] check completed document=%s job=%s verdict=%s violations=%d reviews=%d", documentID, job.JobID, report.VisualVerdict, len(report.Violations), len(report.ReviewItems))
			return &report, nil
		}
		if report.Status == "failed" || result.Code == "ANALYSIS_FAILED" {
			log.Printf("[PYTHON_VISUAL] worker reported failure document=%s job=%s data=%s", documentID, job.JobID, string(result.Data))
			return nil, fmt.Errorf("python visual job failed: %s", string(result.Data))
		}
	}
}

func (c *PythonVisualClient) post(ctx context.Context, path string, body io.Reader, contentType string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	return c.do(req, out)
}

func (c *PythonVisualClient) get(ctx context.Context, path string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	return c.do(req, out)
}

func (c *PythonVisualClient) do(req *http.Request, out interface{}) error {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		log.Printf("[PYTHON_VISUAL] HTTP error method=%s path=%s status=%d body=%s", req.Method, req.URL.Path, resp.StatusCode, strings.TrimSpace(string(data)))
		return &pythonVisualHTTPError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	return json.Unmarshal(data, out)
}

func multipartPayload(path, fileField string, fields map[string]string) (io.Reader, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(fileField, filepath.Base(path))
	if err != nil {
		return nil, "", err
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, "", err
	}
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return bytes.NewReader(body.Bytes()), writer.FormDataContentType(), nil
}

func marshalString(value interface{}) string {
	b, _ := json.Marshal(value)
	return string(b)
}
