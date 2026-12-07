package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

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

// MarkJobFailed 在工作流任务失败或发生 panic 时原子性持久化 failed 终态，
// 并同步更新关联 papers.status='failed'，避免前端无限轮询。
// 保留既有 verifyResult 中的 format_compliance 诊断绑定不被覆盖。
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
			Where("id = ?", jobID).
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
			return gorm.ErrRecordNotFound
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
