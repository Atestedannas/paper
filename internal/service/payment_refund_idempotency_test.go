package service

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openRefundTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	ddls := []string{
		`CREATE TABLE orders (
			id text PRIMARY KEY, user_id text, member_level_id text, quota_package_id text, order_no text UNIQUE,
			total_amount real, payment_method text, payment_status text, order_status text,
			service_type text, paper_id text, used_at datetime, expired_at datetime,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE payment_records (
			id text PRIMARY KEY, order_id text UNIQUE, transaction_id text UNIQUE,
			payment_amount real, payment_method text, payment_status text,
			refund_no text, refund_status text DEFAULT '',
			payment_time datetime, extra_data text, created_at datetime, updated_at datetime
		)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

func seedPaidOrderAndPayment(t *testing.T, db *gorm.DB) (model.Order, model.PaymentRecord) {
	t.Helper()
	now := time.Now()
	order := model.Order{
		ID:            uuid.New(),
		UserID:        uuid.New(),
		OrderNo:       "ORD_" + uuid.NewString()[:8],
		OrderStatus:   "completed",
		PaymentStatus: "paid",
		PaymentMethod: "wechat",
		TotalAmount:   9.9,
		ExpiredAt:     now.Add(30 * time.Minute),
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	payment := model.PaymentRecord{
		ID:            uuid.New(),
		OrderID:       order.ID,
		TransactionID: "TX_" + uuid.NewString()[:8],
		PaymentAmount: 9.9,
		PaymentMethod: "wechat",
		PaymentStatus: "success",
		PaymentTime:   now,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := db.Create(&payment).Error; err != nil {
		t.Fatalf("create payment: %v", err)
	}
	return order, payment
}

func TestRefundPaymentConcurrentRequestsOnlyInvokeGatewayOnce(t *testing.T) {
	db := openRefundTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	order, payment := seedPaidOrderAndPayment(t, db)
	var calls int32
	var seenRefundNo atomic.Value

	svc := &paymentService{
		refundExecutor: func(p *model.PaymentRecord, refundNo string, amount float64) error {
			atomic.AddInt32(&calls, 1)
			seenRefundNo.Store(refundNo)
			time.Sleep(50 * time.Millisecond)
			return nil
		},
	}

	const workers = 6
	start := make(chan struct{})
	var wg sync.WaitGroup
	var succeeded int32
	var inProgress int32

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := svc.RefundPayment(payment.ID, payment.PaymentAmount)
			switch {
			case err == nil:
				atomic.AddInt32(&succeeded, 1)
			case errors.Is(err, ErrRefundInProgress):
				atomic.AddInt32(&inProgress, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected gateway refund called exactly once, got %d", got)
	}
	if got := atomic.LoadInt32(&succeeded); got != 1 {
		t.Fatalf("expected exactly 1 succeeded refund, got %d", got)
	}
	if got := atomic.LoadInt32(&inProgress); got == 0 {
		t.Fatalf("expected concurrent callers to receive ErrRefundInProgress or non-success rejection")
	}

	wantNo := stableRefundNo(payment.ID)
	if got, _ := seenRefundNo.Load().(string); got != wantNo {
		t.Fatalf("expected refundNo %q, got %q", wantNo, got)
	}

	var refreshedPayment model.PaymentRecord
	if err := db.First(&refreshedPayment, "id = ?", payment.ID).Error; err != nil {
		t.Fatalf("reload payment: %v", err)
	}
	if refreshedPayment.PaymentStatus != "refunded" || refreshedPayment.RefundStatus != "succeeded" || refreshedPayment.RefundNo != wantNo {
		t.Fatalf("unexpected payment state: status=%q refund_status=%q refund_no=%q",
			refreshedPayment.PaymentStatus, refreshedPayment.RefundStatus, refreshedPayment.RefundNo)
	}

	var refreshedOrder model.Order
	if err := db.First(&refreshedOrder, "id = ?", order.ID).Error; err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if refreshedOrder.OrderStatus != "refunded" || refreshedOrder.PaymentStatus != "refunded" {
		t.Fatalf("unexpected order state: order_status=%q payment_status=%q",
			refreshedOrder.OrderStatus, refreshedOrder.PaymentStatus)
	}
}

func TestRefundPaymentRetryReusesStableRefundNo(t *testing.T) {
	db := openRefundTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	_, payment := seedPaidOrderAndPayment(t, db)
	var nos []string
	attempt := 0

	svc := &paymentService{
		refundExecutor: func(p *model.PaymentRecord, refundNo string, amount float64) error {
			attempt++
			nos = append(nos, refundNo)
			if attempt == 1 {
				return errors.New("temporary gateway timeout")
			}
			return nil
		},
	}

	// 第一次失败后必须保留 refund_no 并置 refund_status=failed
	if err := svc.RefundPayment(payment.ID, payment.PaymentAmount); err == nil {
		t.Fatalf("expected first attempt to fail")
	}
	var afterFail model.PaymentRecord
	if err := db.First(&afterFail, "id = ?", payment.ID).Error; err != nil {
		t.Fatalf("reload payment after failure: %v", err)
	}
	wantNo := stableRefundNo(payment.ID)
	if afterFail.PaymentStatus != "success" || afterFail.RefundStatus != "failed" || afterFail.RefundNo != wantNo {
		t.Fatalf("unexpected state after failure: status=%q refund_status=%q refund_no=%q",
			afterFail.PaymentStatus, afterFail.RefundStatus, afterFail.RefundNo)
	}

	// 第二次重试必须复用完全相同的 refund_no 并成功
	if err := svc.RefundPayment(payment.ID, payment.PaymentAmount); err != nil {
		t.Fatalf("expected retry to succeed, got: %v", err)
	}
	if len(nos) != 2 || nos[0] != wantNo || nos[1] != wantNo {
		t.Fatalf("expected both attempts to use %q, got %v", wantNo, nos)
	}

	// 成功后再次退款必须被拒且不再触发渠道调用
	if err := svc.RefundPayment(payment.ID, payment.PaymentAmount); err == nil {
		t.Fatalf("expected refund on already refunded payment to fail")
	}
	if attempt != 2 {
		t.Fatalf("expected no extra gateway call after refund succeeded, attempts=%d", attempt)
	}
}

func TestRefundPaymentGatewaySucceededAllowsSafeLocalFinalizeReplay(t *testing.T) {
	db := openRefundTestDB(t)
	if err := db.Exec(`CREATE TABLE download_grants (id text PRIMARY KEY, job_id text, user_id text, paper_id text, source text, ref_id text, expires_at datetime, download_count integer DEFAULT 0, created_at datetime, UNIQUE(job_id, user_id))`).Error; err != nil {
		t.Fatalf("create download_grants: %v", err)
	}
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	order, payment := seedPaidOrderAndPayment(t, db)
	now := time.Now()
	exp := now.Add(30 * time.Minute)
	if err := db.Create(&model.DownloadGrant{
		ID:        uuid.New(),
		JobID:     uuid.New(),
		UserID:    order.UserID,
		PaperID:   uuid.New(),
		Source:    model.DownloadSourceOrder,
		RefID:     &order.ID,
		ExpiresAt: &exp,
		CreatedAt: now,
	}).Error; err != nil {
		t.Fatalf("seed download grant: %v", err)
	}

	gatewayCalls := 0
	failFinalize := true
	svc := &paymentService{
		refundExecutor: func(p *model.PaymentRecord, refundNo string, amount float64) error {
			gatewayCalls++
			return nil
		},
		finalizeRefundHook: func(tx *gorm.DB) error {
			if failFinalize {
				return errors.New("simulated finalize db error")
			}
			return nil
		},
	}

	// 第一次：渠道退款成功但本地回写持续失败，状态必须落到 gateway_succeeded 而非永久卡死 processing
	if err := svc.RefundPayment(payment.ID, payment.PaymentAmount); err == nil {
		t.Fatalf("expected error when local finalize fails")
	}
	var afterFirst model.PaymentRecord
	if err := db.First(&afterFirst, "id = ?", payment.ID).Error; err != nil {
		t.Fatalf("reload payment: %v", err)
	}
	if afterFirst.RefundStatus != "gateway_succeeded" || afterFirst.PaymentStatus != "success" {
		t.Fatalf("unexpected state after finalize failure: payment_status=%q refund_status=%q",
			afterFirst.PaymentStatus, afterFirst.RefundStatus)
	}

	// 第二次：恢复 DB 后重试，必须跳过支付渠道（调用次数仍为 1）并完成终态回写与授权回收
	failFinalize = false
	if err := svc.RefundPayment(payment.ID, payment.PaymentAmount); err != nil {
		t.Fatalf("expected replay finalize to succeed, got: %v", err)
	}
	if gatewayCalls != 1 {
		t.Fatalf("expected gateway called strictly once across replay, got %d", gatewayCalls)
	}
	var finalPayment model.PaymentRecord
	if err := db.First(&finalPayment, "id = ?", payment.ID).Error; err != nil {
		t.Fatalf("reload final payment: %v", err)
	}
	var finalOrder model.Order
	if err := db.First(&finalOrder, "id = ?", order.ID).Error; err != nil {
		t.Fatalf("reload final order: %v", err)
	}
	var grantCount int64
	db.Model(&model.DownloadGrant{}).Where("ref_id = ?", order.ID).Count(&grantCount)
	if finalPayment.PaymentStatus != "refunded" || finalPayment.RefundStatus != "succeeded" ||
		finalOrder.OrderStatus != "refunded" || finalOrder.PaymentStatus != "refunded" || grantCount != 0 {
		t.Fatalf("unexpected final state: payment=%s/%s order=%s/%s grants=%d",
			finalPayment.PaymentStatus, finalPayment.RefundStatus,
			finalOrder.OrderStatus, finalOrder.PaymentStatus, grantCount)
	}
}
