package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/verify"
)

const maxPatchAttempts = 3

type LoopController struct {
	store       interface{}
	patchWriter PatchWriter
	verifier    Verifier
}

func NewLoopController(store interface{}, patchWriter PatchWriter, verifier Verifier) *LoopController {
	return &LoopController{
		store:       store,
		patchWriter: patchWriter,
		verifier:    verifier,
	}
}

func (c *LoopController) Run(ctx context.Context, input RunInput) (RunResult, error) {
	if ctx == nil {
		return RunResult{}, fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}
	if strings.TrimSpace(input.OutputPath) == "" {
		return RunResult{}, fmt.Errorf("output path is empty")
	}
	if c == nil || c.verifier == nil {
		return RunResult{}, fmt.Errorf("verifier is nil")
	}

	current, err := c.verifier.Verify(ctx, input.OutputPath)
	if err != nil {
		return RunResult{}, err
	}
	result := RunResult{VerifyResult: current}
	seen := map[string]bool{}
	for {
		result.VerifyResult = current
		if current.Passed {
			result.Status = StatusVerifiedPass
			return result, nil
		}
		if len(current.FatalIssues) > 0 || len(current.RepairableIssues) == 0 || c.patchWriter == nil || result.Attempts >= maxPatchAttempts {
			result.Status = StatusManualReview
			return result, nil
		}
		fingerprint := issueFingerprint(current.RepairableIssues)
		if seen[fingerprint] {
			result.Status = StatusManualReview
			return result, nil
		}
		seen[fingerprint] = true
		snapshotBytes, snapErr := os.ReadFile(input.OutputPath)
		hasSnapshot := snapErr == nil
		perm := os.FileMode(0644)
		if hasSnapshot {
			if info, statErr := os.Stat(input.OutputPath); statErr == nil {
				perm = info.Mode().Perm()
			}
		}
		summary, err := applyPatchWriter(ctx, c.patchWriter, input.OutputPath, current.RepairableIssues)
		if err != nil {
			rolledBack := false
			if hasSnapshot {
				if restoreErr := restoreFileSnapshot(input.OutputPath, snapshotBytes, perm); restoreErr != nil {
					return RunResult{}, fmt.Errorf("patch failed (%w) and rollback failed: %v", err, restoreErr)
				}
				rolledBack = true
			}
			return RunResult{
				Status:         StatusManualReview,
				VerifyResult:   current,
				Attempts:       result.Attempts,
				PatchSummary:   result.PatchSummary,
				RolledBack:     rolledBack,
				RollbackReason: "patch_apply_error",
			}, err
		}
		result.Attempts++
		result.PatchSummary = append(result.PatchSummary, summary...)
		next, err := c.verifier.Verify(ctx, input.OutputPath)
		if err != nil {
			rolledBack := false
			if hasSnapshot {
				if restoreErr := restoreFileSnapshot(input.OutputPath, snapshotBytes, perm); restoreErr != nil {
					return RunResult{}, fmt.Errorf("reverify failed (%w) and rollback failed: %v", err, restoreErr)
				}
				rolledBack = true
			}
			return RunResult{
				Status:         StatusManualReview,
				VerifyResult:   current,
				Attempts:       result.Attempts,
				PatchSummary:   result.PatchSummary,
				RolledBack:     rolledBack,
				RollbackReason: "reverify_error",
			}, err
		}
		// 无退化门禁：若补丁引入新 FatalIssues，或重验未通过且 RepairableIssues 数量不降反增，立即回滚并转人工复核。
		rollbackReason := ""
		if len(next.FatalIssues) > len(current.FatalIssues) {
			rollbackReason = "patch_introduced_fatal_issues"
		} else if !next.Passed && len(next.RepairableIssues) > len(current.RepairableIssues) {
			rollbackReason = "patch_increased_repairable_issues"
		}
		if rollbackReason != "" {
			if hasSnapshot {
				if restoreErr := restoreFileSnapshot(input.OutputPath, snapshotBytes, perm); restoreErr != nil {
					return RunResult{}, fmt.Errorf("rollback failed (%s): %w", rollbackReason, restoreErr)
				}
			}
			result.RolledBack = true
			result.RollbackReason = rollbackReason
			result.VerifyResult = current
			result.Status = StatusManualReview
			return result, nil
		}
		current = next
	}
}

func applyPatchWriter(ctx context.Context, writer PatchWriter, path string, issues []verify.Issue) ([]string, error) {
	if aware, ok := writer.(IssueAwarePatchWriter); ok {
		return aware.ApplyForIssues(ctx, path, issues)
	}
	if staged, ok := writer.(StagedPatchWriter); ok {
		return staged.ApplyStages(ctx, path)
	}
	return nil, writer.Apply(ctx, path)
}

func restoreFileSnapshot(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".loop-rollback-*")
	if err != nil {
		return os.WriteFile(path, data, perm)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return os.WriteFile(path, data, perm)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return os.WriteFile(path, data, perm)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return os.WriteFile(path, data, perm)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return os.WriteFile(path, data, perm)
	}
	return nil
}

func issueFingerprint(issues []verify.Issue) string {
	parts := make([]string, 0, len(issues))
	for _, issue := range issues {
		parts = append(parts, issue.Kind+"|"+issue.Target+"|"+issue.Message)
	}
	sort.Strings(parts)
	return strings.Join(parts, "\n")
}
