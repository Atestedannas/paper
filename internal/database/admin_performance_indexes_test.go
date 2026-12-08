package database

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestEnsureAdminListPerformanceIndexesIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	ddls := []string{
		`CREATE TABLE users (id TEXT PRIMARY KEY, status TEXT, created_at DATETIME)`,
		`CREATE TABLE orders (id TEXT PRIMARY KEY, order_status TEXT, payment_status TEXT, created_at DATETIME)`,
		`CREATE TABLE format_templates (id TEXT PRIMARY KEY, university_id INTEGER, is_active BOOLEAN, source TEXT, created_at DATETIME)`,
		`CREATE TABLE universities (id INTEGER PRIMARY KEY, name TEXT, created_at DATETIME)`,
		`CREATE TABLE papers (id TEXT PRIMARY KEY, status TEXT, created_at DATETIME)`,
		`CREATE TABLE token_blacklists (id TEXT PRIMARY KEY, token TEXT, expires_at DATETIME)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	m := &Migration20261208AdminListPerformanceIndexes{}
	if err := m.Up(db); err != nil {
		t.Fatalf("first migration up failed: %v", err)
	}
	if err := m.Up(db); err != nil {
		t.Fatalf("second migration up failed (not idempotent): %v", err)
	}

	expectedIndexes := []string{
		"idx_users_status_created_at",
		"idx_orders_created_at_id",
		"idx_orders_order_status_created_at",
		"idx_orders_payment_status_created_at",
		"idx_format_templates_created_at",
		"idx_format_templates_univ_active_created",
		"idx_format_templates_source_active",
		"idx_universities_created_at",
		"idx_papers_status_created_at",
		"idx_token_blacklists_token_expires",
	}
	for _, idxName := range expectedIndexes {
		var count int64
		if err := db.Raw(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idxName).Scan(&count).Error; err != nil {
			t.Fatalf("query index %s: %v", idxName, err)
		}
		if count != 1 {
			t.Fatalf("expected index %s to exist, count=%d", idxName, count)
		}
	}
}
