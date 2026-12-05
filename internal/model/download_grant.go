package model

import (
	"time"

	"github.com/google/uuid"
)

// DownloadGrant 是「该 job 已被授权下载」的幂等凭证。
//
// 为什么需要它：下载要计费，但用户可能点很多次、刷新页面、重试网络。
// 没有这张表就只能二选一——要么每次都扣（用户被重复收费），
// 要么完全不校验（商业模型失效）。这里用 (job_id, user_id) 唯一索引
// 保证「同一个 job 只扣一次」，重复请求直接命中已有授权放行。
type DownloadGrant struct {
	ID      uuid.UUID `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	JobID   uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_download_grants_job_user;not null" json:"job_id"`
	UserID  uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_download_grants_job_user;not null" json:"user_id"`
	PaperID uuid.UUID `gorm:"type:uuid;index;not null" json:"paper_id"`

	// Source 记录授权来源：order | promo | free_quota | member | admin | free_service
	Source string     `gorm:"size:32;not null" json:"source"`
	RefID  *uuid.UUID `gorm:"type:uuid" json:"ref_id,omitempty"`

	CreatedAt time.Time `gorm:"default:CURRENT_TIMESTAMP" json:"created_at"`
}

// 授权来源常量。前端展示「本次为何免费」时直接用这些值。
const (
	DownloadSourceOrder       = "order"
	DownloadSourcePromo       = "promo"
	DownloadSourceFreeQuota   = "free_quota"
	DownloadSourceMember      = "member"
	DownloadSourceAdmin       = "admin"
	DownloadSourceFreeService = "free_service"
)
