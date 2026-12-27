package database

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestEnsureQueryPerformanceIndexesIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	ddls := []string{
		`CREATE TABLE order_appeals (id TEXT PRIMARY KEY, status TEXT, user_id TEXT, created_at DATETIME)`,
		`CREATE TABLE payment_records (id TEXT PRIMARY KEY, payment_status TEXT, payment_time DATETIME, created_at DATETIME)`,
		`CREATE TABLE check_results (id TEXT PRIMARY KEY, created_at DATETIME)`,
		`CREATE TABLE contact_messages (id TEXT PRIMARY KEY, status TEXT, created_at DATETIME)`,
		`CREATE TABLE cms_posts (id TEXT PRIMARY KEY, created_at DATETIME)`,
		`CREATE TABLE promo_codes (id TEXT PRIMARY KEY, created_at DATETIME)`,
		`CREATE TABLE promo_code_grants (id TEXT PRIMARY KEY, promo_code_id TEXT, user_id TEXT, created_at DATETIME)`,
		`CREATE TABLE permission_packages (id TEXT PRIMARY KEY, created_at DATETIME)`,
		`CREATE TABLE refresh_tokens (id TEXT PRIMARY KEY, user_id TEXT, revoked BOOLEAN, expires_at DATETIME, created_at DATETIME)`,
		`CREATE TABLE orders (id TEXT PRIMARY KEY, user_id TEXT, order_status TEXT, payment_status TEXT, used_at DATETIME, expired_at DATETIME)`,
		`CREATE TABLE download_grants (id TEXT PRIMARY KEY, user_id TEXT, source TEXT)`,
		`CREATE TABLE format_templates (id TEXT PRIMARY KEY, name TEXT, version TEXT, updated_at DATETIME)`,
		`CREATE TABLE users (id TEXT PRIMARY KEY, email TEXT)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	m := &Migration20261225ConcurrencyAndQueryIndexes{}
	if err := m.Up(db); err != nil {
		t.Fatalf("first up failed: %v", err)
	}
	if err := m.Up(db); err != nil {
		t.Fatalf("second up failed (not idempotent): %v", err)
	}

	for _, idxName := range []string{
		"idx_order_appeals_status_created_id",
		"idx_order_appeals_user_created_id",
		"idx_payment_records_created_at",
		"idx_payment_records_status_paytime",
		"idx_payment_records_status_created",
		"idx_check_results_created_at",
		"idx_contact_messages_status_created",
		"idx_contact_messages_created_at",
		"idx_cms_posts_created_at",
		"idx_promo_codes_created_at",
		"idx_promo_code_grants_code_user",
		"idx_promo_code_grants_code_created",
		"idx_permission_packages_created_at",
		"idx_refresh_tokens_created_at",
		"idx_refresh_tokens_user_revoked_exp",
		"idx_orders_user_paystatus_used",
		"idx_orders_expire_scan",
		"idx_download_grants_user_source",
		"idx_format_templates_updated_at",
		"idx_format_templates_name",
		"idx_format_templates_version",
		"idx_users_lower_email",
	} {
		var count int64
		if err := db.Raw(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idxName).Scan(&count).Error; err != nil {
			t.Fatalf("query index %s: %v", idxName, err)
		}
		if count != 1 {
			t.Fatalf("expected index %s to exist, count=%d", idxName, count)
		}
	}

	if err := m.Down(db); err != nil {
		t.Fatalf("down failed: %v", err)
	}
}

func TestDedupeActiveOrderAppealsBeforeUniqueIndex(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE order_appeals (
		id TEXT PRIMARY KEY,
		order_id TEXT NOT NULL,
		order_no TEXT NOT NULL,
		user_id TEXT NOT NULL,
		job_id TEXT,
		paper_id TEXT,
		reason_type TEXT NOT NULL DEFAULT 'paid_download_failed',
		description TEXT NOT NULL,
		contact_info TEXT,
		status TEXT NOT NULL DEFAULT 'pending',
		admin_reply TEXT,
		handled_by TEXT,
		handled_at DATETIME,
		reissued_grant_at DATETIME,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create order_appeals: %v", err)
	}

	orderID := uuid.New()
	userID := uuid.New()
	olderID := uuid.New()
	newerID := uuid.New()
	base := time.Now().Add(-time.Hour)
	for _, row := range []model.OrderAppeal{
		{ID: olderID, OrderID: orderID, OrderNo: "ORD1", UserID: userID, Description: "old", Status: "pending", CreatedAt: base, UpdatedAt: base},
		{ID: newerID, OrderID: orderID, OrderNo: "ORD1", UserID: userID, Description: "new", Status: "processing", CreatedAt: base.Add(10 * time.Minute), UpdatedAt: base.Add(10 * time.Minute)},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("insert appeal: %v", err)
		}
	}

	// 验证去重 + 创建部分唯一索引（避免 SQLite AutoMigrate 解析 PostgreSQL gen_random_uuid() 默认值）
	if err := dedupeActiveOrderAppeals(db); err != nil {
		t.Fatalf("dedupeActiveOrderAppeals failed: %v", err)
	}
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_order_appeals_active_unique ON order_appeals (order_id, user_id) WHERE status IN ('pending', 'processing')`).Error; err != nil {
		t.Fatalf("create partial unique index failed: %v", err)
	}

	var older, newer model.OrderAppeal
	if err := db.First(&older, "id = ?", olderID).Error; err != nil {
		t.Fatalf("load older: %v", err)
	}
	if err := db.First(&newer, "id = ?", newerID).Error; err != nil {
		t.Fatalf("load newer: %v", err)
	}
	if older.Status != "rejected" {
		t.Fatalf("expected older duplicate appeal to be rejected, got %s", older.Status)
	}
	if newer.Status != "processing" {
		t.Fatalf("expected newest appeal to remain processing, got %s", newer.Status)
	}

	// 验证部分唯一索引已生效：再插入同 (order_id, user_id) 活跃申诉应报唯一冲突。
	dup := model.OrderAppeal{ID: uuid.New(), OrderID: orderID, OrderNo: "ORD1", UserID: userID, Description: "dup", Status: "pending"}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatalf("expected unique index violation on duplicate active appeal")
	}
}

func TestBuildMultiColSearchSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	cond, args := BuildMultiColSearch(db, []string{"name", "email"}, "  TeSt ")
	if cond != "(LOWER(name) LIKE ? OR LOWER(email) LIKE ?)" {
		t.Fatalf("unexpected sqlite cond: %s", cond)
	}
	if len(args) != 2 || args[0] != "%test%" || args[1] != "%test%" {
		t.Fatalf("unexpected args: %v", args)
	}
}
