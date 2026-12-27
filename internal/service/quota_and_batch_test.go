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
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupQuotaTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	ddl := []string{
		`CREATE TABLE users (
			id text PRIMARY KEY, username text, email text, password_hash text,
			full_name text, avatar text, status text, role text, token_version integer DEFAULT 0,
			free_checks integer DEFAULT 2, paper_quota integer DEFAULT 0, is_free_user integer DEFAULT 0,
			wechat_open_id text, alipay_open_id text, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE system_settings (
			key text PRIMARY KEY, value text, description text,
			is_secret integer DEFAULT 0, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE orders (
			id text PRIMARY KEY, user_id text, member_level_id text, order_no text UNIQUE,
			total_amount real, payment_method text, payment_status text, order_status text,
			service_type text, paper_id text, quota_package_id text, used_at datetime,
			expired_at datetime, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE promo_codes (
			id text PRIMARY KEY, campaign_name text, code_hash text UNIQUE, code_mask text,
			code_kind text DEFAULT 'single_grant', quota_amount integer DEFAULT 0,
			service_type text, max_uses integer, used_count integer DEFAULT 0,
			per_user_limit integer DEFAULT 1, expires_at datetime, is_active integer DEFAULT 1,
			created_by text, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE promo_code_grants (
			id text PRIMARY KEY, promo_code_id text, user_id text, service_type text,
			status text, paper_id text, expires_at datetime, created_at datetime, consumed_at datetime
		)`,
		`CREATE TABLE download_grants (
			id text PRIMARY KEY, job_id text, user_id text, paper_id text,
			source text, ref_id text, expires_at datetime, download_count integer DEFAULT 0,
			created_at datetime, UNIQUE(job_id, user_id)
		)`,
		`CREATE TABLE paper_workflow_jobs (
			id text PRIMARY KEY, paper_id text, user_id text, compiled_template_id text,
			status text, stage text, download_path text, verify_result_json text DEFAULT '{}',
			result_summary_json text DEFAULT '{}', confirmed integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE quota_packages (
			id text PRIMARY KEY, name text, quota_count integer, price real,
			description text, is_active integer DEFAULT 1, sort_order integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE user_quota_ledgers (
			id text PRIMARY KEY, user_id text, delta integer, balance_after integer,
			change_type text, ref_type text, ref_id text, remark text, operator_id text,
			created_at datetime
		)`,
		`CREATE TABLE paper_batch_jobs (
			id text PRIMARY KEY, user_id text, compiled_template_id text, template_id text,
			template_name text, total_count integer DEFAULT 0, completed_count integer DEFAULT 0,
			success_count integer DEFAULT 0, failed_count integer DEFAULT 0,
			reserved_quota integer DEFAULT 0, refunded_quota integer DEFAULT 0,
			status text, error_message text, expires_at datetime,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE paper_batch_items (
			id text PRIMARY KEY, batch_id text, job_id text, paper_id text,
			sequence integer DEFAULT 0, original_filename text, status text,
			error_message text, quota_refunded integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func seedQuotaTestUser(t *testing.T, db *gorm.DB, initialQuota int) model.User {
	t.Helper()
	u := model.User{
		ID:           uuid.New(),
		Username:     "u_" + uuid.NewString()[:8],
		Email:        uuid.NewString()[:8] + "@test.local",
		PasswordHash: "x",
		Role:         "user",
		PaperQuota:   initialQuota,
	}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func TestQuotaCreditReserveRefundAndConcurrency(t *testing.T) {
	db := setupQuotaTestDB(t)
	svc := NewQuotaService(db)
	ctx := context.Background()
	user := seedQuotaTestUser(t, db, 0)

	// 充值 5 次
	bal, err := svc.CreditQuota(ctx, user.ID, 5, model.QuotaChangePackagePurchase, "test", nil, "初始充值", nil)
	if err != nil || bal != 5 {
		t.Fatalf("expected balance 5, got %d err=%v", bal, err)
	}

	// 并发尝试各扣 1 次（10 个并发请求抢 5 次额度），最终成功数必须恰好为 5，余额为 0
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	errCount := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, rErr := svc.ReserveQuota(ctx, user.ID, 1, "batch", nil, "并发扣减"); rErr == nil {
				mu.Lock()
				okCount++
				mu.Unlock()
			} else {
				mu.Lock()
				errCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if okCount != 5 || errCount != 5 {
		t.Fatalf("expected 5 ok / 5 err, got ok=%d err=%d", okCount, errCount)
	}
	finalBal, _ := svc.GetUserQuota(ctx, user.ID)
	if finalBal != 0 {
		t.Fatalf("expected final balance 0, got %d", finalBal)
	}

	// 退回 2 次
	bal, err = svc.RefundQuota(ctx, user.ID, 2, "batch", nil, "失败退回")
	if err != nil || bal != 2 {
		t.Fatalf("expected balance 2 after refund, got %d err=%v", bal, err)
	}
	ledger, total, err := svc.ListUserLedger(ctx, user.ID, 1, 20)
	if err != nil || total != 7 || len(ledger) != 7 {
		t.Fatalf("expected 7 ledger records, got total=%d len=%d err=%v", total, len(ledger), err)
	}
}

func TestQuotaPackagePaidOrderIdempotentCredit(t *testing.T) {
	db := setupQuotaTestDB(t)
	svc := NewQuotaService(db)
	ctx := context.Background()
	user := seedQuotaTestUser(t, db, 0)

	pkg, err := svc.CreatePackage(ctx, QuotaPackageInput{
		Name: "30 次工作室包", QuotaCount: 30, Price: 129, IsActive: true, SortOrder: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	order, _, err := svc.CreateQuotaPackageOrder(ctx, user.ID, pkg.ID, "alipay")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Order{}).Where("id = ?", order.ID).Update("payment_status", "paid").Error; err != nil {
		t.Fatal(err)
	}

	// 连续调用两次（模拟支付宝回调 + 前端主动查单并发）只能入账一次
	credited1, bal1, err := svc.CreditQuotaForPaidOrder(ctx, order.ID)
	if err != nil || !credited1 || bal1 != 30 {
		t.Fatalf("first credit expected true/30, got %v/%d err=%v", credited1, bal1, err)
	}
	credited2, _, err := svc.CreditQuotaForPaidOrder(ctx, order.ID)
	if err != nil || credited2 {
		t.Fatalf("second credit expected false (idempotent), got %v err=%v", credited2, err)
	}
	gotBal, _ := svc.GetUserQuota(ctx, user.ID)
	if gotBal != 30 {
		t.Fatalf("expected final balance 30, got %d", gotBal)
	}
}

func TestPromoQuotaPackGenerateAndRedeem(t *testing.T) {
	db := setupQuotaTestDB(t)
	svc := NewPromoCodeService(db)
	ctx := context.Background()
	admin := seedQuotaTestUser(t, db, 0)
	user := seedQuotaTestUser(t, db, 2)

	codes, plain, err := svc.Generate(ctx, admin.ID, GeneratePromoCodesInput{
		CampaignName: "代理充值包",
		CodeKind:     model.PromoCodeKindQuotaPack,
		QuotaAmount:  50,
		Quantity:     3,
		MaxUses:      1,
		PerUserLimit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 3 || len(plain) != 3 {
		t.Fatalf("expected 3 generated codes, got %d/%d", len(codes), len(plain))
	}

	res, err := svc.RedeemQuotaCode(ctx, user.ID, plain[0])
	if err != nil {
		t.Fatal(err)
	}
	if res.QuotaAdded != 50 || res.PaperQuota != 52 {
		t.Fatalf("expected +50 -> 52, got +%d -> %d", res.QuotaAdded, res.PaperQuota)
	}
	// 同一张一码一用卡密不可重复兑换
	if _, err := svc.RedeemQuotaCode(ctx, user.ID, plain[0]); err == nil {
		t.Fatalf("expected duplicate redeem error")
	}
}

func TestDownloadAccessGuardUnlockWithQuotaBalance(t *testing.T) {
	db := setupQuotaTestDB(t)
	guard := NewDownloadAccessGuard(db)
	ctx := context.Background()
	user := seedQuotaTestUser(t, db, 2)

	job := model.PaperWorkflowJob{
		ID:                 uuid.New(),
		PaperID:            uuid.New(),
		UserID:             user.ID,
		CompiledTemplateID: uuid.New(),
		Status:             "ready_for_download",
		Stage:              "ready_for_download",
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}

	// 第 1 次解锁扣减 1 次
	res1, err := guard.UnlockWithQuotaBalance(ctx, job.ID, user.ID)
	if err != nil || !res1.Granted || res1.Source != model.DownloadSourceQuotaBalance {
		t.Fatalf("expected granted quota_balance, got %+v err=%v", res1, err)
	}
	// 同一 job 重复解锁必须幂等放行，不再扣第 2 次
	res2, err := guard.UnlockWithQuotaBalance(ctx, job.ID, user.ID)
	if err != nil || !res2.Granted || !res2.Idempotent {
		t.Fatalf("expected idempotent grant, got %+v err=%v", res2, err)
	}
	bal, _ := NewQuotaService(db).GetUserQuota(ctx, user.ID)
	if bal != 1 {
		t.Fatalf("expected balance 1 after idempotent single unlock, got %d", bal)
	}
}

type fakeWorkflowSvcForBatch struct {
	failNames map[string]bool
	outDir    string
	jobs      map[string]*WorkflowJobView
	jobNames  map[string]string
	mu        sync.Mutex
}

func (f *fakeWorkflowSvcForBatch) CompileTemplate(ctx context.Context, input CompileTemplateInput) (*CompiledTemplateView, error) {
	return nil, nil
}
func (f *fakeWorkflowSvcForBatch) CreatePaperJob(ctx context.Context, input CreatePaperJobInput) (*WorkflowJobView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := uuid.New()
	v := &WorkflowJobView{
		ID:                 id,
		PaperID:            uuid.New(),
		UserID:             input.UserID,
		CompiledTemplateID: uuid.New(),
		Status:             "uploaded",
		Stage:              "queued",
	}
	f.jobs[id.String()] = v
	if f.jobNames == nil {
		f.jobNames = map[string]string{}
	}
	f.jobNames[id.String()] = input.FileName
	return v, nil
}
func (f *fakeWorkflowSvcForBatch) RunJob(ctx context.Context, id string, userID uuid.UUID) (*WorkflowJobView, error) {
	f.mu.Lock()
	v := f.jobs[id]
	name := f.jobNames[id]
	f.mu.Unlock()
	if f.failNames[name] {
		return nil, os.ErrInvalid
	}
	outPath := filepath.Join(f.outDir, id+".docx")
	_ = os.WriteFile(outPath, []byte("PK-fake-docx"), 0600)
	v.Status = "verified_pass"
	v.Stage = "verified"
	v.DownloadPath = outPath
	return v, nil
}
func (f *fakeWorkflowSvcForBatch) GetJob(id string) (*WorkflowJobView, error) { return f.jobs[id], nil }
func (f *fakeWorkflowSvcForBatch) GetJobForUser(id string, userID uuid.UUID) (*WorkflowJobView, error) {
	return f.jobs[id], nil
}
func (f *fakeWorkflowSvcForBatch) GetJobDiffForUser(id string, userID uuid.UUID, opts WorkflowDiffOptions) (*WorkflowDiffPage, error) {
	return nil, nil
}
func (f *fakeWorkflowSvcForBatch) ConfirmJob(id string, userID uuid.UUID, confirmed bool) (*WorkflowJobView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.jobs[id]; ok {
		v.Confirmed = confirmed
		return v, nil
	}
	return nil, nil
}
func (f *fakeWorkflowSvcForBatch) GetTemplateProfileForReview(ctx context.Context, templateID string, userID uuid.UUID, isAdmin bool) (*TemplateProfileReviewView, error) {
	return nil, nil
}
func (f *fakeWorkflowSvcForBatch) ConfirmTemplateProfile(ctx context.Context, input ConfirmTemplateProfileInput) (*TemplateProfileReviewView, error) {
	return nil, nil
}

func TestBatchWorkflowReserveSuccessAndAutoRefund(t *testing.T) {
	db := setupQuotaTestDB(t)
	ctx := context.Background()
	user := seedQuotaTestUser(t, db, 2)
	fakeSvc := &fakeWorkflowSvcForBatch{
		failNames: map[string]bool{"bad.docx": true},
		outDir:    t.TempDir(),
		jobs:      map[string]*WorkflowJobView{},
	}
	batchSvc := NewBatchWorkflowService(db, fakeSvc)

	detail, err := batchSvc.CreateBatch(ctx, user.ID, uuid.New(), "tpl-1", "测试学校模板", []BatchUploadedFile{
		{FileName: "good.docx", FilePath: "in1.docx", FileSize: 100},
		{FileName: "bad.docx", FilePath: "in2.docx", FileSize: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 创建后立即预扣 2 次 -> 剩余 0
	balAfterReserve, _ := NewQuotaService(db).GetUserQuota(ctx, user.ID)
	if balAfterReserve != 0 {
		t.Fatalf("expected 0 after reserve, got %d", balAfterReserve)
	}

	batchSvc.ProcessBatch(ctx, detail.ID)

	after, err := batchSvc.GetBatchDetail(ctx, user.ID, detail.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != model.BatchStatusPartialFailed {
		t.Fatalf("expected partial_failed, got %s", after.Status)
	}
	if after.SuccessCount != 1 || after.FailedCount != 1 || after.RefundedQuota != 1 {
		t.Fatalf("unexpected counters: success=%d failed=%d refunded=%d", after.SuccessCount, after.FailedCount, after.RefundedQuota)
	}
	balAfterProcess, _ := NewQuotaService(db).GetUserQuota(ctx, user.ID)
	if balAfterProcess != 1 {
		t.Fatalf("expected balance 1 after auto refund of failed item, got %d", balAfterProcess)
	}

	// 验证成功项已获得 24h 有效的 batch 授权
	var grant model.DownloadGrant
	var goodJobID uuid.UUID
	for _, it := range after.Items {
		if it.OriginalFilename == "good.docx" {
			goodJobID = it.JobID
		}
	}
	if err := db.Where("job_id = ? AND user_id = ?", goodJobID, user.ID).First(&grant).Error; err != nil {
		t.Fatalf("expected batch download grant: %v", err)
	}
	if grant.Source != model.DownloadSourceBatch || grant.ExpiresAt == nil || !grant.ExpiresAt.After(time.Now().Add(23*time.Hour)) {
		t.Fatalf("unexpected batch grant: %+v", grant)
	}
}
