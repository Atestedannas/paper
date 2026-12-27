package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

// ErrJobStateConflict 表示多实例并发运行或终态已被其他运行写入。
var ErrJobStateConflict = errors.New("workflow job state conflict")

type Store struct {
	db *gorm.DB
}

func NewStore(db *gorm.DB) *Store {
	return &Store{db: db}
}

func (s *Store) UpdateJobResult(ctx context.Context, jobID uuid.UUID, status Status, stage string, downloadPath string, verifyResult verify.Result) error {
	if ctx == nil {
		return fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.db == nil {
		return fmt.Errorf("workflow store db is nil")
	}

	payload, err := json.Marshal(verifyResult)
	if err != nil {
		return fmt.Errorf("marshal verify result: %w", err)
	}

	result := s.db.WithContext(ctx).
		Model(&model.PaperWorkflowJob{}).
		Where("id = ?", jobID).
		Updates(map[string]any{
			"status":             string(status),
			"stage":              stage,
			"download_path":      downloadPath,
			"verify_result_json": string(payload),
			"updated_at":         time.Now().UTC(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// ClaimJobRunning 在数据库层原子认领任务为 running，阻止多实例并发双跑同一任务。
func (s *Store) ClaimJobRunning(ctx context.Context, jobID, userID uuid.UUID) (time.Time, error) {
	if ctx == nil {
		return time.Time{}, fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	if s == nil || s.db == nil {
		return time.Time{}, fmt.Errorf("workflow store db is nil")
	}
	now := time.Now().UTC()
	res := s.db.WithContext(ctx).
		Model(&model.PaperWorkflowJob{}).
		Where("id = ? AND user_id = ? AND status != ?", jobID, userID, string(StatusRunning)).
		Updates(map[string]any{
			"status":     string(StatusRunning),
			"stage":      string(StatusRunning),
			"updated_at": now,
		})
	if res.Error != nil {
		return time.Time{}, res.Error
	}
	if res.RowsAffected == 0 {
		return time.Time{}, ErrJobStateConflict
	}
	return now, nil
}

// UpdateJobResultCAS 仅在当前数据库状态等于 expectedStatus 时才写入结果，防止晚完成的旧运行覆盖新终态。
func (s *Store) UpdateJobResultCAS(ctx context.Context, jobID uuid.UUID, expectedStatus Status, status Status, stage string, downloadPath string, verifyResult verify.Result) error {
	if ctx == nil {
		return fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.db == nil {
		return fmt.Errorf("workflow store db is nil")
	}

	payload, err := json.Marshal(verifyResult)
	if err != nil {
		return fmt.Errorf("marshal verify result: %w", err)
	}

	result := s.db.WithContext(ctx).
		Model(&model.PaperWorkflowJob{}).
		Where("id = ? AND status = ?", jobID, string(expectedStatus)).
		Updates(map[string]any{
			"status":             string(status),
			"stage":              stage,
			"download_path":      downloadPath,
			"verify_result_json": string(payload),
			"updated_at":         time.Now().UTC(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrJobStateConflict
	}

	return nil
}

// MarkJobFailed 在工作流任务失败或发生 panic 时原子性持久化 failed 终态，
// 并同步更新关联 papers.status='failed'，避免前端无限轮询。
// 保留既有 verifyResult 中的 format_compliance 诊断绑定不被覆盖，且不会覆盖已进入 verified_pass 或 manual_review 的可交付终态。
func (s *Store) MarkJobFailed(ctx context.Context, jobID, paperID uuid.UUID, existingVerifyJSON string, errMsg string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("workflow store db is nil")
	}
	persistCtx := ctx
	if persistCtx == nil || persistCtx.Err() != nil {
		var cancel context.CancelFunc
		persistCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}

	var resultObj verify.Result
	if existingVerifyJSON != "" {
		_ = json.Unmarshal([]byte(existingVerifyJSON), &resultObj)
	}
	errMsg = strings.TrimSpace(errMsg)
	if errMsg == "" {
		errMsg = "workflow execution failed"
	}
	resultObj.Passed = false
	resultObj.ComplianceStatus = string(StatusFailed)
	resultObj.ComplianceReason = errMsg
	resultObj.FatalIssues = append(resultObj.FatalIssues, verify.Issue{
		Kind:     "workflow_execution_failed",
		Severity: "error",
		Message:  errMsg,
	})
	payload, err := json.Marshal(resultObj)
	if err != nil {
		return fmt.Errorf("marshal failed verify result: %w", err)
	}
	now := time.Now().UTC()
	return s.db.WithContext(persistCtx).Transaction(func(tx *gorm.DB) error {
		jobRes := tx.Model(&model.PaperWorkflowJob{}).
			Where("id = ? AND status NOT IN ?", jobID, []string{string(StatusVerifiedPass), string(StatusManualReview)}).
			Updates(map[string]any{
				"status":             string(StatusFailed),
				"stage":              StageFailed,
				"download_path":      "",
				"confirmed":          false,
				"verify_result_json": string(payload),
				"updated_at":         now,
			})
		if jobRes.Error != nil {
			return jobRes.Error
		}
		if jobRes.RowsAffected == 0 {
			var existing model.PaperWorkflowJob
			if checkErr := tx.Select("status").First(&existing, "id = ?", jobID).Error; checkErr != nil {
				return checkErr
			}
			// 任务已进入 verified_pass 或 manual_review 可交付终态，禁止迟到的失败回写覆盖产出与 paper 路径。
			return nil
		}
		if paperID != uuid.Nil {
			paperRes := tx.Model(&model.Paper{}).
				Where("id = ?", paperID).
				Updates(map[string]any{
					"status":              string(StatusFailed),
					"corrected_file_path": "",
					"latest_job_id":       jobID,
					"updated_at":          now,
				})
			if paperRes.Error != nil {
				return paperRes.Error
			}
		}
		return nil
	})
}
