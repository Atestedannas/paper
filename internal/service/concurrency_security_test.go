package service

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openConcurrencyTestDB(t *testing.T, ddls ...string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	_ = db.Exec("PRAGMA busy_timeout=5000")
	// 模拟 PostgreSQL gen_random_uuid() 主键默认值
	_ = db.Callback().Create().Before("gorm:create").Register("test_assign_uuid", func(tx *gorm.DB) {
		if tx.Statement.Schema == nil {
			return
		}
		if f := tx.Statement.Schema.LookUpField("ID"); f != nil {
			if f.FieldType.String() == "uuid.UUID" {
				if val, isZero := f.ValueOf(tx.Statement.Context, tx.Statement.ReflectValue); isZero || val == uuid.Nil {
					_ = f.Set(tx.Statement.Context, tx.Statement.ReflectValue, uuid.New())
				}
			}
		}
	})
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("exec ddl: %v\n%s", err, ddl)
		}
	}
	return db
}

func TestOrderAppealBlocksProcessingInBranchBAndCursorPaging(t *testing.T) {
	db := openConcurrencyTestDB(t,
		`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT, email TEXT, full_name TEXT)`,
		`CREATE TABLE orders (id TEXT PRIMARY KEY, order_no TEXT, user_id TEXT, total_amount REAL, payment_method TEXT, payment_status TEXT, order_status TEXT, service_type TEXT, paper_id TEXT, used_at DATETIME, created_at DATETIME)`,
		`CREATE TABLE order_appeals (id TEXT PRIMARY KEY, order_id TEXT, order_no TEXT, user_id TEXT, job_id TEXT, paper_id TEXT, reason_type TEXT, description TEXT, contact_info TEXT, status TEXT, admin_reply TEXT, handled_by TEXT, handled_at DATETIME, reissued_grant_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
	)
	svc := NewOrderAppealService(db)
	userID := uuid.New()
	orderID := uuid.New()
	adminID := uuid.New()
	t0 := time.Now().UTC().Add(-time.Hour)
	_ = db.Exec(`INSERT INTO users (id, username, email, full_name) VALUES (?, 'alice', 'alice@example.com', 'Alice')`, userID.String()).Error
	_ = db.Exec(`INSERT INTO orders (id, order_no, user_id, total_amount, payment_method, payment_status, order_status, created_at) VALUES (?, 'ORD-100', ?, 9.9, 'wechat', 'paid', 'completed', ?)`, orderID.String(), userID.String(), t0).Error

	processingID := uuid.New()
	pendingID := uuid.New()
	_ = db.Create(&model.OrderAppeal{ID: processingID, OrderID: orderID, OrderNo: "ORD-100", UserID: userID, Description: "processing appeal", Status: "processing", CreatedAt: t0.Add(2 * time.Minute), UpdatedAt: t0.Add(2 * time.Minute)}).Error
	_ = db.Create(&model.OrderAppeal{ID: pendingID, OrderID: uuid.New(), OrderNo: "ORD-200", UserID: userID, Description: "pending appeal", Status: "pending", CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute)}).Error

	// 分支 B 不得修改处于 processing 状态的申诉
	_, err := svc.HandleAppealWithResult(context.Background(), HandleOrderAppealInput{
		AppealID:    processingID,
		AdminUserID: adminID,
		Status:      "resolved",
		AdminReply:  "try overwrite",
	})
	if !errors.Is(err, ErrOrderAppealConcurrent) {
		t.Fatalf("expected ErrOrderAppealConcurrent for processing appeal in branch B, got %v", err)
	}

	// 可选游标分页与关键词大小写不敏感查询
	items1, total, _, nextCursor, err := svc.ListAdminAppealsWithCursor(context.Background(), 1, 1, "", "", nil)
	if err != nil {
		t.Fatalf("list page 1: %v", err)
	}
	if total != 2 || len(items1) != 1 || items1[0].ID != processingID || nextCursor == "" {
		t.Fatalf("unexpected page 1 result: total=%d len=%d cursor=%q", total, len(items1), nextCursor)
	}
	cur, err := ParseAppealCursor(nextCursor)
	if err != nil {
		t.Fatalf("parse cursor: %v", err)
	}
	items2, _, _, _, err := svc.ListAdminAppealsWithCursor(context.Background(), 1, 1, "", "", cur)
	if err != nil {
		t.Fatalf("list page 2: %v", err)
	}
	if len(items2) != 1 || items2[0].ID != pendingID {
		t.Fatalf("unexpected page 2 result: %+v", items2)
	}

	searched, sTotal, _, _, err := svc.ListAdminAppealsWithCursor(context.Background(), 1, 10, "", "ALICE", nil)
	if err != nil || sTotal != 2 || len(searched) != 2 {
		t.Fatalf("expected keyword search match 2 rows, got total=%d len=%d err=%v", sTotal, len(searched), err)
	}
}

func TestRefreshTokenConcurrentRefreshOnlyOnce(t *testing.T) {
	db := openConcurrencyTestDB(t,
		`CREATE TABLE users (id TEXT PRIMARY KEY, token_version INTEGER DEFAULT 1)`,
		`CREATE TABLE refresh_tokens (id TEXT PRIMARY KEY, token TEXT UNIQUE, user_id TEXT, token_version INTEGER DEFAULT 1, refresh_count INTEGER DEFAULT 0, expires_at DATETIME, last_refreshed_at DATETIME, revoked BOOLEAN DEFAULT 0, revoked_at DATETIME, revoked_reason TEXT, created_at DATETIME, updated_at DATETIME)`,
	)
	uid := uuid.New()
	_ = db.Exec(`INSERT INTO users (id, token_version) VALUES (?, 3)`, uid.String()).Error
	svc := NewRefreshTokenService(db)
	if _, err := svc.CreateRefreshToken("old-tok", uid, 3, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create token: %v", err)
	}

	const n = 5
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := svc.RefreshToken("old-tok", "new-tok-"+uuid.NewString(), time.Now().Add(2*time.Hour), 3, 10)
			if err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("expected exactly 1 successful refresh, got %d", successes)
	}
	if err := svc.RevokeRefreshToken("old-tok", "dup"); err != nil {
		t.Fatalf("expected idempotent revoke on already revoked token, got %v", err)
	}
	if !errors.Is(svc.RevokeRefreshToken("missing-tok", "x"), ErrRefreshTokenNotFound) {
		t.Fatalf("expected ErrRefreshTokenNotFound for missing token")
	}
}

func TestUserServiceProfileAndPasswordPreserveCounters(t *testing.T) {
	db := openConcurrencyTestDB(t,
		`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT UNIQUE, email TEXT UNIQUE, password_hash TEXT, full_name TEXT, avatar TEXT, role TEXT, status TEXT, free_checks INTEGER DEFAULT 0, paper_quota INTEGER DEFAULT 0, is_free_user BOOLEAN DEFAULT 0, token_version INTEGER DEFAULT 1, wechat_open_id TEXT, alipay_open_id TEXT, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE system_settings (id TEXT PRIMARY KEY, setting_key TEXT UNIQUE, setting_value TEXT, description TEXT, updated_at DATETIME)`,
		`CREATE TABLE roles (id TEXT PRIMARY KEY, name TEXT, code TEXT, description TEXT, type TEXT, parent_id TEXT, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE user_roles (user_id TEXT, role_id TEXT, created_at DATETIME)`,
		`CREATE TABLE permissions (id TEXT PRIMARY KEY, name TEXT, code TEXT, resource_type TEXT, method TEXT, path TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE user_permissions (user_id TEXT, permission_id TEXT, created_at DATETIME)`,
	)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	svc := NewUserService()
	u, err := svc.CreateUser("bob", "BOB@Example.com", "OldPass123!", "user", "active", "Bob")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if u.Email != "bob@example.com" {
		t.Fatalf("expected normalized lowercase email, got %s", u.Email)
	}
	if _, err := svc.CreateUser("bob2", "bob@example.com", "OldPass123!", "user", "active", "Bob2"); err == nil {
		t.Fatalf("expected duplicate email error")
	}

	// 模拟并发修改了 token_version 与 free_checks
	_ = db.Exec(`UPDATE users SET token_version = 7, free_checks = 9 WHERE id = ?`, u.ID.String()).Error

	if err := svc.UpdateUserProfile(u.ID, map[string]interface{}{
		"full_name":     "Bobby",
		"token_version": 1,
		"free_checks":   999,
		"role":          "admin",
	}); err != nil {
		t.Fatalf("UpdateUserProfile: %v", err)
	}

	reloaded, err := svc.GetUserByID(u.ID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.FullName != "Bobby" || reloaded.TokenVersion != 7 || reloaded.FreeChecks != 9 || reloaded.Role != "user" {
		t.Fatalf("UpdateUserProfile leaked forbidden fields: %+v", reloaded)
	}

	if err := svc.ChangePassword(u.ID, "OldPass123!", "NewPass456!"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	reloaded2, _ := svc.GetUserByID(u.ID)
	if reloaded2.TokenVersion != 8 || reloaded2.FreeChecks != 9 {
		t.Fatalf("expected token_version=8 and free_checks=9 preserved, got tv=%d fc=%d", reloaded2.TokenVersion, reloaded2.FreeChecks)
	}
}

func TestOrderBatchUpdateAndMemberRenewalSafety(t *testing.T) {
	db := openConcurrencyTestDB(t,
		`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT)`,
		`CREATE TABLE member_levels (id TEXT PRIMARY KEY, level_name TEXT, description TEXT, price REAL, duration_days INTEGER, max_checks INTEGER, features TEXT, sort_order INTEGER, is_active BOOLEAN, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE members (id TEXT PRIMARY KEY, user_id TEXT UNIQUE, member_level_id TEXT, start_date DATETIME, end_date DATETIME, status TEXT, total_checks INTEGER DEFAULT 0, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE orders (id TEXT PRIMARY KEY, user_id TEXT, member_level_id TEXT, quota_package_id TEXT, order_no TEXT UNIQUE, total_amount REAL, payment_method TEXT, payment_status TEXT, order_status TEXT, service_type TEXT, paper_id TEXT, used_at DATETIME, expired_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE download_grants (id TEXT PRIMARY KEY, job_id TEXT, user_id TEXT, source TEXT, ref_id TEXT, created_at DATETIME, expires_at DATETIME, download_count INTEGER DEFAULT 0, last_download_at DATETIME)`,
		`CREATE TABLE payment_records (id TEXT PRIMARY KEY, order_id TEXT, transaction_id TEXT, payment_amount REAL, payment_method TEXT, payment_status TEXT, refund_no TEXT, refund_status TEXT, payment_time DATETIME, extra_data TEXT, created_at DATETIME, updated_at DATETIME)`,
	)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	uid := uuid.New()
	levelID := uuid.New()
	_ = db.Exec(`INSERT INTO users (id, username) VALUES (?, 'u1')`, uid.String()).Error
	_ = db.Exec(`INSERT INTO member_levels (id, level_name, price, duration_days, max_checks, is_active) VALUES (?, 'VIP', 99, 30, 100, 1)`, levelID.String()).Error

	osvc := NewOrderService()
	o1, err := osvc.CreateOrder(uid, levelID, "wechat")
	if err != nil {
		t.Fatalf("CreateOrder 1: %v", err)
	}
	o2, err := osvc.CreateOrder(uid, levelID, "wechat")
	if err != nil {
		t.Fatalf("CreateOrder 2: %v", err)
	}
	if o1.ID != o2.ID {
		t.Fatalf("expected pending order reuse, got %s vs %s", o1.ID, o2.ID)
	}

	// 支付完成自动开通会员并写入 used_at（单事务）
	if err := osvc.UpdateOrderStatus(o1.ID, "completed", "paid"); err != nil {
		t.Fatalf("UpdateOrderStatus paid: %v", err)
	}
	msvc := NewMemberService()
	member, err := msvc.GetMemberByUserID(uid)
	if err != nil {
		t.Fatalf("expected member created: %v", err)
	}
	// 模拟已消费 5 次，续费不应覆盖 total_checks
	_ = db.Exec(`UPDATE members SET total_checks = 5 WHERE id = ?`, member.ID.String()).Error
	beforeEnd := member.EndDate
	renewed, err := msvc.RenewMember(uid, levelID)
	if err != nil {
		t.Fatalf("RenewMember: %v", err)
	}
	if renewed.TotalChecks != 5 {
		t.Fatalf("expected total_checks preserved at 5, got %d", renewed.TotalChecks)
	}
	if renewed.EndDate.Sub(beforeEnd) < 29*24*time.Hour {
		t.Fatalf("expected end_date extended by ~30 days, before=%v after=%v", beforeEnd, renewed.EndDate)
	}

	// 批量退款同步作废下载授权，且禁止 refunded -> completed 非法流转
	_ = db.Exec(`INSERT INTO download_grants (id, job_id, user_id, source, ref_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), uuid.NewString(), uid.String(), model.DownloadSourceOrder, o1.ID.String(), time.Now()).Error
	if err := osvc.BatchUpdateOrderStatus([]uuid.UUID{o1.ID}, "refunded"); err != nil {
		t.Fatalf("batch refund: %v", err)
	}
	var grantCnt int64
	db.Table("download_grants").Where("ref_id = ?", o1.ID.String()).Count(&grantCnt)
	if grantCnt != 0 {
		t.Fatalf("expected download grant revoked on batch refund, got %d", grantCnt)
	}
	if err := osvc.BatchUpdateOrderStatus([]uuid.UUID{o1.ID}, "completed"); err == nil {
		t.Fatalf("expected invalid transition refunded -> completed rejected")
	}
}

func TestWorkflowStoreClaimCASAndTerminalGuard(t *testing.T) {
	db := openConcurrencyTestDB(t,
		`CREATE TABLE paper_workflow_jobs (id TEXT PRIMARY KEY, user_id TEXT, paper_id TEXT, status TEXT, stage TEXT, download_path TEXT, confirmed BOOLEAN DEFAULT 0, verify_result_json TEXT, updated_at DATETIME)`,
		`CREATE TABLE papers (id TEXT PRIMARY KEY, status TEXT, corrected_file_path TEXT, latest_job_id TEXT, updated_at DATETIME)`,
	)
	jobID := uuid.New()
	userID := uuid.New()
	paperID := uuid.New()
	_ = db.Exec(`INSERT INTO paper_workflow_jobs (id, user_id, paper_id, status, stage) VALUES (?, ?, ?, 'uploaded', 'uploaded')`, jobID.String(), userID.String(), paperID.String()).Error
	_ = db.Exec(`INSERT INTO papers (id, status, corrected_file_path) VALUES (?, 'uploaded', '')`, paperID.String()).Error

	store := workflow.NewStore(db)
	if _, err := store.ClaimJobRunning(context.Background(), jobID, userID); err != nil {
		t.Fatalf("first claim should succeed: %v", err)
	}
	if _, err := store.ClaimJobRunning(context.Background(), jobID, userID); !errors.Is(err, workflow.ErrJobStateConflict) {
		t.Fatalf("second claim should conflict, got %v", err)
	}
	if err := store.UpdateJobResultCAS(context.Background(), jobID, workflow.StatusUploaded, workflow.StatusManualReview, workflow.StageManualReview, "", verify.Result{}); !errors.Is(err, workflow.ErrJobStateConflict) {
		t.Fatalf("CAS with wrong expected status should conflict, got %v", err)
	}
	if err := store.UpdateJobResultCAS(context.Background(), jobID, workflow.StatusRunning, workflow.StatusVerifiedPass, workflow.StageVerified, "/out.docx", verify.Result{Passed: true}); err != nil {
		t.Fatalf("CAS with running should succeed: %v", err)
	}
	// MarkJobFailed 不应覆盖已 verified_pass 的终态
	if err := store.MarkJobFailed(context.Background(), jobID, paperID, "", "late failure"); err != nil {
		t.Fatalf("MarkJobFailed guard returned error: %v", err)
	}
	var status string
	db.Table("paper_workflow_jobs").Select("status").Where("id = ?", jobID.String()).Scan(&status)
	if status != string(workflow.StatusVerifiedPass) {
		t.Fatalf("expected verified_pass preserved, got %s", status)
	}

	// MarkJobFailed 同样不应覆盖已处于 manual_review 的可交付终态
	job2 := uuid.New()
	paper2 := uuid.New()
	_ = db.Exec(`INSERT INTO paper_workflow_jobs (id, user_id, paper_id, status, stage) VALUES (?, ?, ?, 'manual_review', 'manual_review')`, job2.String(), userID.String(), paper2.String()).Error
	_ = db.Exec(`INSERT INTO papers (id, status, corrected_file_path) VALUES (?, 'manual_review', '/mr.docx')`, paper2.String()).Error
	if err := store.MarkJobFailed(context.Background(), job2, paper2, "", "late failure"); err != nil {
		t.Fatalf("MarkJobFailed manual_review guard returned error: %v", err)
	}
	var status2, path2 string
	db.Table("paper_workflow_jobs").Select("status").Where("id = ?", job2.String()).Scan(&status2)
	db.Table("papers").Select("corrected_file_path").Where("id = ?", paper2.String()).Scan(&path2)
	if status2 != string(workflow.StatusManualReview) || path2 != "/mr.docx" {
		t.Fatalf("expected manual_review and artifact path preserved, got status=%s path=%s", status2, path2)
	}
}

func TestPaymentStatisticsAndACLBatchAndBlacklistIdempotent(t *testing.T) {
	db := openConcurrencyTestDB(t,
		`CREATE TABLE payment_records (id TEXT PRIMARY KEY, payment_status TEXT, payment_amount REAL, created_at DATETIME)`,
		`CREATE TABLE resource_acls (id TEXT PRIMARY KEY, resource_type TEXT, resource_id TEXT, owner_id TEXT, is_public BOOLEAN DEFAULT 0, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE resource_acl_users (id TEXT PRIMARY KEY, acl_id TEXT, user_id TEXT, permission TEXT, created_at DATETIME)`,
		`CREATE TABLE token_blacklists (id TEXT PRIMARY KEY, token TEXT UNIQUE, token_type TEXT, user_id TEXT, expires_at DATETIME, reason TEXT, revoked_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
	)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	psvc := NewPaymentService(nil)
	now := time.Now()
	emptyStats, err := psvc.GetPaymentStatistics(now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("empty stats: %v", err)
	}
	if sr, ok := emptyStats["success_rate"].(float64); !ok || math.IsNaN(sr) || sr != 0 {
		t.Fatalf("expected success_rate=0 (not NaN), got %v", emptyStats["success_rate"])
	}
	_ = db.Exec(`INSERT INTO payment_records (id, payment_status, payment_amount, created_at) VALUES (?, 'success', 20.5, ?), (?, 'failed', 10, ?)`, uuid.NewString(), now, uuid.NewString(), now).Error
	stats, err := psvc.GetPaymentStatistics(now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats["total_payments"].(int64) != 2 || stats["success_payments"].(int64) != 1 || stats["failed_payments"].(int64) != 1 || stats["total_amount"].(float64) != 20.5 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// ACL 批量加载
	ownerID := uuid.New()
	acl1, acl2 := uuid.New(), uuid.New()
	_ = db.Exec(`INSERT INTO resource_acls (id, resource_type, resource_id, owner_id) VALUES (?, 'paper', ?, ?), (?, 'paper', ?, ?)`, acl1.String(), uuid.NewString(), ownerID.String(), acl2.String(), uuid.NewString(), ownerID.String()).Error
	_ = db.Exec(`INSERT INTO resource_acl_users (id, acl_id, user_id, permission) VALUES (?, ?, ?, 'read'), (?, ?, ?, 'write')`, uuid.NewString(), acl1.String(), uuid.NewString(), uuid.NewString(), acl2.String(), uuid.NewString()).Error
	acls, err := NewACLService().GetUserACLs(ownerID, "paper")
	if err != nil || len(acls) != 2 || len(acls[0].Users) != 1 || len(acls[1].Users) != 1 {
		t.Fatalf("unexpected ACL batch result: len=%d err=%v", len(acls), err)
	}

	// TokenBlacklist 幂等写入
	bsvc := NewTokenBlacklistService(db)
	if err := bsvc.AddToken("same-jwt", model.TokenTypeAccess, ownerID, now.Add(time.Hour), "logout"); err != nil {
		t.Fatalf("first AddToken: %v", err)
	}
	if err := bsvc.AddToken("same-jwt", model.TokenTypeAccess, ownerID, now.Add(time.Hour), "logout"); err != nil {
		t.Fatalf("second AddToken should be idempotent: %v", err)
	}
}
