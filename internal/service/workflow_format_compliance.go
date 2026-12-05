package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/core/compliance"
	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func (s *paperWorkflowService) preflightWorkflowFormatCompliance(ctx context.Context, job *model.PaperWorkflowJob) (*formatcheck.Report, error) {
	var previous verify.Result
	if err := json.Unmarshal([]byte(job.VerifyResultJSON), &previous); err != nil {
		return nil, fmt.Errorf("read stored format diagnosis: %w", err)
	}
	sourceSHA, sourceErr := workflowTemplateSHA(job.Paper.FilePath)
	templateSHA := ""
	var templateErr error
	if job.CompiledTemplate.SchoolID != "single-template" {
		templateSHA, templateErr = workflowTemplateSHA(job.CompiledTemplate.SourceFilePath)
	}
	context := formatcheck.Context{}
	source := formatcheck.Artifact{Name: job.Paper.FileName, SHA256: sourceSHA}
	template := formatcheck.Artifact{Name: job.CompiledTemplate.TemplateName, Version: job.CompiledTemplate.TemplateVersion, SHA256: templateSHA}
	if previous.FormatCompliance != nil {
		context = previous.FormatCompliance.Context
		// The job's original binding survives re-runs; new bytes need a new job.
		source, template = previous.FormatCompliance.Source, previous.FormatCompliance.Template
	}
	report := formatcheck.Diagnose(context, source, template, time.Now().UTC().Format(time.RFC3339))
	var readErrors []error
	if sourceErr != nil {
		markWorkflowBindingUnavailable(&report, "C24", source.SHA256)
		readErrors = append(readErrors, fmt.Errorf("read bound manuscript: %w", sourceErr))
	} else if source.SHA256 != sourceSHA {
		report.Checks[23].Status, report.Checks[23].Reason = formatcheck.Conflict, "源稿字节已变化；原稿诊断和旧报告不能证明当前文件"
		appendWorkflowBindingConflict(&report, "C24", source.SHA256, sourceSHA)
	}
	if templateErr != nil {
		markWorkflowBindingUnavailable(&report, "C01", template.SHA256)
		readErrors = append(readErrors, fmt.Errorf("read bound template: %w", templateErr))
	} else if template.SHA256 != templateSHA {
		report.Checks[0].Status, report.Checks[0].Reason = formatcheck.Conflict, "所选模板字节已变化；原模板规则和旧报告不能继续使用"
		appendWorkflowBindingConflict(&report, "C01", template.SHA256, templateSHA)
	}
	if err := s.persistWorkflowFormatPreflight(ctx, job, &report); err != nil {
		return nil, errors.Join(append(readErrors, err)...)
	}
	if len(readErrors) > 0 {
		return nil, errors.Join(readErrors...)
	}
	for _, check := range report.Checks {
		if check.Status == formatcheck.Conflict {
			return nil, ErrWorkflowInputsChanged
		}
	}
	return &report, nil
}

func (s *paperWorkflowService) verifyWorkflowFormatBindings(ctx context.Context, job *model.PaperWorkflowJob, report *formatcheck.Report) error {
	sourceSHA, err := workflowTemplateSHA(job.Paper.FilePath)
	if err != nil {
		markWorkflowBindingUnavailable(report, "C24", report.Source.SHA256)
		return errors.Join(fmt.Errorf("recheck manuscript binding: %w", err), s.persistWorkflowFormatPreflight(ctx, job, report))
	}
	templateSHA := ""
	if job.CompiledTemplate.SchoolID != "single-template" {
		templateSHA, err = workflowTemplateSHA(job.CompiledTemplate.SourceFilePath)
		if err != nil {
			markWorkflowBindingUnavailable(report, "C01", report.Template.SHA256)
			return errors.Join(fmt.Errorf("recheck template binding: %w", err), s.persistWorkflowFormatPreflight(ctx, job, report))
		}
	}
	if sourceSHA == report.Source.SHA256 && templateSHA == report.Template.SHA256 {
		return nil
	}
	if sourceSHA != report.Source.SHA256 {
		report.Checks[23].Status, report.Checks[23].Reason = formatcheck.Conflict, "运行期间源稿已变化，当前输出不能绑定为原稿的修订文件"
		appendWorkflowBindingConflict(report, "C24", report.Source.SHA256, sourceSHA)
	}
	if templateSHA != report.Template.SHA256 {
		report.Checks[0].Status, report.Checks[0].Reason = formatcheck.Conflict, "运行期间模板已变化，当前规则和输出需重新绑定"
		appendWorkflowBindingConflict(report, "C01", report.Template.SHA256, templateSHA)
	}
	if err := s.persistWorkflowFormatPreflight(ctx, job, report); err != nil {
		return err
	}
	return ErrWorkflowInputsChanged
}

func appendWorkflowBindingConflict(report *formatcheck.Report, id, expected, actual string) {
	report.AddEvidence(id, formatcheck.Evidence{Expected: expected, Actual: actual, ArtifactSHA256: actual,
		Location: "server_input_binding", Method: "sha256", ToolVersion: "go-crypto/sha256",
		Scope: "任务创建时绑定的文件与当前实际文件字节比对", CheckedAt: time.Now().UTC().Format(time.RFC3339)})
}

func markWorkflowBindingUnavailable(report *formatcheck.Report, id, expected string) {
	for i := range report.Checks {
		if report.Checks[i].ID == id {
			report.Checks[i].Status, report.Checks[i].Reason = formatcheck.Missing, "已绑定的源稿或模板当前不可读取；保留原SHA，旧结果不能证明当前输入"
			break
		}
	}
	report.AddEvidence(id, formatcheck.Evidence{Expected: expected, Actual: "unavailable",
		Location: "server_input_binding", Method: "input_read", ToolVersion: "go-standard-library",
		Scope: "实际输入读取失败，未完成字节比对；不复用旧通过或下载结果", CheckedAt: time.Now().UTC().Format(time.RFC3339)})
}

func (s *paperWorkflowService) persistWorkflowFormatPreflight(ctx context.Context, job *model.PaperWorkflowJob, report *formatcheck.Report) error {
	data, err := json.Marshal(verify.Result{FormatCompliance: report})
	if err != nil {
		return fmt.Errorf("marshal format diagnosis: %w", err)
	}
	status, stage := workflow.StatusUploaded, "preflight"
	for _, check := range report.Checks {
		if check.Status == formatcheck.Conflict {
			status, stage = workflow.StatusManualReview, workflow.StageManualReview
			break
		}
		for _, observation := range check.Evidence {
			if observation.Method == "input_read" && observation.Actual == "unavailable" {
				status, stage = workflow.StatusManualReview, workflow.StageManualReview
			}
		}
	}
	updates := map[string]any{"verify_result_json": string(data), "result_summary_json": "{}", "download_path": "", "confirmed": false,
		"status": string(status), "stage": stage}
	// Both APIs expose the same artifact; invalidate both references atomically.
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updated := tx.Model(&model.PaperWorkflowJob{}).Where("id = ? AND user_id = ?", job.ID, job.UserID).Updates(updates)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		updated = tx.Model(&model.Paper{}).Where("id = ? AND user_id = ?", job.PaperID, job.UserID).
			Updates(map[string]any{"corrected_file_path": "", "status": string(status), "latest_job_id": job.ID})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}); err != nil {
		return fmt.Errorf("persist format preflight: %w", err)
	}
	return nil
}

// Each group remains unverified after partial machine checks, even when all
// observed properties pass. No renderer or human report is fabricated here.
func completeWorkflowFormatCompliance(report *formatcheck.Report, audit workflowRuleAudit, result verify.Result, outputSHA string) {
	report.Phase = "post_format"
	report.Output = formatcheck.Artifact{Name: "formatted.docx", SHA256: outputSHA}
	if outputSHA == "" || audit.OutputSHA != outputSHA {
		report.Checks[23].Status, report.Checks[23].Reason = formatcheck.Conflict, "规则审计与最终文件SHA未绑定；旧审计不能证明当前输出"
		report.AddEvidence("C24", formatcheck.Evidence{Expected: outputSHA, Actual: audit.OutputSHA, Location: "verify_result.rule_audit.output_sha256", ArtifactSHA256: outputSHA, Method: "sha256_binding", ToolVersion: "rule-execution-v1", Scope: "仅检查审计报告对应的文件版本", CheckedAt: time.Now().UTC().Format(time.RFC3339)})
		return
	}
	groupCounts := make(map[string]map[string]int)
	add := func(id, status string) {
		if id == "" {
			return
		}
		if groupCounts[id] == nil {
			groupCounts[id] = make(map[string]int)
		}
		groupCounts[id][status]++
	}
	for _, trace := range audit.Entries {
		id := ""
		switch {
		case strings.HasPrefix(trace.RuleID, "style."):
			id = "C04"
			if trace.Plan != nil && trace.Plan.Role == "formula" {
				add("C11", trace.Verification)
			}
		case strings.HasPrefix(trace.RuleID, "header"), strings.HasPrefix(trace.RuleID, "footer"):
			id = "C06"
		case strings.HasPrefix(trace.RuleID, "toc."), strings.HasPrefix(trace.RuleID, "tc."):
			id = "C07"
		case strings.HasPrefix(trace.RuleID, "formula."), strings.HasPrefix(trace.RuleID, "layout.numbered_equation_"):
			id = "C11"
		}
		add(id, trace.Verification)
	}
	for _, decision := range audit.Compliance {
		id := "C04"
		if decision.Role == "page_setup" {
			id = "C05"
		}
		status := "review"
		switch decision.Decision {
		case compliance.Pass:
			status = "pass"
		case compliance.Fix:
			status = "fail"
		}
		add(id, status)
	}
	for _, check := range report.Checks {
		counts := groupCounts[check.ID]
		if len(counts) == 0 {
			continue
		}
		report.AddEvidence(check.ID, formatcheck.Evidence{Location: "verify_result.rule_audit", ArtifactSHA256: outputSHA,
			Method: "deterministic_ooxml_rule_audit", ToolVersion: templateprofile.Version,
			Scope:     "仅覆盖所选模板已提取规则与已定位节点；不证明规范最新、覆盖完整或PDF视觉正确",
			CheckedAt: time.Now().UTC().Format(time.RFC3339), Counts: counts})
	}
	fatalCount := len(result.FatalIssues)
	report.AddEvidence("C24", formatcheck.Evidence{Location: "verify_result", ArtifactSHA256: outputSHA,
		Method: "workflow_verifier", ToolVersion: templateprofile.Version, CheckedAt: time.Now().UTC().Format(time.RFC3339),
		Scope:  "工程校验结果；尚未完成PDF全页、字体嵌入、独立复核或作者最终确认",
		Counts: map[string]int{"fail": fatalCount, "fatal_issues": fatalCount, "repairable_issues": len(result.RepairableIssues), "warnings": len(result.Warnings)}})
	appendWorkflowPDFEvidence(report, result, outputSHA)
	// This is a diagnosis, not the independent production-accuracy acceptance gate.
	report.AcceptanceStatus, report.ProductionAccuracyClaim = formatcheck.NotVerified, false
}
