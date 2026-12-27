package database

import (
	"log"

	"gorm.io/gorm"
)

// Migration20261225ConcurrencyAndQueryIndexes 补齐列表排序/统计复合 B-Tree 索引、
// 小写邮箱表达式索引及 PostgreSQL pg_trgm GIN 模糊搜索索引。
type Migration20261225ConcurrencyAndQueryIndexes struct{}

func (m *Migration20261225ConcurrencyAndQueryIndexes) Name() string {
	return "20261225_concurrency_and_query_indexes"
}

var queryPerformanceIndexes = []indexSpec{
	{
		table: "order_appeals",
		sql:   `CREATE INDEX IF NOT EXISTS idx_order_appeals_status_created_id ON order_appeals(status, created_at DESC, id DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_order_appeals_status_created_id`,
	},
	{
		table: "order_appeals",
		sql:   `CREATE INDEX IF NOT EXISTS idx_order_appeals_user_created_id ON order_appeals(user_id, created_at DESC, id DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_order_appeals_user_created_id`,
	},
	{
		table: "payment_records",
		sql:   `CREATE INDEX IF NOT EXISTS idx_payment_records_created_at ON payment_records(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_payment_records_created_at`,
	},
	{
		table: "payment_records",
		sql:   `CREATE INDEX IF NOT EXISTS idx_payment_records_status_paytime ON payment_records(payment_status, payment_time)`,
		drop:  `DROP INDEX IF EXISTS idx_payment_records_status_paytime`,
	},
	{
		table: "payment_records",
		sql:   `CREATE INDEX IF NOT EXISTS idx_payment_records_status_created ON payment_records(payment_status, created_at)`,
		drop:  `DROP INDEX IF EXISTS idx_payment_records_status_created`,
	},
	{
		table: "check_results",
		sql:   `CREATE INDEX IF NOT EXISTS idx_check_results_created_at ON check_results(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_check_results_created_at`,
	},
	{
		table: "contact_messages",
		sql:   `CREATE INDEX IF NOT EXISTS idx_contact_messages_status_created ON contact_messages(status, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_contact_messages_status_created`,
	},
	{
		table: "contact_messages",
		sql:   `CREATE INDEX IF NOT EXISTS idx_contact_messages_created_at ON contact_messages(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_contact_messages_created_at`,
	},
	{
		table: "cms_posts",
		sql:   `CREATE INDEX IF NOT EXISTS idx_cms_posts_created_at ON cms_posts(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_cms_posts_created_at`,
	},
	{
		table: "promo_codes",
		sql:   `CREATE INDEX IF NOT EXISTS idx_promo_codes_created_at ON promo_codes(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_promo_codes_created_at`,
	},
	{
		table: "promo_code_grants",
		sql:   `CREATE INDEX IF NOT EXISTS idx_promo_code_grants_code_user ON promo_code_grants(promo_code_id, user_id)`,
		drop:  `DROP INDEX IF EXISTS idx_promo_code_grants_code_user`,
	},
	{
		table: "promo_code_grants",
		sql:   `CREATE INDEX IF NOT EXISTS idx_promo_code_grants_code_created ON promo_code_grants(promo_code_id, created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_promo_code_grants_code_created`,
	},
	{
		table: "permission_packages",
		sql:   `CREATE INDEX IF NOT EXISTS idx_permission_packages_created_at ON permission_packages(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_permission_packages_created_at`,
	},
	{
		table: "refresh_tokens",
		sql:   `CREATE INDEX IF NOT EXISTS idx_refresh_tokens_created_at ON refresh_tokens(created_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_refresh_tokens_created_at`,
	},
	{
		table: "refresh_tokens",
		sql:   `CREATE INDEX IF NOT EXISTS idx_refresh_tokens_user_revoked_exp ON refresh_tokens(user_id, revoked, expires_at)`,
		drop:  `DROP INDEX IF EXISTS idx_refresh_tokens_user_revoked_exp`,
	},
	{
		table: "orders",
		sql:   `CREATE INDEX IF NOT EXISTS idx_orders_user_paystatus_used ON orders(user_id, payment_status, used_at)`,
		drop:  `DROP INDEX IF EXISTS idx_orders_user_paystatus_used`,
	},
	{
		table: "orders",
		sql:   `CREATE INDEX IF NOT EXISTS idx_orders_expire_scan ON orders(order_status, payment_status, expired_at)`,
		drop:  `DROP INDEX IF EXISTS idx_orders_expire_scan`,
	},
	{
		table: "download_grants",
		sql:   `CREATE INDEX IF NOT EXISTS idx_download_grants_user_source ON download_grants(user_id, source)`,
		drop:  `DROP INDEX IF EXISTS idx_download_grants_user_source`,
	},
	{
		table: "format_templates",
		sql:   `CREATE INDEX IF NOT EXISTS idx_format_templates_updated_at ON format_templates(updated_at DESC)`,
		drop:  `DROP INDEX IF EXISTS idx_format_templates_updated_at`,
	},
	{
		table: "format_templates",
		sql:   `CREATE INDEX IF NOT EXISTS idx_format_templates_name ON format_templates(name)`,
		drop:  `DROP INDEX IF EXISTS idx_format_templates_name`,
	},
	{
		table: "format_templates",
		sql:   `CREATE INDEX IF NOT EXISTS idx_format_templates_version ON format_templates(version)`,
		drop:  `DROP INDEX IF EXISTS idx_format_templates_version`,
	},
	{
		table: "users",
		sql:   `CREATE INDEX IF NOT EXISTS idx_users_lower_email ON users(LOWER(email))`,
		drop:  `DROP INDEX IF EXISTS idx_users_lower_email`,
	},
}

var pgTrgmGinIndexes = []indexSpec{
	{table: "order_appeals", sql: `CREATE INDEX IF NOT EXISTS idx_order_appeals_order_no_trgm ON order_appeals USING gin (order_no gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_order_appeals_order_no_trgm`},
	{table: "order_appeals", sql: `CREATE INDEX IF NOT EXISTS idx_order_appeals_desc_trgm ON order_appeals USING gin (description gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_order_appeals_desc_trgm`},
	{table: "order_appeals", sql: `CREATE INDEX IF NOT EXISTS idx_order_appeals_contact_trgm ON order_appeals USING gin (contact_info gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_order_appeals_contact_trgm`},
	{table: "users", sql: `CREATE INDEX IF NOT EXISTS idx_users_username_trgm ON users USING gin (username gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_users_username_trgm`},
	{table: "users", sql: `CREATE INDEX IF NOT EXISTS idx_users_email_trgm ON users USING gin (email gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_users_email_trgm`},
	{table: "papers", sql: `CREATE INDEX IF NOT EXISTS idx_papers_title_trgm ON papers USING gin (title gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_papers_title_trgm`},
	{table: "papers", sql: `CREATE INDEX IF NOT EXISTS idx_papers_file_name_trgm ON papers USING gin (file_name gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_papers_file_name_trgm`},
	{table: "contact_messages", sql: `CREATE INDEX IF NOT EXISTS idx_contact_messages_name_trgm ON contact_messages USING gin (name gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_contact_messages_name_trgm`},
	{table: "contact_messages", sql: `CREATE INDEX IF NOT EXISTS idx_contact_messages_email_trgm ON contact_messages USING gin (email gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_contact_messages_email_trgm`},
	{table: "contact_messages", sql: `CREATE INDEX IF NOT EXISTS idx_contact_messages_subject_trgm ON contact_messages USING gin (subject gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_contact_messages_subject_trgm`},
	{table: "contact_messages", sql: `CREATE INDEX IF NOT EXISTS idx_contact_messages_message_trgm ON contact_messages USING gin (message gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_contact_messages_message_trgm`},
	{table: "format_templates", sql: `CREATE INDEX IF NOT EXISTS idx_format_templates_name_trgm ON format_templates USING gin (name gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_format_templates_name_trgm`},
	{table: "format_templates", sql: `CREATE INDEX IF NOT EXISTS idx_format_templates_desc_trgm ON format_templates USING gin (description gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_format_templates_desc_trgm`},
	{table: "format_templates", sql: `CREATE INDEX IF NOT EXISTS idx_format_templates_tid_trgm ON format_templates USING gin (template_id gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_format_templates_tid_trgm`},
	{table: "permission_packages", sql: `CREATE INDEX IF NOT EXISTS idx_permission_packages_name_trgm ON permission_packages USING gin (name gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_permission_packages_name_trgm`},
	{table: "permission_packages", sql: `CREATE INDEX IF NOT EXISTS idx_permission_packages_code_trgm ON permission_packages USING gin (code gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_permission_packages_code_trgm`},
	{table: "permission_packages", sql: `CREATE INDEX IF NOT EXISTS idx_permission_packages_desc_trgm ON permission_packages USING gin (description gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_permission_packages_desc_trgm`},
	{table: "promo_codes", sql: `CREATE INDEX IF NOT EXISTS idx_promo_codes_campaign_trgm ON promo_codes USING gin (campaign_name gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_promo_codes_campaign_trgm`},
	{table: "promo_codes", sql: `CREATE INDEX IF NOT EXISTS idx_promo_codes_mask_trgm ON promo_codes USING gin (code_mask gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_promo_codes_mask_trgm`},
	{table: "universities", sql: `CREATE INDEX IF NOT EXISTS idx_universities_name_trgm ON universities USING gin (name gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_universities_name_trgm`},
	{table: "universities", sql: `CREATE INDEX IF NOT EXISTS idx_universities_abbr_trgm ON universities USING gin (abbr gin_trgm_ops)`, drop: `DROP INDEX IF EXISTS idx_universities_abbr_trgm`},
}

// EnsureQueryPerformanceIndexes 幂等创建通用 B-Tree 复合索引与 PostgreSQL pg_trgm GIN 索引。
// 若 PostgreSQL 当前账号无权创建 pg_trgm 扩展，仅记录告警并跳过 GIN 索引，不影响基础索引与服务启动。
func EnsureQueryPerformanceIndexes(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	for _, spec := range queryPerformanceIndexes {
		if !db.Migrator().HasTable(spec.table) {
			continue
		}
		if err := db.Exec(spec.sql).Error; err != nil {
			return err
		}
	}

	if IsPostgres(db) {
		if err := db.Exec(`CREATE EXTENSION IF NOT EXISTS pg_trgm`).Error; err != nil {
			log.Printf("[MIGRATION] skip pg_trgm GIN indexes because extension unavailable: %v", err)
			return nil
		}
		for _, spec := range pgTrgmGinIndexes {
			if !db.Migrator().HasTable(spec.table) {
				continue
			}
			if err := db.Exec(spec.sql).Error; err != nil {
				log.Printf("[MIGRATION] warning creating pg_trgm index on %s: %v", spec.table, err)
			}
		}
	}
	return nil
}

func (m *Migration20261225ConcurrencyAndQueryIndexes) Up(tx *gorm.DB) error {
	return EnsureQueryPerformanceIndexes(tx)
}

func (m *Migration20261225ConcurrencyAndQueryIndexes) Down(tx *gorm.DB) error {
	if tx == nil {
		return nil
	}
	if IsPostgres(tx) {
		for i := len(pgTrgmGinIndexes) - 1; i >= 0; i-- {
			if err := tx.Exec(pgTrgmGinIndexes[i].drop).Error; err != nil {
				return err
			}
		}
	}
	for i := len(queryPerformanceIndexes) - 1; i >= 0; i-- {
		if err := tx.Exec(queryPerformanceIndexes[i].drop).Error; err != nil {
			return err
		}
	}
	return nil
}
