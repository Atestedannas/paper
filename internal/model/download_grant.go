package model

import (
	"time"

	"github.com/google/uuid"
)

// DownloadGrant 是「该 job 已被授权下载」的幂等凭证。
//
// 为什么需要它：下载要计费，但用户点下载后可能遇到断网、浏览器中断。
// 这里用 (job_id, user_id) 唯一索引配合 expires_at 有效期：
// 单次解锁后 30 分钟内防断网重复下载直接放行；超过有效期或文件被清理后需重新获取授权。
type DownloadGrant struct {
	ID      uuid.UUID `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	JobID   uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_download_grants_job_user;not null" json:"job_id"`
	UserID  uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_download_grants_job_user;not null" json:"user_id"`
	PaperID uuid.UUID `gorm:"type:uuid;index;not null" json:"paper_id"`

	// Source 记录授权来源：order | promo | free_quota | member | admin | free_service
	Source        string     `gorm:"size:32;not null" json:"source"`
	RefID         *uuid.UUID `gorm:"type:uuid" json:"ref_id,omitempty"`
	ExpiresAt     *time.Time `gorm:"index" json:"expires_at,omitempty"`
	DownloadCount int        `gorm:"default:0;not null" json:"download_count"`

	CreatedAt time.Time `gorm:"default:CURRENT_TIMESTAMP" json:"created_at"`
}

// DownloadGrantTTL 单次解锁的防断网重下有效期（30 分钟）。
const DownloadGrantTTL = 30 * time.Minute

// 授权来源常量。前端展示「本次为何免费」时直接用这些值。
const (
	DownloadSourceOrder        = "order"
	DownloadSourcePromo        = "promo"
	DownloadSourceFreeQuota    = "free_quota"
	DownloadSourceQuotaBalance = "quota_balance"
	DownloadSourceBatch        = "batch"
	DownloadSourceMember       = "member"
	DownloadSourceAdmin        = "admin"
	DownloadSourceFreeService  = "free_service"
)
