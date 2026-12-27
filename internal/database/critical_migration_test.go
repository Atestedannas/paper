package database

import (
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type stubMigration struct {
	name string
	err  error
}

func (m stubMigration) Name() string { return m.name }
func (m stubMigration) Up(tx *gorm.DB) error {
	return m.err
}
func (m stubMigration) Down(tx *gorm.DB) error { return nil }

func openCriticalMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&MigrationRecord{}); err != nil {
		t.Fatalf("migrate MigrationRecord: %v", err)
	}
	return db
}

func TestCriticalMigrationFailFastAndLegacyNonFatal(t *testing.T) {
	db := openCriticalMigrationTestDB(t)

	// 历史非关键迁移失败仅记告警，不阻断启动
	if err := runMigrationList(db, []Migration{
		stubMigration{name: "20250101_legacy_optional", err: errors.New("legacy table missing")},
	}); err != nil {
		t.Fatalf("expected legacy migration failure to be non-fatal, got: %v", err)
	}

	// 关键迁移失败必须立即返回错误（fail-fast）
	err := runMigrationList(db, []Migration{
		stubMigration{name: "20261217_add_token_version", err: errors.New("boom")},
		stubMigration{name: "20261221_admin_menus_and_appeals", err: nil},
	})
	if err == nil {
		t.Fatalf("expected critical migration failure to return error, got nil")
	}
	if !strings.Contains(err.Error(), "20261217_add_token_version") {
		t.Fatalf("expected error to mention critical migration name, got: %v", err)
	}

	// 确保后续迁移没有在 fail-fast 后继续执行
	var count int64
	if err := db.Model(&MigrationRecord{}).Where("name = ?", "20261221_admin_menus_and_appeals").Count(&count).Error; err != nil {
		t.Fatalf("count migration record: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected later migration to be skipped after fail-fast, count=%d", count)
	}
}

func TestVerifyCriticalSchemaDetectsMissingTablesAndColumns(t *testing.T) {
	db := openCriticalMigrationTestDB(t)

	// 空库应报缺失表
	if err := VerifyCriticalSchema(db); err == nil {
		t.Fatalf("expected VerifyCriticalSchema to fail on empty db")
	}

	baseDDLs := []string{
		`CREATE TABLE users (id text PRIMARY KEY)`,
		`CREATE TABLE refresh_tokens (id text PRIMARY KEY, token_version integer DEFAULT 0)`,
		`CREATE TABLE menus (id text PRIMARY KEY)`,
		`CREATE TABLE role_menus (id text PRIMARY KEY)`,
		`CREATE TABLE permissions (id text PRIMARY KEY)`,
		`CREATE TABLE role_permissions (id text PRIMARY KEY)`,
		`CREATE TABLE payment_records (id text PRIMARY KEY, refund_status text DEFAULT '')`,
	}
	for _, ddl := range baseDDLs {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}

	// 缺 order_appeals 表
	if err := VerifyCriticalSchema(db); err == nil || !strings.Contains(err.Error(), "order_appeals") {
		t.Fatalf("expected missing order_appeals error, got: %v", err)
	}
	if err := db.Exec(`CREATE TABLE order_appeals (id text PRIMARY KEY)`).Error; err != nil {
		t.Fatalf("create order_appeals: %v", err)
	}

	// 缺 users.token_version 列
	if err := VerifyCriticalSchema(db); err == nil || !strings.Contains(err.Error(), "users.token_version") {
		t.Fatalf("expected missing users.token_version error, got: %v", err)
	}
	if err := db.Exec(`ALTER TABLE users ADD COLUMN token_version integer DEFAULT 0`).Error; err != nil {
		t.Fatalf("add users.token_version: %v", err)
	}

	// 缺 payment_records.refund_no 列
	if err := VerifyCriticalSchema(db); err == nil || !strings.Contains(err.Error(), "payment_records.refund_no") {
		t.Fatalf("expected missing payment_records.refund_no error, got: %v", err)
	}
	if err := db.Exec(`ALTER TABLE payment_records ADD COLUMN refund_no text`).Error; err != nil {
		t.Fatalf("add payment_records.refund_no: %v", err)
	}

	// 全部就绪应返回 nil
	if err := VerifyCriticalSchema(db); err != nil {
		t.Fatalf("expected VerifyCriticalSchema to succeed once schema is complete, got: %v", err)
	}
}
