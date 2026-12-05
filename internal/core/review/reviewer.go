package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/verify"
)

// Client is deliberately read-only: the reviewer never receives a DOCX path.
type Client interface {
	ChatCompletion(prompt string) (string, error)
}

type Packet struct {
	ComplianceStatus string         `json:"compliance_status"`
	ComplianceReason string         `json:"compliance_reason,omitempty"`
	FatalIssues      []verify.Issue `json:"fatal_issues,omitempty"`
	RepairableIssues []verify.Issue `json:"repairable_issues,omitempty"`
	Warnings         []verify.Issue `json:"warnings,omitempty"`
	TemplateScope    string         `json:"template_scope,omitempty"`
}

type Issue struct {
	NodeID   string   `json:"nodeId,omitempty"`
	Code     string   `json:"code"`
	Severity string   `json:"severity"`
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence,omitempty"`
}

type Result struct {
	Decision        string   `json:"decision"`
	Issues          []Issue  `json:"issues,omitempty"`
	MissingEvidence []string `json:"missingEvidence,omitempty"`
	Confidence      float64  `json:"confidence"`
}

func Review(ctx context.Context, client Client, packet Packet) (Result, error) {
	if ctx == nil || client == nil {
		return Result{}, fmt.Errorf("review context or client is nil")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	body, err := json.Marshal(packet)
	if err != nil {
		return Result{}, err
	}
	prompt := `You are a read-only thesis-format reviewer. Review only the deterministic evidence below. Do not guess school rules, edit the DOCX, or downgrade any deterministic fatal/error. Return JSON only, with this exact shape:
{"decision":"pass|review_required|reject","issues":[{"nodeId":"","code":"","severity":"warning|error","reason":"","evidence":[""]}],"missingEvidence":[],"confidence":0}
Keep every deterministic issue. If evidence is insufficient, return review_required. Do not invent new font, size, or spacing values. Evidence:
` + string(body)
	response, err := client.ChatCompletion(prompt)
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	response = strings.TrimSpace(response)
	if strings.HasPrefix(response, "```") {
		response = strings.TrimPrefix(response, "```")
		response = strings.TrimSpace(strings.TrimPrefix(response, "json"))
		response = strings.TrimSpace(strings.TrimSuffix(response, "```"))
	}
	var result Result
	if err := json.Unmarshal([]byte(response), &result); err != nil {
		return Result{}, fmt.Errorf("deepseek review returned invalid JSON: %w", err)
	}
	if result.Decision != "pass" && result.Decision != "review_required" && result.Decision != "reject" {
		return Result{}, fmt.Errorf("deepseek review returned invalid decision %q", result.Decision)
	}
	if result.Confidence < 0 || result.Confidence > 1 {
		return Result{}, fmt.Errorf("deepseek review returned invalid confidence %v", result.Confidence)
	}
	for _, issue := range result.Issues {
		if issue.Severity != "warning" && issue.Severity != "error" {
			return Result{}, fmt.Errorf("deepseek review returned invalid severity %q", issue.Severity)
		}
	}
	return result, nil
}

// Merge never lets a model turn a deterministic failure into a pass.
func Merge(base verify.Result, model Result) verify.Result {
	if model.Decision == "pass" {
		return base
	}
	for _, issue := range model.Issues {
		base.Warnings = append(base.Warnings, verify.Issue{
			Kind: "deepseek_" + issue.Code, Severity: issue.Severity,
			Message: issue.Reason, Target: issue.NodeID,
		})
	}
	if model.Decision == "reject" || model.Decision == "review_required" || len(model.MissingEvidence) > 0 {
		base.Passed = false
		if len(base.FatalIssues) == 0 && len(base.RepairableIssues) == 0 {
			base.ComplianceStatus = "review_required"
			base.ComplianceReason = "DeepSeek read-only review requires human review; deterministic checks remain authoritative"
		}
	}
	return base
}
