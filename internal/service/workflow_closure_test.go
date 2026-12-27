package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

func openWorkflowClosureTestDB(t *testing.T) *gorm.DB {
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
		`CREATE TABLE system_settings (id integer PRIMARY KEY AUTOINCREMENT, key text UNIQUE, value text, description text, is_secret integer DEFAULT 0, created_at datetime, updated_at datetime)`,
		`CREATE TABLE payment_settings (id text PRIMARY KEY, provider text UNIQUE NOT NULL, version integer DEFAULT 1, enabled integer DEFAULT 0, settings text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE users (id text PRIMARY KEY, username text, email text, password_hash text, full_name text, avatar text, status text, role text, token_version integer DEFAULT 0, free_checks integer DEFAULT 0, paper_quota integer DEFAULT 0, is_free_user integer DEFAULT 0, wechat_open_id text, alipay_open_id text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE user_roles (id text PRIMARY KEY, user_id text, role_id text, created_at datetime)`,
		`CREATE TABLE roles (id text PRIMARY KEY, code text, name text)`,
		`CREATE TABLE members (id text PRIMARY KEY, user_id text, member_level_id text, start_date datetime, end_date datetime, status text, total_checks integer DEFAULT 0, created_at datetime, updated_at datetime)`,
		`CREATE TABLE member_levels (id text PRIMARY KEY, level_name text, features text, max_checks integer DEFAULT 0)`,
		`CREATE TABLE papers (id text PRIMARY KEY, user_id text, title text, description text, file_path text, file_name text, file_size integer, file_type text, selected_template_id text, corrected_file_path text, latest_job_id text, parsed_info text, auto_detected_templates text, status text, deleted_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE paper_workflow_jobs (id text PRIMARY KEY, paper_id text, user_id text, compiled_template_id text, status text, stage text, download_path text, verify_result_json text, result_summary_json text, confirmed integer DEFAULT 0, error_message text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE orders (id text PRIMARY KEY, user_id text, member_level_id text, quota_package_id text, order_no text UNIQUE, total_amount real, payment_method text, payment_status text, order_status text, service_type text, paper_id text, used_at datetime, expired_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE payment_records (id text PRIMARY KEY, order_id text UNIQUE, transaction_id text UNIQUE, payment_amount real, payment_method text, payment_status text, refund_no text, refund_status text DEFAULT '', payment_time datetime, extra_data text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE download_grants (id text PRIMARY KEY, job_id text, user_id text, paper_id text, source text, ref_id text, expires_at datetime, download_count integer DEFAULT 0, created_at datetime, UNIQUE(job_id, user_id))`,
		`CREATE TABLE order_appeals (id text PRIMARY KEY, order_id text, order_no text, user_id text, job_id text, paper_id text, reason_type text, description text, contact_info text, status text, admin_reply text, handled_by text, handled_at datetime, reissued_grant_at datetime, created_at datetime, updated_at datetime)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

func TestDownloadStatusKeepsPaidUnconsumedOrderUnlockedAfter30Min(t *testing.T) {
	db := openWorkflowClosureTestDB(t)
	userID := uuid.New()
	paperID := uuid.New()
	jobID := uuid.New()
	orderID := uuid.New()
	past := time.Now().Add(-2 * time.Hour)

	if err := db.Create(&model.User{ID: userID, Username: "u1", Email: "u1@example.com", Status: "active", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SystemSetting{Key: SettingPaymentConfig, Value: `{"is_check_free":false,"paper_download":9.9}`}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SystemSetting{Key: SettingFreeDownloadLimit, Value: "0"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.PaperWorkflowJob{ID: jobID, PaperID: paperID, UserID: userID, Status: "verified_pass", Stage: "verified", DownloadPath: "a.docx", Confirmed: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.DownloadGrant{
		ID:            uuid.New(),
		JobID:         jobID,
		UserID:        userID,
		PaperID:       paperID,
		Source:        model.DownloadSourceOrder,
		RefID:         &orderID,
		ExpiresAt:     &past,
		DownloadCount: 0,
		CreatedAt:     past.Add(-30 * time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}

	status, err := NewDownloadAccessGuard(db).GetDownloadStatus(context.Background(), jobID, userID)
	if err != nil {
		t.Fatalf("GetDownloadStatus: %v", err)
	}
	if !status.Unlocked {
		t.Fatalf("expected paid order with download_count=0 to stay unlocked after 30m, got %+v", status)
	}
	if status.Source != model.DownloadSourceOrder {
		t.Fatalf("expected source=%q, got %q", model.DownloadSourceOrder, status.Source)
	}
}

func TestTryOrderPrioritizesMatchingPaperAndDoesNotStealOtherPaperOrder(t *testing.T) {
	db := openWorkflowClosureTestDB(t)
	userID := uuid.New()
	paperA := uuid.New()
	paperB := uuid.New()
	jobB := uuid.New()
	orderA := uuid.New()

	if err := db.Create(&model.User{ID: userID, Username: "u2", Email: "u2@example.com", Status: "active", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.PaperWorkflowJob{ID: jobB, PaperID: paperB, UserID: userID, Status: "verified_pass", Stage: "verified", DownloadPath: "b.docx", Confirmed: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Order{
		ID:            orderA,
		UserID:        userID,
		PaperID:       &paperA,
		OrderNo:       "ORD_PAPER_A",
		TotalAmount:   9.9,
		PaymentMethod: "alipay",
		PaymentStatus: "paid",
		OrderStatus:   "completed",
		ServiceType:   "paper_download",
		ExpiredAt:     time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}

	guard := NewDownloadAccessGuard(db)
	granted, _, _, err := guard.tryOrder(context.Background(), userID, model.PaperWorkflowJob{ID: jobB, PaperID: paperB, UserID: userID})
	if err != nil {
		t.Fatalf("tryOrder: %v", err)
	}
	if granted {
		t.Fatalf("expected tryOrder not to steal order bound to paperA for paperB")
	}

	// 若用户另有一笔未绑定论文的通用订单，则应正常核销到 paperB
	genericOrder := uuid.New()
	if err := db.Create(&model.Order{
		ID:            genericOrder,
		UserID:        userID,
		PaperID:       nil,
		OrderNo:       "ORD_GENERIC",
		TotalAmount:   9.9,
		PaymentMethod: "wechat",
		PaymentStatus: "paid",
		OrderStatus:   "completed",
		ServiceType:   "paper_download",
		ExpiredAt:     time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}

	granted, refID, _, err := guard.tryOrder(context.Background(), userID, model.PaperWorkflowJob{ID: jobB, PaperID: paperB, UserID: userID})
	if err != nil {
		t.Fatalf("tryOrder generic: %v", err)
	}
	if !granted || refID == nil || *refID != genericOrder {
		t.Fatalf("expected generic order %s to be claimed, got granted=%v refID=%v", genericOrder, granted, refID)
	}
}

func TestRefundPaymentRevokesDownloadGrants(t *testing.T) {
	db := openWorkflowClosureTestDB(t)
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	orderID := uuid.New()
	userID := uuid.New()
	paperID := uuid.New()
	jobID := uuid.New()
	now := time.Now()
	exp := now.Add(30 * time.Minute)

	for _, err := range []error{
		db.Create(&model.Order{ID: orderID, UserID: userID, PaperID: &paperID, OrderNo: "ORD_REFUND_GRANT", TotalAmount: 9.9, PaymentMethod: "wechat", PaymentStatus: "paid", OrderStatus: "completed", ServiceType: "paper_download", ExpiredAt: now.Add(time.Hour)}).Error,
		db.Create(&model.PaymentRecord{ID: uuid.New(), OrderID: orderID, TransactionID: "TX_REF_1", PaymentAmount: 9.9, PaymentMethod: "wechat", PaymentStatus: "success", PaymentTime: now}).Error,
		db.Create(&model.DownloadGrant{ID: uuid.New(), JobID: jobID, UserID: userID, PaperID: paperID, Source: model.DownloadSourceOrder, RefID: &orderID, ExpiresAt: &exp, CreatedAt: now}).Error,
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	svc := &paymentService{
		refundExecutor: func(payment *model.PaymentRecord, refundNo string, amount float64) error {
			return nil
		},
	}
	if err := svc.RefundOrderByOrderID(orderID, 0); err != nil {
		t.Fatalf("RefundOrderByOrderID: %v", err)
	}

	var grantCount int64
	if err := db.Model(&model.DownloadGrant{}).Where("ref_id = ?", orderID).Count(&grantCount).Error; err != nil {
		t.Fatal(err)
	}
	if grantCount != 0 {
		t.Fatalf("expected download grants revoked after refund, got %d", grantCount)
	}
}

func TestOrderAppealResetOrderAndReissueConfirmsJob(t *testing.T) {
	db := openWorkflowClosureTestDB(t)
	tmpFile := filepath.Join(t.TempDir(), "ok.docx")
	if err := os.WriteFile(tmpFile, []byte("docx"), 0600); err != nil {
		t.Fatal(err)
	}
	userID := uuid.New()
	adminID := uuid.New()
	paperID := uuid.New()
	jobID := uuid.New()
	orderID := uuid.New()
	usedAt := time.Now().Add(-2 * time.Hour)
	exp := time.Now().Add(-1 * time.Hour)

	for _, err := range []error{
		db.Create(&model.User{ID: userID, Username: "stu", Email: "stu@example.com", Status: "active", Role: "user"}).Error,
		db.Create(&model.User{ID: adminID, Username: "adm", Email: "adm@example.com", Status: "active", Role: "admin"}).Error,
		db.Create(&model.Paper{ID: paperID, UserID: userID, Title: "论文", FileName: "p.docx", LatestJobID: &jobID}).Error,
		db.Create(&model.PaperWorkflowJob{ID: jobID, PaperID: paperID, UserID: userID, Status: "verified_pass", Stage: "verified", DownloadPath: tmpFile, Confirmed: false}).Error,
		db.Create(&model.Order{ID: orderID, UserID: userID, PaperID: &paperID, UsedAt: &usedAt, OrderNo: "ORD_RST_1", TotalAmount: 9.9, PaymentMethod: "alipay", PaymentStatus: "paid", OrderStatus: "completed", ServiceType: "paper_download", ExpiredAt: time.Now().Add(time.Hour)}).Error,
		db.Create(&model.DownloadGrant{ID: uuid.New(), JobID: jobID, UserID: userID, PaperID: paperID, Source: model.DownloadSourceOrder, RefID: &orderID, ExpiresAt: &exp, DownloadCount: 1, CreatedAt: usedAt}).Error,
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	appealSvc := NewOrderAppealService(db)
	created, err := appealSvc.CreateAppeal(context.Background(), CreateOrderAppealInput{
		OrderID:     orderID,
		UserID:      userID,
		ReasonType:  "paid_download_failed",
		Description: "付完钱之后一直下载不了请协助",
		ContactInfo: "stu@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 补发下载权限时，若任务未 confirmed 应自动确认
	if _, err := appealSvc.HandleAppealWithResult(context.Background(), HandleOrderAppealInput{
		AppealID:        created.ID,
		AdminUserID:     adminID,
		Status:          "resolved",
		ReissueDownload: true,
	}); err != nil {
		t.Fatalf("HandleAppealWithResult reissue: %v", err)
	}
	var refreshedJob model.PaperWorkflowJob
	if err := db.First(&refreshedJob, "id = ?", jobID).Error; err != nil {
		t.Fatal(err)
	}
	if !refreshedJob.Confirmed {
		t.Fatalf("expected AdminReissueGrant to auto-confirm job")
	}

	// 已完结申诉不可再次触发权益动作（防止重复补发或误执行其他互斥动作）
	if _, err := appealSvc.HandleAppealWithResult(context.Background(), HandleOrderAppealInput{
		AppealID:        created.ID,
		AdminUserID:     adminID,
		Status:          "resolved",
		ReissueDownload: true,
	}); !errors.Is(err, ErrOrderAppealConcurrent) {
		t.Fatalf("expected ErrOrderAppealConcurrent when reissuing on resolved appeal, got %v", err)
	}

	// 创建第二条申诉验证互斥校验与重置订单权益
	created2, err := appealSvc.CreateAppeal(context.Background(), CreateOrderAppealInput{
		OrderID:     orderID,
		UserID:      userID,
		ReasonType:  "file_expired",
		Description: "文件已过期无法下载请协助重置订单",
		ContactInfo: "stu@example.com",
	})
	if err != nil {
		t.Fatalf("create second appeal failed: %v", err)
	}

	// 互斥校验：不能同时勾选退款与重置订单
	if _, err := appealSvc.HandleAppealWithResult(context.Background(), HandleOrderAppealInput{
		AppealID:              created2.ID,
		AdminUserID:           adminID,
		Status:                "resolved",
		RefundOrder:           true,
		ResetOrderForReupload: true,
	}); err == nil {
		t.Fatalf("expected mutually exclusive appeal action error")
	}

	// 重置订单权益应清空 used_at/paper_id 并删除旧 download_grant
	res, err := appealSvc.HandleAppealWithResult(context.Background(), HandleOrderAppealInput{
		AppealID:              created2.ID,
		AdminUserID:           adminID,
		Status:                "resolved",
		ResetOrderForReupload: true,
	})
	if err != nil || res.Warning != "" {
		t.Fatalf("reset order failed: err=%v warning=%q", err, res.Warning)
	}
	var refreshedOrder model.Order
	if err := db.First(&refreshedOrder, "id = ?", orderID).Error; err != nil {
		t.Fatal(err)
	}
	if refreshedOrder.UsedAt != nil || refreshedOrder.PaperID != nil {
		t.Fatalf("expected order reset used_at/paper_id=nil, got used_at=%v paper_id=%v", refreshedOrder.UsedAt, refreshedOrder.PaperID)
	}
	var grantCount int64
	db.Model(&model.DownloadGrant{}).Where("ref_id = ?", orderID).Count(&grantCount)
	if grantCount != 0 {
		t.Fatalf("expected old download grants cleared on reset, got %d", grantCount)
	}
}

func TestOrderAppealConcurrentCreateAndHandle(t *testing.T) {
	db := openWorkflowClosureTestDB(t)
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_order_appeals_active_unique ON order_appeals (order_id, user_id) WHERE status IN ('pending', 'processing')`).Error; err != nil {
		t.Fatalf("create partial unique index: %v", err)
	}
	tmpFile := filepath.Join(t.TempDir(), "conc.docx")
	if err := os.WriteFile(tmpFile, []byte("docx"), 0600); err != nil {
		t.Fatal(err)
	}
	userID := uuid.New()
	adminA := uuid.New()
	adminB := uuid.New()
	paperID := uuid.New()
	jobID := uuid.New()
	orderID := uuid.New()
	usedAt := time.Now().Add(-time.Hour)

	for _, err := range []error{
		db.Create(&model.User{ID: userID, Username: "stu_c", Email: "stu_c@example.com", Status: "active", Role: "user"}).Error,
		db.Create(&model.User{ID: adminA, Username: "adm_a", Email: "adm_a@example.com", Status: "active", Role: "admin"}).Error,
		db.Create(&model.User{ID: adminB, Username: "adm_b", Email: "adm_b@example.com", Status: "active", Role: "admin"}).Error,
		db.Create(&model.Paper{ID: paperID, UserID: userID, Title: "并发论文", FileName: "c.docx", LatestJobID: &jobID}).Error,
		db.Create(&model.PaperWorkflowJob{ID: jobID, PaperID: paperID, UserID: userID, Status: "verified_pass", Stage: "verified", DownloadPath: tmpFile, Confirmed: true}).Error,
		db.Create(&model.Order{ID: orderID, UserID: userID, PaperID: &paperID, UsedAt: &usedAt, OrderNo: "ORD_CONC_1", TotalAmount: 9.9, PaymentMethod: "alipay", PaymentStatus: "paid", OrderStatus: "completed", ServiceType: "paper_download", ExpiredAt: time.Now().Add(time.Hour)}).Error,
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	svc := NewOrderAppealService(db)
	// 1. 并发创建申诉：只允许 1 条成功，其余返回 ErrOrderAppealDuplicate
	const creators = 5
	startCreate := make(chan struct{})
	var createWG sync.WaitGroup
	var createdOK int32
	var createdDup int32
	for i := 0; i < creators; i++ {
		createWG.Add(1)
		go func() {
			defer createWG.Done()
			<-startCreate
			_, err := svc.CreateAppeal(context.Background(), CreateOrderAppealInput{
				OrderID:     orderID,
				UserID:      userID,
				ReasonType:  "paid_download_failed",
				Description: "并发提交异常申诉测试内容",
			})
			switch {
			case err == nil:
				atomic.AddInt32(&createdOK, 1)
			case errors.Is(err, ErrOrderAppealDuplicate):
				atomic.AddInt32(&createdDup, 1)
			}
		}()
	}
	close(startCreate)
	createWG.Wait()

	if got := atomic.LoadInt32(&createdOK); got != 1 {
		t.Fatalf("expected exactly 1 concurrent appeal created, got %d (dup=%d)", got, atomic.LoadInt32(&createdDup))
	}
	var activeCount int64
	db.Model(&model.OrderAppeal{}).Where("order_id = ? AND status IN ('pending','processing')", orderID).Count(&activeCount)
	if activeCount != 1 {
		t.Fatalf("expected 1 active appeal row, got %d", activeCount)
	}

	var appeal model.OrderAppeal
	if err := db.First(&appeal, "order_id = ?", orderID).Error; err != nil {
		t.Fatal(err)
	}

	// 2. 两名管理员并发处理同一申诉（分别执行补发下载与重置订单）：只允许 1 人成功
	startHandle := make(chan struct{})
	var handleWG sync.WaitGroup
	var handleOK int32
	var handleConflict int32
	inputs := []HandleOrderAppealInput{
		{AppealID: appeal.ID, AdminUserID: adminA, Status: "resolved", ReissueDownload: true},
		{AppealID: appeal.ID, AdminUserID: adminB, Status: "resolved", ResetOrderForReupload: true},
	}
	for _, in := range inputs {
		handleWG.Add(1)
		go func(req HandleOrderAppealInput) {
			defer handleWG.Done()
			<-startHandle
			_, err := svc.HandleAppealWithResult(context.Background(), req)
			switch {
			case err == nil:
				atomic.AddInt32(&handleOK, 1)
			case errors.Is(err, ErrOrderAppealConcurrent):
				atomic.AddInt32(&handleConflict, 1)
			}
		}(in)
	}
	close(startHandle)
	handleWG.Wait()

	if gotOK, gotConflict := atomic.LoadInt32(&handleOK), atomic.LoadInt32(&handleConflict); gotOK != 1 || gotConflict != 1 {
		t.Fatalf("expected 1 handle ok and 1 concurrent conflict, got ok=%d conflict=%d", gotOK, gotConflict)
	}
}
