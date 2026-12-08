package database

import "gorm.io/gorm"

// Migration20261208AdminListPerformanceIndexes 为后台内容管理 5 个核心列表及鉴权黑名单补齐查询/排序索引。
type Migration20261208AdminListPerformanceIndexes struct{}

func (m *Migration20261208AdminListPerformanceIndexes) Name() string {
	return "20261208_admin_list_performance_indexes"
}

type indexSpec struct {
	table string
	sql   string
	drop  string
}

var adminPerformanceIndexes = []indexSpec{
	{
		table: "users",
		sql:   `CREATE INDEX IF NOT EXISTS idx_users_status_created_at ON users(status, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_users_status_created_at`,
	},
	{
		table: "orders",
		sql:   `CREATE INDEX IF NOT EXISTS idx_orders_created_at_id ON orders(created_at DESC, id DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_orders_created_at_id`,
	},
	{
		table: "orders",
		sql:   `CREATE INDEX IF NOT EXISTS idx_orders_order_status_created_at ON orders(order_status, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_orders_order_status_created_at`,
	},
	{
		table: "orders",
		sql:   `CREATE INDEX IF NOT EXISTS idx_orders_payment_status_created_at ON orders(payment_status, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_orders_payment_status_created_at`,
	},
	{
		table: "format_templates",
		sql:   `CREATE INDEX IF NOT EXISTS idx_format_templates_created_at ON format_templates(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_format_templates_created_at`,
	},
	{
		table: "format_templates",
		sql:   `CREATE INDEX IF NOT EXISTS idx_format_templates_univ_active_created ON format_templates(university_id, is_active DESC, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_format_templates_univ_active_created`,
	},
	{
		table: "format_templates",
		sql:   `CREATE INDEX IF NOT EXISTS idx_format_templates_source_active ON format_templates(source, is_active, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_format_templates_source_active`,
	},
	{
		table: "universities",
		sql:   `CREATE INDEX IF NOT EXISTS idx_universities_created_at ON universities(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_universities_created_at`,
	},
	{
		table: "papers",
		sql:   `CREATE INDEX IF NOT EXISTS idx_papers_status_created_at ON papers(status, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_papers_status_created_at`,
	},
	{
		table: "token_blacklists",
		sql:   `CREATE INDEX IF NOT EXISTS idx_token_blacklists_token_expires ON token_blacklists(token, expires_at)`,
		drop:  `DROP INDEX IF EXISTS idx_token_blacklists_token_expires`,
	},
}

func EnsureAdminListPerformanceIndexes(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	for _, spec := range adminPerformanceIndexes {
		if !db.Migrator().HasTable(spec.table) {
			continue
		}
		if err := db.Exec(spec.sql).Error; err != nil {
			return err
		}
	}
	return nil
}

func (m *Migration20261208AdminListPerformanceIndexes) Up(tx *gorm.DB) error {
	return EnsureAdminListPerformanceIndexes(tx)
}

func (m *Migration20261208AdminListPerformanceIndexes) Down(tx *gorm.DB) error {
	if tx == nil {
		return nil
	}
	for i := len(adminPerformanceIndexes) - 1; i >= 0; i-- {
		if err := tx.Exec(adminPerformanceIndexes[i].drop).Error; err != nil {
			return err
		}
	}
	return nil
}
