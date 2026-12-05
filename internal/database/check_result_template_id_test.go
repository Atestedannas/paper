package database

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestFormatTemplateIDBackfillSQLMatchesColumnType(t *testing.T) {
	if got := formatTemplateIDBackfillSQL("UUID"); got != `UPDATE format_templates SET template_id = gen_random_uuid() WHERE template_id IS NULL` {
		t.Fatalf("UUID backfill SQL = %q", got)
	}
	if got := formatTemplateIDBackfillSQL("varchar"); got != `UPDATE format_templates SET template_id = gen_random_uuid()::text WHERE template_id IS NULL` {
		t.Fatalf("VARCHAR backfill SQL = %q", got)
	}
}

func TestNormalizeCheckResultTemplateIDBackfillsAndDropsLegacyColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE check_results (id text primary key, template_id text, format_template_id text)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO check_results (id, format_template_id) VALUES ('result', 'template')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeCheckResultTemplateID(db); err != nil {
		t.Fatal(err)
	}
	var templateID string
	if err := db.Raw(`SELECT template_id FROM check_results WHERE id = 'result'`).Scan(&templateID).Error; err != nil {
		t.Fatal(err)
	}
	if templateID != "template" {
		t.Fatalf("template_id = %q", templateID)
	}
	if db.Migrator().HasColumn("check_results", "format_template_id") {
		t.Fatal("legacy format_template_id column still exists")
	}
}

func TestEnsureFormatTemplateIDVarcharSkipsNonPostgresAndNil(t *testing.T) {
	if err := ensureFormatTemplateIDVarchar(nil); err != nil {
		t.Fatalf("nil db should return nil, got %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureFormatTemplateIDVarchar(db); err != nil {
		t.Fatalf("sqlite db should skip cleanly, got %v", err)
	}
}

func openEmptyIsolatedPostgresDB(t *testing.T, prefix string) (*gorm.DB, func()) {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping PostgreSQL integration test in short mode")
	}
	dbName := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	cfg := getTestConfig()
	adminDSN := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=postgres sslmode=%s",
		cfg.Database.Host, cfg.Database.Port, cfg.Database.User, cfg.Database.Password, cfg.Database.SSLMode,
	)
	adminDB, err := gorm.Open(postgres.Open(adminDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect admin postgres: %v", err)
	}
	adminSQLDB, err := adminDB.DB()
	if err != nil {
		t.Fatalf("get admin sql.DB: %v", err)
	}
	if _, err := adminSQLDB.Exec(fmt.Sprintf("CREATE DATABASE %s", dbName)); err != nil {
		adminSQLDB.Close()
		t.Fatalf("create isolated database %s: %v", dbName, err)
	}
	testDSN := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		cfg.Database.Host, cfg.Database.Port, cfg.Database.User, cfg.Database.Password, dbName, cfg.Database.SSLMode,
	)
	testDB, err := gorm.Open(postgres.Open(testDSN), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		_, _ = adminSQLDB.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS %s", dbName))
		adminSQLDB.Close()
		t.Fatalf("connect isolated database %s: %v", dbName, err)
	}
	cleanup := func() {
		if sqlDB, err := testDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		_, _ = adminSQLDB.Exec(fmt.Sprintf(
			"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '%s' AND pid <> pg_backend_pid()", dbName,
		))
		_, _ = adminSQLDB.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS %s", dbName))
		_ = adminSQLDB.Close()
	}
	return testDB, cleanup
}

func TestPerformMigrationIdempotentOnFreshDBWithNonUUIDTemplateID(t *testing.T) {
	testDB, cleanup := openEmptyIsolatedPostgresDB(t, "test_pm_fresh")
	defer cleanup()

	oldDB := DB
	DB = testDB
	defer func() { DB = oldDB }()

	for round := 1; round <= 3; round++ {
		if err := PerformMigration(); err != nil {
			t.Fatalf("PerformMigration round #%d failed: %v", round, err)
		}
		var dataType string
		if err := testDB.Raw(`
			SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'format_templates' AND column_name = 'template_id'
		`).Scan(&dataType).Error; err != nil {
			t.Fatalf("query column type round #%d: %v", round, err)
		}
		if !strings.EqualFold(dataType, "character varying") {
			t.Fatalf("round #%d template_id data_type = %q, want character varying", round, dataType)
		}
	}

	var scnuCount int64
	if err := testDB.Raw(`SELECT count(*) FROM format_templates WHERE template_id = 'scnu_bachelor_thesis_std'`).Scan(&scnuCount).Error; err != nil {
		t.Fatalf("query scnu template: %v", err)
	}
	if scnuCount != 1 {
		t.Fatalf("expected scnu_bachelor_thesis_std row after 2nd+ PerformMigration, count = %d", scnuCount)
	}

	// 插入自定义非 UUID 业务码后再次运行 PerformMigration()，确认不会回退为 uuid 引发 22P02
	if err := testDB.Exec(`
		INSERT INTO format_templates (id, template_id, name, format_rules)
		VALUES (?, 'custom_non_uuid_tpl_2026', '自定义测试模板', '{}'::jsonb)
	`, uuid.New()).Error; err != nil {
		t.Fatalf("insert custom non-UUID template_id: %v", err)
	}
	if err := PerformMigration(); err != nil {
		t.Fatalf("PerformMigration after custom non-UUID template_id failed: %v", err)
	}
}

func TestPerformMigrationUpgradesLegacyUUIDFormatTemplates(t *testing.T) {
	testDB, cleanup := openEmptyIsolatedPostgresDB(t, "test_pm_legacy")
	defer cleanup()

	if err := testDB.Exec(`CREATE EXTENSION IF NOT EXISTS pgcrypto`).Error; err != nil {
		t.Fatalf("create extension: %v", err)
	}
	if err := testDB.Exec(`
		CREATE TABLE universities (
			id BIGSERIAL PRIMARY KEY,
			name VARCHAR(100) NOT NULL,
			abbr VARCHAR(50),
			description TEXT,
			color VARCHAR(50),
			tags JSONB,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		);
		CREATE UNIQUE INDEX idx_universities_name ON universities(name);
	`).Error; err != nil {
		t.Fatalf("create legacy universities: %v", err)
	}
	if err := testDB.Exec(`
		CREATE TABLE format_templates (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			template_id UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
			name VARCHAR(100) NOT NULL DEFAULT '',
			university_id BIGINT,
			document_type VARCHAR(50),
			subject VARCHAR(20),
			file_path VARCHAR(500),
			source VARCHAR(50) DEFAULT 'system',
			version VARCHAR(20) DEFAULT '1.0',
			is_public BOOLEAN DEFAULT true,
			is_active BOOLEAN DEFAULT true,
			format_rules JSONB NOT NULL DEFAULT '{}'::jsonb,
			parsed_from_paper_id UUID,
			parse_confidence DOUBLE PRECISION DEFAULT 0,
			usage_count INTEGER DEFAULT 0,
			success_rate DOUBLE PRECISION DEFAULT 0,
			golden_template_path VARCHAR(500),
			description TEXT,
			created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
		)
	`).Error; err != nil {
		t.Fatalf("create legacy format_templates: %v", err)
	}
	legacyID := uuid.New()
	legacyCode := uuid.New().String()
	if err := testDB.Exec(`
		INSERT INTO format_templates (id, template_id, name, format_rules)
		VALUES (?, ?::uuid, '老旧UUID模板', '{}'::jsonb)
	`, legacyID, legacyCode).Error; err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	oldDB := DB
	DB = testDB
	defer func() { DB = oldDB }()

	for round := 1; round <= 2; round++ {
		if err := PerformMigration(); err != nil {
			t.Fatalf("PerformMigration legacy round #%d failed: %v", round, err)
		}
	}

	var dataType string
	if err := testDB.Raw(`
		SELECT data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'format_templates' AND column_name = 'template_id'
	`).Scan(&dataType).Error; err != nil {
		t.Fatalf("query column type: %v", err)
	}
	if !strings.EqualFold(dataType, "character varying") {
		t.Fatalf("legacy template_id data_type = %q, want character varying", dataType)
	}

	var preserved string
	if err := testDB.Raw(`SELECT template_id FROM format_templates WHERE id = ?`, legacyID).Scan(&preserved).Error; err != nil {
		t.Fatalf("query preserved template_id: %v", err)
	}
	if preserved != legacyCode {
		t.Fatalf("preserved template_id = %q, want %q", preserved, legacyCode)
	}

	var idxCount int64
	if err := testDB.Raw(`
		SELECT count(*) FROM pg_indexes
		WHERE schemaname = current_schema() AND tablename = 'format_templates' AND indexname = 'idx_format_templates_template_id'
	`).Scan(&idxCount).Error; err != nil {
		t.Fatalf("query unique index: %v", err)
	}
	if idxCount != 1 {
		t.Fatalf("expected unique index idx_format_templates_template_id, got count = %d", idxCount)
	}
}

func TestEnsureFormatTemplateIDVarcharReturnsErrorWhenBlocked(t *testing.T) {
	testDB, cleanup := openEmptyIsolatedPostgresDB(t, "test_pm_blocked")
	defer cleanup()

	if err := testDB.Exec(`
		CREATE TABLE format_templates (
			id UUID PRIMARY KEY,
			template_id UUID NOT NULL
		);
		CREATE VIEW v_blocking_template_codes AS SELECT template_id FROM format_templates;
	`).Error; err != nil {
		t.Fatalf("setup blocking view: %v", err)
	}

	err := ensureFormatTemplateIDVarchar(testDB)
	if err == nil {
		t.Fatal("expected ensureFormatTemplateIDVarchar to return error when blocked by dependent view, got nil")
	}
}
