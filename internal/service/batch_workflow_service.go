package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// BatchRetentionDuration 批量成品文件保留时间（24 小时）。
	BatchRetentionDuration = 24 * time.Hour
)

type BatchUploadedFile struct {
	FileName string
	FilePath string
	FileSize int64
}

type BatchItemView struct {
	ID               uuid.UUID `json:"id"`
	BatchID          uuid.UUID `json:"batch_id"`
	JobID            uuid.UUID `json:"job_id"`
	PaperID          uuid.UUID `json:"paper_id"`
	Sequence         int       `json:"sequence"`
	OriginalFilename string    `json:"original_filename"`
	Status           string    `json:"status"`
	Stage            string    `json:"stage,omitempty"`
	ErrorMessage     string    `json:"error_message,omitempty"`
	QuotaRefunded    bool      `json:"quota_refunded"`
	AutoFixedCount   int       `json:"auto_fixed_count"`
	NeedsReview      bool      `json:"needs_review"`
	DownloadPath     string    `json:"-"`
	FileExpired      bool      `json:"file_expired"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type BatchJobDetailView struct {
	ID                 uuid.UUID       `json:"id"`
	UserID             uuid.UUID       `json:"user_id"`
	CompiledTemplateID uuid.UUID       `json:"compiled_template_id"`
	TemplateID         string          `json:"template_id"`
	TemplateName       string          `json:"template_name"`
	TotalCount         int             `json:"total_count"`
	CompletedCount     int             `json:"completed_count"`
	SuccessCount       int             `json:"success_count"`
	FailedCount        int             `json:"failed_count"`
	ReservedQuota      int             `json:"reserved_quota"`
	RefundedQuota      int             `json:"refunded_quota"`
	Status             string          `json:"status"`
	ErrorMessage       string          `json:"error_message,omitempty"`
	ExpiresAt          time.Time       `json:"expires_at"`
	Expired            bool            `json:"expired"`
	PaperQuota         int             `json:"paper_quota"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
	Items              []BatchItemView `json:"items"`
}

// BatchWorkflowService 管理批量论文排版批次：原子预扣、独立单路异步队列、失败自动退次与 24h 下载授权。
type BatchWorkflowService struct {
	db          *gorm.DB
	workflowSvc PaperWorkflowService
	quotaSvc    *QuotaService
	queue       chan uuid.UUID
	startOnce   sync.Once
}

func NewBatchWorkflowService(db *gorm.DB, workflowSvc PaperWorkflowService) *BatchWorkflowService {
	if db == nil {
		db = database.DB
	}
	return &BatchWorkflowService{
		db:          db,
		workflowSvc: workflowSvc,
		quotaSvc:    NewQuotaService(db),
		queue:       make(chan uuid.UUID, 256),
	}
}

func (s *BatchWorkflowService) StartWorker(ctx context.Context) {
	if s == nil || s.db == nil || s.workflowSvc == nil {
		return
	}
	s.startOnce.Do(func() {
		go s.workerLoop(ctx)
		go s.recoverPendingBatches(ctx)
	})
}

func (s *BatchWorkflowService) recoverPendingBatches(ctx context.Context) {
	var pending []model.PaperBatchJob
	if err := s.db.WithContext(ctx).
		Select("id").
		Where("status IN (?, ?)", model.BatchStatusQueued, model.BatchStatusRunning).
		Order("created_at ASC").
		Find(&pending).Error; err != nil {
		log.Printf("[BATCH_WORKER] recover query failed: %v", err)
		return
	}
	for _, b := range pending {
		s.enqueue(b.ID)
	}
	if len(pending) > 0 {
		log.Printf("[BATCH_WORKER] recovered %d pending batch jobs", len(pending))
	}
}

func (s *BatchWorkflowService) enqueue(batchID uuid.UUID) {
	select {
	case s.queue <- batchID:
	default:
		// 队列已满时异步重试投递，避免阻塞 HTTP 创建请求
		go func() {
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			<-timer.C
			select {
			case s.queue <- batchID:
			default:
				log.Printf("[BATCH_WORKER] queue still full, batch=%s will be recovered on next sweep", batchID)
			}
		}()
	}
}

func (s *BatchWorkflowService) workerLoop(ctx context.Context) {
	log.Printf("[BATCH_WORKER] single-lane batch worker started")
	for {
		select {
		case <-ctx.Done():
			log.Printf("[BATCH_WORKER] stopping")
			return
		case batchID := <-s.queue:
			s.ProcessBatch(ctx, batchID)
		}
	}
}

func (s *BatchWorkflowService) CreateBatch(ctx context.Context, userID uuid.UUID, formatTemplateID uuid.UUID, rawTemplateID, templateName string, files []BatchUploadedFile) (*BatchJobDetailView, error) {
	if s.db == nil || s.workflowSvc == nil {
		return nil, errors.New("批量服务未初始化")
	}
	if userID == uuid.Nil {
		return nil, errors.New("用户未登录")
	}
	if len(files) == 0 {
		return nil, errors.New("请至少上传 1 篇 .docx 论文")
	}
	maxFiles := s.quotaSvc.GetBatchMaxFiles(ctx)
	if len(files) > maxFiles {
		return nil, fmt.Errorf("单批最多允许上传 %d 篇论文，当前已选择 %d 篇", maxFiles, len(files))
	}

	batchID := uuid.New()
	now := time.Now()
	expiresAt := now.Add(BatchRetentionDuration)
	total := len(files)

	// 先原子预扣额度，确保高并发下不会超额提交白跑服务器算力
	if _, err := s.quotaSvc.ReserveQuota(
		ctx, userID, total, "batch_job", &batchID,
		fmt.Sprintf("创建批量排版批次（%d 篇）", total),
	); err != nil {
		return nil, err
	}

	// 回滚预扣的兜底函数（仅在建任务阶段失败时调用）
	refundAll := func(reason string) {
		if _, refErr := s.quotaSvc.RefundQuota(ctx, userID, total, "batch_job", &batchID, reason); refErr != nil {
			log.Printf("[BATCH_CREATE] refund all failed batch=%s user=%s err=%v", batchID, userID, refErr)
		}
	}

	createdItems := make([]model.PaperBatchItem, 0, total)
	var compiledTemplateID uuid.UUID
	for i, f := range files {
		jobView, err := s.workflowSvc.CreatePaperJob(ctx, CreatePaperJobInput{
			UserID:           userID,
			FormatTemplateID: formatTemplateID,
			Title:            strings.TrimSuffix(filepath.Base(f.FileName), filepath.Ext(f.FileName)),
			FilePath:         f.FilePath,
			FileName:         filepath.Base(f.FileName),
			FileSize:         f.FileSize,
			FileType:         "docx",
		})
		if err != nil {
			refundAll(fmt.Sprintf("创建批量任务失败自动退回（%d 篇）", total))
			return nil, fmt.Errorf("创建第 %d 篇论文任务失败（%s）: %w", i+1, filepath.Base(f.FileName), err)
		}
		if compiledTemplateID == uuid.Nil {
			compiledTemplateID = jobView.CompiledTemplateID
		}
		createdItems = append(createdItems, model.PaperBatchItem{
			ID:               uuid.New(),
			BatchID:          batchID,
			JobID:            jobView.ID,
			PaperID:          jobView.PaperID,
			Sequence:         i + 1,
			OriginalFilename: filepath.Base(f.FileName),
			Status:           model.BatchItemQueued,
			CreatedAt:        now,
			UpdatedAt:        now,
		})
	}

	batch := model.PaperBatchJob{
		ID:                 batchID,
		UserID:             userID,
		CompiledTemplateID: compiledTemplateID,
		TemplateID:         strings.TrimSpace(rawTemplateID),
		TemplateName:       strings.TrimSpace(templateName),
		TotalCount:         total,
		ReservedQuota:      total,
		Status:             model.BatchStatusQueued,
		ExpiresAt:          expiresAt,
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&batch).Error; err != nil {
			return err
		}
		for i := range createdItems {
			if err := tx.Create(&createdItems[i]).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		refundAll(fmt.Sprintf("保存批量批次失败自动退回（%d 篇）", total))
		return nil, err
	}

	s.enqueue(batchID)
	return s.GetBatchDetail(ctx, userID, batchID)
}

// ProcessBatch 串行执行批次内的全部待处理子任务（单测也可直接同步调用）。
func (s *BatchWorkflowService) ProcessBatch(ctx context.Context, batchID uuid.UUID) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[BATCH_WORKER] panic recovered batch=%s panic=%v\n%s", batchID, r, debug.Stack())
		}
	}()

	var batch model.PaperBatchJob
	if err := s.db.WithContext(ctx).First(&batch, "id = ?", batchID).Error; err != nil {
		log.Printf("[BATCH_WORKER] load batch=%s failed: %v", batchID, err)
		return
	}
	if batch.Status == model.BatchStatusCompleted || batch.Status == model.BatchStatusPartialFailed || batch.Status == model.BatchStatusFailed {
		return
	}

	_ = s.db.WithContext(ctx).Model(&model.PaperBatchJob{}).
		Where("id = ?", batchID).
		Updates(map[string]interface{}{"status": model.BatchStatusRunning, "updated_at": time.Now()}).Error

	var items []model.PaperBatchItem
	if err := s.db.WithContext(ctx).
		Where("batch_id = ?", batchID).
		Order("sequence ASC").
		Find(&items).Error; err != nil {
		log.Printf("[BATCH_WORKER] load items batch=%s failed: %v", batchID, err)
		return
	}

	for i := range items {
		if ctx.Err() != nil {
			return
		}
		item := items[i]
		if item.Status == model.BatchItemCompleted || item.Status == model.BatchItemManualReview || item.Status == model.BatchItemFailed {
			continue
		}

		_ = s.db.WithContext(ctx).Model(&model.PaperBatchItem{}).
			Where("id = ?", item.ID).
			Updates(map[string]interface{}{"status": model.BatchItemRunning, "updated_at": time.Now()}).Error

		jobView, runErr := s.workflowSvc.RunJob(ctx, item.JobID.String(), batch.UserID)
		if runErr != nil || jobView == nil || !WorkflowJobHasDeliverableArtifact(jobView.Status, jobView.Stage, jobView.DownloadPath) {
			errMsg := "排版处理失败，已自动退回 1 次余额"
			if runErr != nil && strings.TrimSpace(runErr.Error()) != "" {
				errMsg = runErr.Error()
			} else if jobView != nil && strings.TrimSpace(jobView.Status) != "" {
				errMsg = fmt.Sprintf("未生成可交付修正稿（状态：%s）", jobView.Status)
			}
			s.markItemFailedAndRefund(ctx, batch, item, errMsg)
			continue
		}

		// 批量模式免逐篇确认：自动标记已确认并签发 24 小时有效的 batch 下载授权
		_, _ = s.workflowSvc.ConfirmJob(item.JobID.String(), batch.UserID, true)
		s.grantBatchDownloadAccess(ctx, batch, item)

		itemStatus := model.BatchItemCompleted
		if strings.EqualFold(jobView.Status, "manual_review") || strings.EqualFold(jobView.Stage, "manual_review") {
			itemStatus = model.BatchItemManualReview
		}
		_ = s.db.WithContext(ctx).Model(&model.PaperBatchItem{}).
			Where("id = ?", item.ID).
			Updates(map[string]interface{}{
				"status":        itemStatus,
				"error_message": "",
				"updated_at":    time.Now(),
			}).Error
	}

	s.finalizeBatchCounters(ctx, batchID)
}

func (s *BatchWorkflowService) markItemFailedAndRefund(ctx context.Context, batch model.PaperBatchJob, item model.PaperBatchItem, errMsg string) {
	refunded := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked model.PaperBatchItem
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, "id = ?", item.ID).Error; err != nil {
			return err
		}
		updates := map[string]interface{}{
			"status":        model.BatchItemFailed,
			"error_message": truncateBatchError(strings.TrimSpace(errMsg), 500),
			"updated_at":    time.Now(),
		}
		if !locked.QuotaRefunded {
			updates["quota_refunded"] = true
			refunded = true
		}
		if err := tx.Model(&locked).Updates(updates).Error; err != nil {
			return err
		}
		if refunded {
			bid := batch.ID
			if _, err := adjustQuotaInTx(
				ctx, tx, batch.UserID, 1,
				model.QuotaChangeBatchRefund, "batch_item", &bid,
				fmt.Sprintf("批量子任务失败退回：%s", item.OriginalFilename),
				nil,
			); err != nil {
				return err
			}
			return tx.Model(&model.PaperBatchJob{}).
				Where("id = ?", batch.ID).
				UpdateColumn("refunded_quota", gorm.Expr("refunded_quota + 1")).Error
		}
		return nil
	})
	if err != nil {
		log.Printf("[BATCH_WORKER] fail+refund item=%s failed: %v", item.ID, err)
	}
}

func (s *BatchWorkflowService) grantBatchDownloadAccess(ctx context.Context, batch model.PaperBatchJob, item model.PaperBatchItem) {
	if !s.db.Migrator().HasTable(&model.DownloadGrant{}) {
		return
	}
	bid := batch.ID
	exp := batch.ExpiresAt
	now := time.Now()
	var existing model.DownloadGrant
	if err := s.db.WithContext(ctx).Where("job_id = ? AND user_id = ?", item.JobID, batch.UserID).First(&existing).Error; err == nil {
		_ = s.db.WithContext(ctx).Model(&existing).Updates(map[string]interface{}{
			"source":     model.DownloadSourceBatch,
			"ref_id":     &bid,
			"expires_at": &exp,
		}).Error
		return
	}
	_ = s.db.WithContext(ctx).Create(&model.DownloadGrant{
		ID:        uuid.New(),
		JobID:     item.JobID,
		UserID:    batch.UserID,
		PaperID:   item.PaperID,
		Source:    model.DownloadSourceBatch,
		RefID:     &bid,
		ExpiresAt: &exp,
		CreatedAt: now,
	}).Error
}

func (s *BatchWorkflowService) finalizeBatchCounters(ctx context.Context, batchID uuid.UUID) {
	var items []model.PaperBatchItem
	if err := s.db.WithContext(ctx).Where("batch_id = ?", batchID).Find(&items).Error; err != nil {
		return
	}
	successCount := 0
	failedCount := 0
	for _, it := range items {
		switch it.Status {
		case model.BatchItemCompleted, model.BatchItemManualReview:
			successCount++
		case model.BatchItemFailed:
			failedCount++
		}
	}
	completed := successCount + failedCount
	status := model.BatchStatusRunning
	if completed >= len(items) && len(items) > 0 {
		switch {
		case successCount == len(items):
			status = model.BatchStatusCompleted
		case successCount == 0:
			status = model.BatchStatusFailed
		default:
			status = model.BatchStatusPartialFailed
		}
	}
	_ = s.db.WithContext(ctx).Model(&model.PaperBatchJob{}).
		Where("id = ?", batchID).
		Updates(map[string]interface{}{
			"completed_count": completed,
			"success_count":   successCount,
			"failed_count":    failedCount,
			"status":          status,
			"updated_at":      time.Now(),
		}).Error
}

func (s *BatchWorkflowService) ListBatches(ctx context.Context, userID uuid.UUID, page, pageSize int) ([]BatchJobDetailView, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 50 {
		pageSize = 10
	}
	db := s.db.WithContext(ctx).Model(&model.PaperBatchJob{}).Where("user_id = ?", userID)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var batches []model.PaperBatchJob
	if err := db.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&batches).Error; err != nil {
		return nil, 0, err
	}
	now := time.Now()
	views := make([]BatchJobDetailView, 0, len(batches))
	for _, b := range batches {
		views = append(views, BatchJobDetailView{
			ID:                 b.ID,
			UserID:             b.UserID,
			CompiledTemplateID: b.CompiledTemplateID,
			TemplateID:         b.TemplateID,
			TemplateName:       b.TemplateName,
			TotalCount:         b.TotalCount,
			CompletedCount:     b.CompletedCount,
			SuccessCount:       b.SuccessCount,
			FailedCount:        b.FailedCount,
			ReservedQuota:      b.ReservedQuota,
			RefundedQuota:      b.RefundedQuota,
			Status:             b.Status,
			ErrorMessage:       b.ErrorMessage,
			ExpiresAt:          b.ExpiresAt,
			Expired:            !b.ExpiresAt.After(now),
			CreatedAt:          b.CreatedAt,
			UpdatedAt:          b.UpdatedAt,
		})
	}
	return views, total, nil
}

func (s *BatchWorkflowService) GetBatchDetail(ctx context.Context, userID, batchID uuid.UUID) (*BatchJobDetailView, error) {
	var batch model.PaperBatchJob
	if err := s.db.WithContext(ctx).Where("id = ? AND user_id = ?", batchID, userID).First(&batch).Error; err != nil {
		return nil, err
	}
	var items []model.PaperBatchItem
	if err := s.db.WithContext(ctx).Where("batch_id = ?", batch.ID).Order("sequence ASC").Find(&items).Error; err != nil {
		return nil, err
	}

	jobIDs := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		jobIDs = append(jobIDs, it.JobID)
	}
	jobMap := map[uuid.UUID]model.PaperWorkflowJob{}
	if len(jobIDs) > 0 {
		var jobs []model.PaperWorkflowJob
		if err := s.db.WithContext(ctx).
			Select("id", "status", "stage", "download_path", "result_summary_json").
			Where("id IN ?", jobIDs).
			Find(&jobs).Error; err == nil {
			for _, j := range jobs {
				jobMap[j.ID] = j
			}
		}
	}

	now := time.Now()
	batchExpired := !batch.ExpiresAt.After(now)
	itemViews := make([]BatchItemView, 0, len(items))
	liveSuccess, liveFailed, liveCompleted := 0, 0, 0
	for _, it := range items {
		job := jobMap[it.JobID]
		autoFixed := parseAutoFixedCountFromSummary(job.ResultSummaryJSON)
		fileExpired := batchExpired
		if !fileExpired && (it.Status == model.BatchItemCompleted || it.Status == model.BatchItemManualReview) {
			if strings.TrimSpace(job.DownloadPath) == "" {
				fileExpired = true
			} else if _, err := os.Stat(job.DownloadPath); err != nil {
				fileExpired = true
			}
		}
		switch it.Status {
		case model.BatchItemCompleted, model.BatchItemManualReview:
			liveSuccess++
			liveCompleted++
		case model.BatchItemFailed:
			liveFailed++
			liveCompleted++
		}
		itemViews = append(itemViews, BatchItemView{
			ID:               it.ID,
			BatchID:          it.BatchID,
			JobID:            it.JobID,
			PaperID:          it.PaperID,
			Sequence:         it.Sequence,
			OriginalFilename: it.OriginalFilename,
			Status:           it.Status,
			Stage:            job.Stage,
			ErrorMessage:     it.ErrorMessage,
			QuotaRefunded:    it.QuotaRefunded,
			AutoFixedCount:   autoFixed,
			NeedsReview:      it.Status == model.BatchItemManualReview,
			DownloadPath:     job.DownloadPath,
			FileExpired:      fileExpired,
			CreatedAt:        it.CreatedAt,
			UpdatedAt:        it.UpdatedAt,
		})
	}

	paperQuota, _ := s.quotaSvc.GetUserQuota(ctx, userID)
	return &BatchJobDetailView{
		ID:                 batch.ID,
		UserID:             batch.UserID,
		CompiledTemplateID: batch.CompiledTemplateID,
		TemplateID:         batch.TemplateID,
		TemplateName:       batch.TemplateName,
		TotalCount:         batch.TotalCount,
		CompletedCount:     liveCompleted,
		SuccessCount:       liveSuccess,
		FailedCount:        liveFailed,
		ReservedQuota:      batch.ReservedQuota,
		RefundedQuota:      batch.RefundedQuota,
		Status:             batch.Status,
		ErrorMessage:       batch.ErrorMessage,
		ExpiresAt:          batch.ExpiresAt,
		Expired:            batchExpired,
		PaperQuota:         paperQuota,
		CreatedAt:          batch.CreatedAt,
		UpdatedAt:          batch.UpdatedAt,
		Items:              itemViews,
	}, nil
}

func parseAutoFixedCountFromSummary(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return 0
	}
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return 0
	}
	for _, key := range []string{"auto_fixed", "changed_count", "modified_count", "total_changes"} {
		if v, ok := obj[key].(float64); ok && v > 0 {
			return int(v)
		}
	}
	return 0
}

func truncateBatchError(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}
