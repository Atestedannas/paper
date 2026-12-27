package model

import (
	"time"

	"github.com/google/uuid"
)

// 账户次数流水变更类型常量。
const (
	QuotaChangePackagePurchase = "package_purchase"
	QuotaChangePromoRedeem     = "promo_redeem"
	QuotaChangeAdminAdjust     = "admin_adjust"
	QuotaChangeBatchReserve    = "batch_reserve"
	QuotaChangeBatchRefund     = "batch_refund"
	QuotaChangeSingleDownload  = "single_download"
)

// 批量任务状态常量。
const (
	BatchStatusQueued        = "queued"
	BatchStatusRunning       = "running"
	BatchStatusCompleted     = "completed"
	BatchStatusPartialFailed = "partial_failed"
	BatchStatusFailed        = "failed"

	BatchItemQueued       = "queued"
	BatchItemRunning      = "running"
	BatchItemCompleted    = "completed"
	BatchItemManualReview = "manual_review"
	BatchItemFailed       = "failed"
)

// QuotaPackage 是后台可配置的「次数包」套餐（购买后充入用户永久次数余额）。
type QuotaPackage struct {
	ID          uuid.UUID `gorm:"type:uuid;primary_key" json:"id"`
	Name        string    `gorm:"size:100;not null" json:"name"`
	QuotaCount  int       `gorm:"not null" json:"quota_count"`
	Price       float64   `gorm:"type:decimal(10,2);not null" json:"price"`
	Description string    `gorm:"size:500" json:"description"`
	IsActive    bool      `gorm:"not null;default:true;index" json:"is_active"`
	SortOrder   int       `gorm:"not null;default:0;index" json:"sort_order"`
	CreatedAt   time.Time `gorm:"default:CURRENT_TIMESTAMP" json:"created_at"`
	UpdatedAt   time.Time `gorm:"default:CURRENT_TIMESTAMP" json:"updated_at"`
}

// UserQuotaLedger 记录每一次账户次数余额的增减变动，便于对账与客诉核查。
type UserQuotaLedger struct {
	ID           uuid.UUID  `gorm:"type:uuid;primary_key" json:"id"`
	UserID       uuid.UUID  `gorm:"type:uuid;index;not null" json:"user_id"`
	Delta        int        `gorm:"not null" json:"delta"`
	BalanceAfter int        `gorm:"not null" json:"balance_after"`
	ChangeType   string     `gorm:"size:32;index;not null" json:"change_type"`
	RefType      string     `gorm:"size:32" json:"ref_type,omitempty"`
	RefID        *uuid.UUID `gorm:"type:uuid;index" json:"ref_id,omitempty"`
	Remark       string     `gorm:"size:255" json:"remark,omitempty"`
	OperatorID   *uuid.UUID `gorm:"type:uuid" json:"operator_id,omitempty"`
	CreatedAt    time.Time  `gorm:"default:CURRENT_TIMESTAMP;index" json:"created_at"`
}

// PaperBatchJob 描述一次多篇论文批量排版批次。
type PaperBatchJob struct {
	ID                 uuid.UUID        `gorm:"type:uuid;primary_key" json:"id"`
	UserID             uuid.UUID        `gorm:"type:uuid;index;not null" json:"user_id"`
	CompiledTemplateID uuid.UUID        `gorm:"type:uuid;index" json:"compiled_template_id"`
	TemplateID         string           `gorm:"size:128;not null" json:"template_id"`
	TemplateName       string           `gorm:"size:255" json:"template_name"`
	TotalCount         int              `gorm:"not null;default:0" json:"total_count"`
	CompletedCount     int              `gorm:"not null;default:0" json:"completed_count"`
	SuccessCount       int              `gorm:"not null;default:0" json:"success_count"`
	FailedCount        int              `gorm:"not null;default:0" json:"failed_count"`
	ReservedQuota      int              `gorm:"not null;default:0" json:"reserved_quota"`
	RefundedQuota      int              `gorm:"not null;default:0" json:"refunded_quota"`
	Status             string           `gorm:"size:32;index;not null;default:'queued'" json:"status"`
	ErrorMessage       string           `gorm:"type:text" json:"error_message,omitempty"`
	ExpiresAt          time.Time        `gorm:"index;not null" json:"expires_at"`
	CreatedAt          time.Time        `gorm:"default:CURRENT_TIMESTAMP;index" json:"created_at"`
	UpdatedAt          time.Time        `gorm:"default:CURRENT_TIMESTAMP" json:"updated_at"`
	Items              []PaperBatchItem `gorm:"foreignKey:BatchID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"items,omitempty"`
}

// PaperBatchItem 描述批次内的单篇论文子任务，复用 v2 PaperWorkflowJob 执行排版与预览。
type PaperBatchItem struct {
	ID               uuid.UUID `gorm:"type:uuid;primary_key" json:"id"`
	BatchID          uuid.UUID `gorm:"type:uuid;index;not null" json:"batch_id"`
	JobID            uuid.UUID `gorm:"type:uuid;index;not null" json:"job_id"`
	PaperID          uuid.UUID `gorm:"type:uuid;index;not null" json:"paper_id"`
	Sequence         int       `gorm:"not null;default:0" json:"sequence"`
	OriginalFilename string    `gorm:"size:255;not null" json:"original_filename"`
	Status           string    `gorm:"size:32;index;not null;default:'queued'" json:"status"`
	ErrorMessage     string    `gorm:"type:text" json:"error_message,omitempty"`
	QuotaRefunded    bool      `gorm:"not null;default:false" json:"quota_refunded"`
	CreatedAt        time.Time `gorm:"default:CURRENT_TIMESTAMP" json:"created_at"`
	UpdatedAt        time.Time `gorm:"default:CURRENT_TIMESTAMP" json:"updated_at"`
}
