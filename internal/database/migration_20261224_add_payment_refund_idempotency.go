package database

import (
	"log"

	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

// Migration20261224AddPaymentRefundIdempotency 为 payment_records 增加退款幂等单号与退款状态列，
// 用于阻止并发/重复退款并支持失败后复用同一退款单号安全重试。
// 使用 GORM Migrator 以兼容 PostgreSQL 与 SQLite；AutoMigrate 也会补齐同样的列。
type Migration20261224AddPaymentRefundIdempotency struct{}

func (m *Migration20261224AddPaymentRefundIdempotency) Name() string {
	return "20261224_add_payment_refund_idempotency"
}

func (m *Migration20261224AddPaymentRefundIdempotency) Up(tx *gorm.DB) error {
	log.Println("Adding refund_no and refund_status columns to payment_records")

	if !tx.Migrator().HasTable(&model.PaymentRecord{}) {
		return nil
	}
	if !tx.Migrator().HasColumn(&model.PaymentRecord{}, "RefundNo") {
		if err := tx.Migrator().AddColumn(&model.PaymentRecord{}, "RefundNo"); err != nil {
			return err
		}
	}
	if !tx.Migrator().HasColumn(&model.PaymentRecord{}, "RefundStatus") {
		if err := tx.Migrator().AddColumn(&model.PaymentRecord{}, "RefundStatus"); err != nil {
			return err
		}
	}

	return nil
}

// Down 为非破坏式回滚，不删除退款幂等列，避免影响在途或历史退款对账。
func (m *Migration20261224AddPaymentRefundIdempotency) Down(tx *gorm.DB) error {
	return nil
}
