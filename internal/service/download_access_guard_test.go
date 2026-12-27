package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 下载授权是整套计费的唯一入口，这里覆盖每一条通路和幂等语义。

func openGuardTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// 手写建表：模型用了 gen_random_uuid() 和 jsonb，sqlite 不支持 AutoMigrate。
	schema := []string{
		`CREATE TABLE users (
			id text PRIMARY KEY, username text, email text, password_hash text,
			full_name text, avatar text, status text, role text,
			token_version integer DEFAULT 0,
			free_checks integer DEFAULT 0, paper_quota integer DEFAULT 0, is_free_user integer DEFAULT 0,
			wechat_open_id text, alipay_open_id text,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE papers (
			id text PRIMARY KEY, user_id text, title text, description text,
			file_path text, file_name text, file_size integer, file_type text,
			selected_template_id text, corrected_file_path text, latest_job_id text,
			parsed_info text, auto_detected_templates text, status text,
			deleted_at datetime, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE paper_workflow_jobs (
			id text PRIMARY KEY, paper_id text, user_id text, compiled_template_id text,
			status text, stage text, download_path text, verify_result_json text,
			result_summary_json text, confirmed integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE download_grants (
			id text PRIMARY KEY, job_id text NOT NULL, user_id text NOT NULL,
			paper_id text NOT NULL, source text NOT NULL, ref_id text,
			expires_at datetime, download_count integer DEFAULT 0, created_at datetime,
			UNIQUE(job_id, user_id)
		)`,
		`CREATE TABLE promo_codes (
			id text PRIMARY KEY, campaign_name text NOT NULL, code_hash text UNIQUE NOT NULL,
			code_mask text NOT NULL, code_kind text DEFAULT 'single_grant', quota_amount integer DEFAULT 0, service_type text NOT NULL, max_uses integer NOT NULL,
			used_count integer DEFAULT 0 NOT NULL, per_user_limit integer DEFAULT 1 NOT NULL,
			expires_at datetime, is_active integer DEFAULT 1 NOT NULL, created_by text NOT NULL,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE system_settings (
			id integer PRIMARY KEY AUTOINCREMENT, key text UNIQUE, value text,
			description text, is_secret integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE orders (
			id text PRIMARY KEY, user_id text, member_level_id text, order_no text,
			total_amount real, payment_method text, payment_status text, order_status text,
			service_type text, paper_id text, quota_package_id text, used_at datetime, expired_at datetime,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE member_levels (
			id text PRIMARY KEY, name text, features text, max_checks integer DEFAULT 0,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE members (
			id text PRIMARY KEY, user_id text, member_level_id text, status text,
			total_checks integer DEFAULT 0, start_date datetime, end_date datetime,
			created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE promo_code_grants (
			id text PRIMARY KEY, promo_code_id text, user_id text, service_type text,
			status text, paper_id text, expires_at datetime,
			created_at datetime, consumed_at datetime
		)`,
	}
	for _, stmt := range schema {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v\n%s", err, stmt)
		}
	}
	return db
}

func seedJobAndUser(t *testing.T, db *gorm.DB, role string, freeChecks int) (model.PaperWorkflowJob, model.User) {
	t.Helper()
	user := model.User{ID: uuid.New(), Username: "u-" + uuid.New().String()[:8], Role: role, FreeChecks: freeChecks}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	// GORM 的 default:2 标签会把零值替换成默认值，必须显式回写，
	// 否则「freeChecks=0」的测试用例实际上会拿到 2 次额度。
	if err := db.Model(&model.User{}).Where("id = ?", user.ID).
		UpdateColumn("free_checks", freeChecks).Error; err != nil {
		t.Fatalf("pin free_checks: %v", err)
	}
	user.FreeChecks = freeChecks
	paper := model.Paper{ID: uuid.New(), UserID: user.ID, Title: "p", FilePath: "f.docx", FileName: "f.docx", FileSize: 1, FileType: "docx"}
	if err := db.Create(&paper).Error; err != nil {
		t.Fatalf("create paper: %v", err)
	}
	job := model.PaperWorkflowJob{
		ID: uuid.New(), PaperID: paper.ID, UserID: user.ID, CompiledTemplateID: uuid.New(),
		Status: "verified_pass", Stage: "verified", DownloadPath: "out/final.docx",
		VerifyResultJSON: "{}", ResultSummaryJSON: "{}",
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	return job, user
}

func setDownloadPrice(t *testing.T, db *gorm.DB, price float64) {
	t.Helper()
	value := "{\"paper_download\":" + formatFloat(price) + ",\"is_check_free\":false}"
	setting := model.SystemSetting{Key: SettingPaymentConfig, Value: value}
	if err := db.Create(&setting).Error; err != nil {
		t.Fatalf("seed payment config: %v", err)
	}
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func TestDownloadAccessGuardAdminIsFree(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "admin", 0)

	result, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if !result.Granted {
		t.Fatal("admin must be granted")
	}
	if result.Source != model.DownloadSourceAdmin {
		t.Fatalf("Source = %q, want admin", result.Source)
	}
}

func TestDownloadAccessGuardDeniesWhenNoChannelAvailable(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "user", 0)

	result, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if result.Granted {
		t.Fatal("must deny when no free channel and no payment")
	}
	if result.Price != 19.9 {
		t.Fatalf("Price = %v, want 19.9", result.Price)
	}
}

// 免费额度：复用 user.free_checks，扣一次减一。
func TestDownloadAccessGuardConsumesFreeChecks(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "user", 2)

	guard := NewDownloadAccessGuard(db)
	result, err := guard.Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if !result.Granted || result.Source != model.DownloadSourceFreeQuota {
		t.Fatalf("result = %+v, want granted via free_quota", result)
	}

	var after model.User
	if err := db.First(&after, "id = ?", user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if after.FreeChecks != 1 {
		t.Fatalf("free_checks = %d, want 1", after.FreeChecks)
	}
}

// 幂等：同一个 job 下载多次只扣一次。
func TestDownloadAccessGuardIsIdempotentPerJob(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "user", 5)

	guard := NewDownloadAccessGuard(db)
	first, err := guard.Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("first Authorize: %v", err)
	}
	if !first.Granted || first.Idempotent {
		t.Fatalf("first = %+v, want granted and not idempotent", first)
	}

	for i := 0; i < 3; i++ {
		again, err := guard.Authorize(context.Background(), job.ID, user.ID)
		if err != nil {
			t.Fatalf("repeat Authorize: %v", err)
		}
		if !again.Granted || !again.Idempotent {
			t.Fatalf("repeat #%d = %+v, want granted and idempotent", i, again)
		}
	}

	var after model.User
	if err := db.First(&after, "id = ?", user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if after.FreeChecks != 4 {
		t.Fatalf("free_checks = %d, want 4 (only one charge for four downloads)", after.FreeChecks)
	}
}

// 服务整体免费时，任何登录用户都能下载。
func TestDownloadAccessGuardFreeServiceGrantsEveryone(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 0)
	job, user := seedJobAndUser(t, db, "user", 0)

	result, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if !result.Granted || result.Source != model.DownloadSourceFreeService {
		t.Fatalf("result = %+v, want granted via free_service", result)
	}
}

// 免费额度耗尽后必须转为收费。
func TestDownloadAccessGuardDeniesAfterFreeChecksExhausted(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job1, user := seedJobAndUser(t, db, "user", 1)

	guard := NewDownloadAccessGuard(db)
	first, err := guard.Authorize(context.Background(), job1.ID, user.ID)
	if err != nil || !first.Granted {
		t.Fatalf("first download should use free quota: %+v err=%v", first, err)
	}

	paper2 := model.Paper{ID: uuid.New(), UserID: user.ID, Title: "p2", FilePath: "f2.docx", FileName: "f2.docx", FileSize: 1, FileType: "docx"}
	if err := db.Create(&paper2).Error; err != nil {
		t.Fatalf("create paper2: %v", err)
	}
	job2 := model.PaperWorkflowJob{
		ID: uuid.New(), PaperID: paper2.ID, UserID: user.ID, CompiledTemplateID: uuid.New(),
		Status: "verified_pass", Stage: "verified", DownloadPath: "out/final2.docx",
		VerifyResultJSON: "{}", ResultSummaryJSON: "{}",
	}
	if err := db.Create(&job2).Error; err != nil {
		t.Fatalf("create job2: %v", err)
	}

	second, err := guard.Authorize(context.Background(), job2.ID, user.ID)
	if err != nil {
		t.Fatalf("second Authorize: %v", err)
	}
	if second.Granted {
		t.Fatal("must deny once free quota is exhausted")
	}
	if second.Price != 19.9 {
		t.Fatalf("Price = %v, want 19.9", second.Price)
	}
}

// 已支付订单可以解锁下载，且只能被消费一次。
func TestDownloadAccessGuardConsumesPaidOrderOnce(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "user", 0)

	order := model.Order{
		ID: uuid.New(), UserID: user.ID, OrderNo: "NO-" + uuid.New().String()[:8],
		TotalAmount: 19.9, PaymentMethod: "wechat", PaymentStatus: "paid",
		OrderStatus: "completed", ServiceType: "paper_download",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}

	guard := NewDownloadAccessGuard(db)
	result, err := guard.Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if !result.Granted || result.Source != model.DownloadSourceOrder {
		t.Fatalf("result = %+v, want granted via order", result)
	}

	var used model.Order
	if err := db.First(&used, "id = ?", order.ID).Error; err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if used.UsedAt == nil {
		t.Fatal("order must be marked used after granting access")
	}
}

// 别人的 job 不能下载（归属校验先于计费）。
func TestDownloadAccessGuardRejectsForeignJob(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, _ := seedJobAndUser(t, db, "user", 5)
	other := model.User{ID: uuid.New(), Username: "other-" + uuid.New().String()[:8], Role: "user", FreeChecks: 5}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other user: %v", err)
	}

	_, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, other.ID)
	if err == nil {
		t.Fatal("expected error for foreign job")
	}
}

func TestDownloadAccessGuardPromoGrantUnlocksDownload(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	job, user := seedJobAndUser(t, db, "user", 0)

	grant := model.PromoCodeGrant{
		ID: uuid.New(), PromoCodeID: uuid.New(), UserID: user.ID,
		ServiceType: "paper_download", Status: model.PromoGrantAvailable,
	}
	if err := db.Create(&grant).Error; err != nil {
		t.Fatalf("create grant: %v", err)
	}

	result, err := NewDownloadAccessGuard(db).AuthorizeWithPromoGrant(context.Background(), job.ID, user.ID, grant.ID)
	if err != nil {
		t.Fatalf("AuthorizeWithPromoGrant: %v", err)
	}
	if !result.Granted || result.Source != model.DownloadSourcePromo {
		t.Fatalf("result = %+v, want granted via promo", result)
	}

	var after model.PromoCodeGrant
	if err := db.First(&after, "id = ?", grant.ID).Error; err != nil {
		t.Fatalf("reload grant: %v", err)
	}
	if after.Status != model.PromoGrantConsumed {
		t.Fatalf("grant status = %q, want consumed", after.Status)
	}
}

func TestValidPromoServiceAcceptsPaperDownload(t *testing.T) {
	if !validPromoService("paper_download") {
		t.Fatal("paper_download must be a valid promo service")
	}
	if !validPromoService("check_and_fix") {
		t.Fatal("check_and_fix must remain valid")
	}
	if validPromoService("unknown") {
		t.Fatal("unknown service must be rejected")
	}
}

func TestIntFromSettingValue(t *testing.T) {
	cases := map[string]int{
		"5":   5,
		"\"5\"": 5,
		"":    0,
		"abc": 0,
		"10":  10,
		" 3 ": 3,
	}
	for raw, want := range cases {
		if got := intFromSettingValue(raw); got != want {
			t.Errorf("intFromSettingValue(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestDownloadAccessGuardSupportsCaseInsensitiveAdminAndRBACRoles(t *testing.T) {
	db := openGuardTestDB(t)
	setDownloadPrice(t, db, 19.9)
	if err := db.Exec(`CREATE TABLE roles (id text PRIMARY KEY, name text, description text, type text, parent_id text, code text, sort_order integer DEFAULT 0, created_at datetime, updated_at datetime)`).Error; err != nil {
		t.Fatalf("create roles: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user_roles (user_id text NOT NULL, role_id text NOT NULL, created_at datetime, PRIMARY KEY (user_id, role_id))`).Error; err != nil {
		t.Fatalf("create user_roles: %v", err)
	}

	// 1. 主表角色大小写/空白：SUPER_ADMIN / " Super_Admin " / " ADMIN "
	for _, rawRole := range []string{"SUPER_ADMIN", " Super_Admin ", " ADMIN "} {
		job, user := seedJobAndUser(t, db, rawRole, 0)
		res, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
		if err != nil {
			t.Fatalf("Authorize(%q): %v", rawRole, err)
		}
		if !res.Granted || res.Source != model.DownloadSourceAdmin {
			t.Fatalf("Authorize(%q) = %+v, want granted via admin", rawRole, res)
		}
	}

	// 2. 主表为 user，但通过 RBAC user_roles 授予 super_admin / ADMIN
	for _, rbacCode := range []string{"super_admin", "SUPER_ADMIN", "admin"} {
		job, user := seedJobAndUser(t, db, "user", 0)
		roleID := uuid.New()
		if err := db.Exec(`INSERT INTO roles (id, name, code) VALUES (?, ?, ?)`, roleID.String(), "role-"+roleID.String()[:8], rbacCode).Error; err != nil {
			t.Fatalf("insert role: %v", err)
		}
		if err := db.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, user.ID.String(), roleID.String()).Error; err != nil {
			t.Fatalf("insert user_role: %v", err)
		}
		res, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
		if err != nil {
			t.Fatalf("Authorize(rbac=%q): %v", rbacCode, err)
		}
		if !res.Granted || res.Source != model.DownloadSourceAdmin {
			t.Fatalf("Authorize(rbac=%q) = %+v, want granted via admin", rbacCode, res)
		}
	}

	// 3. 主表为 user 且 RBAC 为 reviewer 时仍需支付
	job, user := seedJobAndUser(t, db, "user", 0)
	reviewerRoleID := uuid.New()
	if err := db.Exec(`INSERT INTO roles (id, name, code) VALUES (?, ?, ?)`, reviewerRoleID.String(), "reviewer-role", "reviewer").Error; err != nil {
		t.Fatalf("insert reviewer role: %v", err)
	}
	if err := db.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, user.ID.String(), reviewerRoleID.String()).Error; err != nil {
		t.Fatalf("insert reviewer user_role: %v", err)
	}
	res, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize(reviewer): %v", err)
	}
	if res.Granted {
		t.Fatalf("expected non-admin reviewer without quota/order to be denied, got %+v", res)
	}
}

func TestDownloadAccessGuardStringPrice(t *testing.T) {
	db := openGuardTestDB(t)
	if err := db.Create(&model.SystemSetting{
		Key:   SettingPaymentConfig,
		Value: `{"paper_download":"19.9","is_check_free":false}`,
	}).Error; err != nil {
		t.Fatalf("seed string price: %v", err)
	}
	job, user := seedJobAndUser(t, db, "user", 0)
	res, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if res.Granted || res.Price != 19.9 {
		t.Fatalf("expected Granted=false Price=19.9 for string price, got %+v", res)
	}

	// json.Number 兼容
	if p, ok := parseSettingFloat(json.Number("29.5")); !ok || p != 29.5 {
		t.Fatalf("parseSettingFloat(json.Number) = (%v, %t), want (29.5, true)", p, ok)
	}

	// 字符串 "0" 应判定为整体免费
	if err := db.Model(&model.SystemSetting{}).Where("key = ?", SettingPaymentConfig).
		Update("value", `{"paper_download":"0","is_check_free":false}`).Error; err != nil {
		t.Fatalf("update string price to 0: %v", err)
	}
	resFree, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
	if err != nil {
		t.Fatalf("Authorize(free string): %v", err)
	}
	if !resFree.Granted || resFree.Source != model.DownloadSourceFreeService {
		t.Fatalf("expected free_service for string \"0\", got %+v", resFree)
	}
}

func TestDownloadAccessGuardRollsBackQuotaOnGrantFailure(t *testing.T) {
	t.Run("free_quota rolls back on download_grants insert failure", func(t *testing.T) {
		db := openGuardTestDB(t)
		setDownloadPrice(t, db, 19.9)
		job, user := seedJobAndUser(t, db, "user", 2)
		if err := db.Exec(`CREATE TRIGGER fail_download_grant BEFORE INSERT ON download_grants BEGIN SELECT RAISE(ABORT, 'simulated grant failure'); END;`).Error; err != nil {
			t.Fatalf("create trigger: %v", err)
		}

		res, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
		if err == nil || !strings.Contains(err.Error(), "simulated grant failure") {
			t.Fatalf("expected simulated grant failure, got res=%+v err=%v", res, err)
		}
		var after model.User
		if err := db.First(&after, "id = ?", user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if after.FreeChecks != 2 {
			t.Fatalf("free_checks leaked on grant failure: got %d, want 2", after.FreeChecks)
		}
	})

	t.Run("member total_checks rolls back on download_grants insert failure", func(t *testing.T) {
		db := openGuardTestDB(t)
		setDownloadPrice(t, db, 19.9)
		job, user := seedJobAndUser(t, db, "user", 0)
		levelID := uuid.New()
		memberID := uuid.New()
		if err := db.Exec(`INSERT INTO member_levels (id, name, features, max_checks) VALUES (?, 'VIP', '{"paper_download":true}', 10)`, levelID.String()).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO members (id, user_id, member_level_id, status, total_checks, start_date, end_date) VALUES (?, ?, ?, 'active', 1, ?, ?)`,
			memberID.String(), user.ID.String(), levelID.String(), time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour),
		).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`CREATE TRIGGER fail_download_grant BEFORE INSERT ON download_grants BEGIN SELECT RAISE(ABORT, 'simulated grant failure'); END;`).Error; err != nil {
			t.Fatal(err)
		}

		_, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
		if err == nil || !strings.Contains(err.Error(), "simulated grant failure") {
			t.Fatalf("expected simulated grant failure, got err=%v", err)
		}
		var totalChecks int
		if err := db.Raw(`SELECT total_checks FROM members WHERE id = ?`, memberID.String()).Scan(&totalChecks).Error; err != nil {
			t.Fatal(err)
		}
		if totalChecks != 1 {
			t.Fatalf("member total_checks leaked on grant failure: got %d, want 1", totalChecks)
		}
	})

	t.Run("order claim rolls back on download_grants insert failure", func(t *testing.T) {
		db := openGuardTestDB(t)
		setDownloadPrice(t, db, 19.9)
		job, user := seedJobAndUser(t, db, "user", 0)
		order := model.Order{
			ID: uuid.New(), UserID: user.ID, OrderNo: "ORD-RB-" + uuid.New().String()[:6],
			TotalAmount: 19.9, PaymentMethod: "wechat", PaymentStatus: "paid",
			OrderStatus: "completed", ServiceType: "paper_download",
		}
		if err := db.Create(&order).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`CREATE TRIGGER fail_download_grant BEFORE INSERT ON download_grants BEGIN SELECT RAISE(ABORT, 'simulated grant failure'); END;`).Error; err != nil {
			t.Fatal(err)
		}

		_, err := NewDownloadAccessGuard(db).Authorize(context.Background(), job.ID, user.ID)
		if err == nil || !strings.Contains(err.Error(), "simulated grant failure") {
			t.Fatalf("expected simulated grant failure, got err=%v", err)
		}
		var reloaded model.Order
		if err := db.First(&reloaded, "id = ?", order.ID).Error; err != nil {
			t.Fatal(err)
		}
		if reloaded.UsedAt != nil || reloaded.PaperID != nil {
			t.Fatalf("order claim leaked on grant failure: used_at=%v paper_id=%v", reloaded.UsedAt, reloaded.PaperID)
		}
	})

	t.Run("promo grant consume rolls back on download_grants insert failure", func(t *testing.T) {
		db := openGuardTestDB(t)
		setDownloadPrice(t, db, 19.9)
		job, user := seedJobAndUser(t, db, "user", 0)
		grant := model.PromoCodeGrant{
			ID: uuid.New(), PromoCodeID: uuid.New(), UserID: user.ID,
			ServiceType: "paper_download", Status: model.PromoGrantAvailable,
		}
		if err := db.Create(&grant).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`CREATE TRIGGER fail_download_grant BEFORE INSERT ON download_grants BEGIN SELECT RAISE(ABORT, 'simulated grant failure'); END;`).Error; err != nil {
			t.Fatal(err)
		}

		_, err := NewDownloadAccessGuard(db).AuthorizeWithPromoGrant(context.Background(), job.ID, user.ID, grant.ID)
		if err == nil || !strings.Contains(err.Error(), "simulated grant failure") {
			t.Fatalf("expected simulated grant failure, got err=%v", err)
		}
		var reloaded model.PromoCodeGrant
		if err := db.First(&reloaded, "id = ?", grant.ID).Error; err != nil {
			t.Fatal(err)
		}
		if reloaded.Status != model.PromoGrantAvailable || reloaded.ConsumedAt != nil {
			t.Fatalf("promo grant leaked on grant failure: status=%q consumed_at=%v", reloaded.Status, reloaded.ConsumedAt)
		}
	})
}
