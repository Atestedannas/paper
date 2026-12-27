package service

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openPaymentAppealTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbName := "file:" + uuid.NewString() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dbName), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ddls := []string{
		`CREATE TABLE users (id text PRIMARY KEY, username text, email text, password_hash text, full_name text, avatar text, status text, role text, token_version integer DEFAULT 0, free_checks integer DEFAULT 0, paper_quota integer DEFAULT 0, is_free_user integer DEFAULT 0, wechat_open_id text, alipay_open_id text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE roles (id text PRIMARY KEY, name text, description text, type text, parent_id text, code text, sort_order integer, created_at datetime, updated_at datetime)`,
		`CREATE TABLE user_roles (user_id text, role_id text, created_at datetime, PRIMARY KEY (user_id, role_id))`,
		`CREATE TABLE papers (id text PRIMARY KEY, user_id text, title text, description text, file_path text, file_name text, file_size integer, file_type text, selected_template_id text, parsed_info text, auto_detected_templates text, corrected_file_path text, latest_job_id text, status text, deleted_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE paper_workflow_jobs (id text PRIMARY KEY, paper_id text, user_id text, compiled_template_id text, status text, stage text, download_path text, verify_result_json text, result_summary_json text, confirmed integer DEFAULT 0, created_at datetime, updated_at datetime)`,
		`CREATE TABLE orders (id text PRIMARY KEY, user_id text, member_level_id text, quota_package_id text, order_no text UNIQUE, total_amount real, payment_method text, payment_status text, order_status text, service_type text, paper_id text, used_at datetime, expired_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE payment_records (id text PRIMARY KEY, order_id text UNIQUE, transaction_id text UNIQUE, payment_amount real, payment_method text, payment_status text, refund_no text, refund_status text DEFAULT '', payment_time datetime, extra_data text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE download_grants (id text PRIMARY KEY, job_id text, user_id text, paper_id text, source text, ref_id text, expires_at datetime, download_count integer DEFAULT 0, created_at datetime, UNIQUE(job_id, user_id))`,
		`CREATE TABLE order_appeals (id text PRIMARY KEY, order_id text, order_no text, user_id text, job_id text, paper_id text, reason_type text, description text, contact_info text, status text, admin_reply text, handled_by text, handled_at datetime, reissued_grant_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE system_settings (id text PRIMARY KEY, key text UNIQUE, value text, description text, updated_at datetime)`,
		`CREATE TABLE members (id text PRIMARY KEY, user_id text, member_level_id text, start_date datetime, end_date datetime, status text, total_checks integer DEFAULT 0, created_at datetime, updated_at datetime)`,
		`CREATE TABLE member_levels (id text PRIMARY KEY, level_name text, price real, duration_days integer, max_checks integer, max_file_size integer, features text, description text, sort_order integer, is_active integer, created_at datetime, updated_at datetime)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	if sqlDB, err := db.DB(); err == nil {
		// SQLite 内存库并发写事务统一串行连接，验证状态机幂等与无逻辑冲突
		sqlDB.SetMaxOpenConns(1)
	}
	prev := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = prev })
	return db
}

func TestConcurrentMarkPaymentAndOrderPaidAndLateExpiryRecovery(t *testing.T) {
	db := openPaymentAppealTestDB(t)
	userID := uuid.New()
	orderID := uuid.New()
	paymentID := uuid.New()

	if err := db.Create(&model.User{ID: userID, Username: "payu", Email: "payu@example.com", PasswordHash: "x", Status: "active", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	// 模拟临界刚过期被定时任务标为 cancelled/expired 的订单
	if err := db.Create(&model.Order{
		ID:            orderID,
		UserID:        userID,
		OrderNo:       "ORD_TEST_CONC_" + orderID.String()[:8],
		TotalAmount:   9.9,
		PaymentMethod: "alipay",
		PaymentStatus: "expired",
		OrderStatus:   "cancelled",
		ServiceType:   "paper_download",
		ExpiredAt:     time.Now().Add(-time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.PaymentRecord{
		ID:            paymentID,
		OrderID:       orderID,
		TransactionID: "PENDING_" + paymentID.String(),
		PaymentAmount: 9.9,
		PaymentMethod: "alipay",
		PaymentStatus: "pending",
		ExtraData:     "{}",
	}).Error; err != nil {
		t.Fatal(err)
	}

	svc := &paymentService{}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.markPaymentAndOrderPaid(paymentID, orderID, "TX_ALIPAY_123"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("unexpected concurrent error: %v", err)
	}

	var order model.Order
	if err := db.First(&order, "id = ?", orderID).Error; err != nil {
		t.Fatal(err)
	}
	if order.PaymentStatus != "paid" || order.OrderStatus != "completed" {
		t.Fatalf("order state = %s/%s, want completed/paid", order.OrderStatus, order.PaymentStatus)
	}
}

func TestOrderAppealLifecycleAndAdminReissueDownloadGrant(t *testing.T) {
	db := openPaymentAppealTestDB(t)
	tmpFile := filepath.Join(t.TempDir(), "corrected.docx")
	if err := os.WriteFile(tmpFile, []byte("mock-docx"), 0600); err != nil {
		t.Fatal(err)
	}

	userID := uuid.New()
	adminID := uuid.New()
	paperID := uuid.New()
	jobID := uuid.New()
	orderID := uuid.New()

	for _, err := range []error{
		db.Create(&model.User{ID: userID, Username: "stu1", Email: "stu1@example.com", PasswordHash: "x", Status: "active", Role: "user"}).Error,
		db.Create(&model.User{ID: adminID, Username: "adm1", Email: "adm1@example.com", PasswordHash: "x", Status: "active", Role: "admin"}).Error,
		db.Create(&model.Paper{ID: paperID, UserID: userID, Title: "测试论文", FileName: "t.docx", LatestJobID: &jobID}).Error,
		db.Create(&model.PaperWorkflowJob{ID: jobID, PaperID: paperID, UserID: userID, Status: "verified_pass", Stage: "verified", DownloadPath: tmpFile, VerifyResultJSON: "{}", ResultSummaryJSON: "{}"}).Error,
		db.Create(&model.Order{
			ID:            orderID,
			UserID:        userID,
			PaperID:       &paperID,
			OrderNo:       "ORD_APPEAL_1",
			TotalAmount:   9.9,
			PaymentMethod: "wechat",
			PaymentStatus: "paid",
			OrderStatus:   "completed",
			ServiceType:   "paper_download",
			ExpiredAt:     time.Now().Add(time.Hour),
		}).Error,
	} {
		if err != nil {
			t.Fatalf("seed test record failed: %v", err)
		}
	}

	appealSvc := NewOrderAppealService(db)
	created, err := appealSvc.CreateAppeal(context.Background(), CreateOrderAppealInput{
		OrderID:     orderID,
		UserID:      userID,
		ReasonType:  "paid_download_failed",
		Description: "扫码支付成功，但是浏览器断网下载失败了",
		ContactInfo: "stu1@example.com",
	})
	if err != nil {
		t.Fatalf("CreateAppeal failed: %v", err)
	}

	// 同订单重复提交进行中申诉应被拦截
	if _, dupErr := appealSvc.CreateAppeal(context.Background(), CreateOrderAppealInput{
		OrderID:     orderID,
		UserID:      userID,
		ReasonType:  "paid_download_failed",
		Description: "重复提交测试说明文字",
	}); dupErr != ErrOrderAppealDuplicate {
		t.Fatalf("expected ErrOrderAppealDuplicate, got %v", dupErr)
	}

	// 管理员审核并一键补发 30 分钟下载权限
	handled, warn, err := appealSvc.HandleAppeal(context.Background(), HandleOrderAppealInput{
		AppealID:        created.ID,
		AdminUserID:     adminID,
		Status:          "resolved",
		AdminReply:      "已核实扣款并为您补发下载权限",
		ReissueDownload: true,
	})
	if err != nil || warn != "" {
		t.Fatalf("HandleAppeal failed: err=%v warning=%q", err, warn)
	}
	if handled.Status != "resolved" || handled.ReissuedGrantAt == nil {
		t.Fatalf("expected resolved appeal with reissued_grant_at, got %+v", handled)
	}

	status, err := NewDownloadAccessGuard(db).GetDownloadStatus(context.Background(), jobID, userID)
	if err != nil || !status.Unlocked {
		t.Fatalf("expected unlocked download grant after reissue, status=%+v err=%v", status, err)
	}
}
