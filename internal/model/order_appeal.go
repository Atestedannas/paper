package model

import (
	"time"

	"github.com/google/uuid"
)

// OrderAppeal 异常订单申诉模型（用于支付成功但下载失败、未到账、文件过期等场景闭环）。
type OrderAppeal struct {
	ID              uuid.UUID  `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	OrderID         uuid.UUID  `gorm:"type:uuid;index;not null" json:"order_id"`
	OrderNo         string     `gorm:"size:50;index;not null" json:"order_no"`
	UserID          uuid.UUID  `gorm:"type:uuid;index;not null" json:"user_id"`
	JobID           *uuid.UUID `gorm:"type:uuid;index" json:"job_id,omitempty"`
	PaperID         *uuid.UUID `gorm:"type:uuid;index" json:"paper_id,omitempty"`
	ReasonType      string     `gorm:"size:40;not null;default:'paid_download_failed'" json:"reason_type"` // paid_download_failed, paid_not_credited, file_expired, other
	Description     string     `gorm:"type:text;not null" json:"description"`
	ContactInfo     string     `gorm:"size:120" json:"contact_info"`
	Status          string     `gorm:"size:20;index;not null;default:'pending'" json:"status"` // pending, processing, resolved, rejected
	AdminReply      string     `gorm:"type:text" json:"admin_reply"`
	HandledBy       *uuid.UUID `gorm:"type:uuid" json:"handled_by,omitempty"`
	HandledAt       *time.Time `json:"handled_at,omitempty"`
	ReissuedGrantAt *time.Time `json:"reissued_grant_at,omitempty"`
	CreatedAt       time.Time  `gorm:"default:CURRENT_TIMESTAMP" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"default:CURRENT_TIMESTAMP" json:"updated_at"`

	User  User  `gorm:"foreignKey:UserID" json:"user,omitempty"`
	Order Order `gorm:"foreignKey:OrderID" json:"order,omitempty"`
}

func (OrderAppeal) TableName() string {
	return "order_appeals"
}
