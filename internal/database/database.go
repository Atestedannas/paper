package database

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DB 全局数据库连接
var DB *gorm.DB

// InitDatabase 初始化数据库连接
func InitDatabase(config *config.Config) error {
	// 构建数据库连接字符串
	dsn := fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s client_encoding=UTF8",
		config.Database.Host,
		config.Database.Port,
		config.Database.User,
		config.Database.Password,
		config.Database.Name,
		config.Database.SSLMode,
	)

	logLevel := logger.Info
	if config.Server.Env == "production" {
		logLevel = logger.Error
	}

	var err error
	DB, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logLevel),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		return fmt.Errorf("failed to connect to database: %w", err)
	}
	if sqlDB, sqlErr := DB.DB(); sqlErr == nil {
		// 合理配置连接池，避免高并发后台列表请求频繁建连/断连
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetMaxOpenConns(30)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	}
	if err := RepairLegacyFormatTemplateConstraints(DB); err != nil {
		log.Printf("Warning: failed to repair legacy format template constraints: %v", err)
	}

	// 先运行自定义迁移脚本（在 AutoMigrate 之前）
	// err = RunMigrations()
	// if err != nil {
	// 	return fmt.Errorf("failed to run migrations: %w", err)
	// }

	// 然后自动迁移数据库表
	// err = migrateDatabase()
	// if err != nil {
	// 	return fmt.Errorf("failed to migrate database: %w", err)
	// }

	log.Println("Database connection established successfully")
	return nil
}

// PerformMigration 执行数据库迁移和初始化
func PerformMigration() error {
	log.Println("开始执行数据库迁移和初始化...")

	// 1. 先修复历史格式模板表约束与 template_id 列类型，再运行自定义迁移脚本
	if err := RepairLegacyFormatTemplateConstraints(DB); err != nil {
		return fmt.Errorf("legacy format template constraint repair failed before migrations: %w", err)
	}
	if err := ensureFormatTemplateIDVarchar(DB); err != nil {
		return fmt.Errorf("ensure format_templates.template_id varchar before migrations: %w", err)
	}

	if err := RunMigrations(); err != nil {
		return fmt.Errorf("custom migrations failed: %w", err)
	}
	if err := normalizeCheckResultTemplateID(DB); err != nil {
		return fmt.Errorf("normalize check result template id: %w", err)
	}

	// 2. 自动迁移数据库表（GORM AutoMigrate）
	if err := migrateDatabase(); err != nil {
		return fmt.Errorf("failed to migrate database: %w", err)
	}

	// 3. 插入初始数据
	if err := RepairLegacyFormatTemplateConstraints(DB); err != nil {
		return fmt.Errorf("legacy format template constraint repair failed after AutoMigrate: %w", err)
	}

	insertInitialData()

	// 4. 最终兜底检查：确保 format_templates 表有 template_id 列且为 varchar(100)
	// 这是一个强制性的修复，因为有时候 AutoMigrate 或 Versioned Migration 可能会失败或被跳过
	if DB.Migrator().HasTable("format_templates") {
		log.Println("CRITICAL FIX: Attempting to force add template_id column using raw SQL...")
		// 使用 IF NOT EXISTS (PostgreSQL 9.6+)
		if err := DB.Exec(`ALTER TABLE format_templates ADD COLUMN IF NOT EXISTS template_id VARCHAR(100)`).Error; err != nil {
			return fmt.Errorf("failed to add format_templates.template_id column: %w", err)
		}
		log.Println("SUCCESS: template_id column check/add completed.")
		if err := ensureFormatTemplateIDVarchar(DB); err != nil {
			return fmt.Errorf("failed to convert format_templates.template_id to varchar(100): %w", err)
		}
		// template_id was VARCHAR in older installations but UUID in some
		// already-migrated PostgreSQL databases. Use the matching assignment
		// expression so this last-resort backfill does not emit a type error.
		if err := backfillMissingFormatTemplateIDs(DB); err != nil {
			return fmt.Errorf("failed to backfill missing format template IDs: %w", err)
		}

		// 5. 强制删除顽固的错误外键约束
		// 即使 AutoMigrate 可能会尝试重建它，我们在这里再次删除它
		log.Println("CRITICAL FIX: Checking for and removing bad constraint 'fk_check_results_template' on 'format_templates'...")
		var count int64
		DB.Raw(`
			SELECT count(*)
			FROM pg_constraint c
			JOIN pg_class t ON c.conrelid = t.oid
			WHERE t.relname = 'format_templates' AND c.conname = 'fk_check_results_template'
		`).Scan(&count)

		if count > 0 {
			log.Println("Found bad constraint, FORCE DROPPING...")
			if err := DB.Exec(`ALTER TABLE format_templates DROP CONSTRAINT fk_check_results_template`).Error; err != nil {
				log.Printf("Failed to drop bad constraint: %v", err)
			} else {
				log.Println("Successfully dropped bad constraint.")
			}
		}
	}

	// 6. 确保智能分类器相关表存在（独立迁移，避免被前面的错误阻断）
	if err := DB.AutoMigrate(&model.ParagraphSample{}, &model.ClassifierModelState{}); err != nil {
		log.Printf("WARNING: 智能分类器表迁移失败: %v", err)
	}

	// 7. 确保 paragraph_samples 新增字段存在
	DB.Exec(`ALTER TABLE paragraph_samples ADD COLUMN IF NOT EXISTS has_originality_kw boolean DEFAULT false`)

	// 8. 确保 CMS 帖子相关表存在
	if err := DB.AutoMigrate(&model.CmsPost{}, &model.CmsReply{}); err != nil {
		log.Printf("WARNING: CMS 帖子表迁移失败: %v", err)
	}

	// 8.5 确保计费与支付设置相关表存在（防止旧库缺少 service_pricings 等表导致 500）
	if err := DB.AutoMigrate(BillingAndPaymentModels()...); err != nil {
		log.Printf("WARNING: 计费与支付表迁移失败: %v", err)
	}

	// 9. 确保后台列表与鉴权黑名单性能索引存在（兼容首次建库顺序）
	if err := EnsureAdminListPerformanceIndexes(DB); err != nil {
		log.Printf("WARNING: 后台性能索引创建失败: %v", err)
	}

	log.Println("数据库迁移和初始化完成")
	return nil
}

func normalizeCheckResultTemplateID(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&model.CheckResult{}) || !db.Migrator().HasColumn("check_results", "format_template_id") {
		return nil
	}
	if !db.Migrator().HasColumn(&model.CheckResult{}, "template_id") {
		if err := db.Migrator().AddColumn(&model.CheckResult{}, "TemplateID"); err != nil {
			return err
		}
	}
	if err := db.Exec("UPDATE check_results SET template_id = format_template_id WHERE template_id IS NULL").Error; err != nil {
		return err
	}
	return db.Exec("ALTER TABLE check_results DROP COLUMN format_template_id").Error
}

func ensureFormatTemplateIDVarchar(db *gorm.DB) error {
	if db == nil || db.Dialector == nil || !strings.EqualFold(db.Dialector.Name(), "postgres") {
		return nil
	}
	if !db.Migrator().HasTable("format_templates") {
		return nil
	}
	columnTypes, err := db.Migrator().ColumnTypes("format_templates")
	if err != nil {
		return err
	}
	var templateCol gorm.ColumnType
	for _, column := range columnTypes {
		if column.Name() == "template_id" {
			templateCol = column
			break
		}
	}
	if templateCol == nil {
		return nil
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if strings.EqualFold(templateCol.DatabaseTypeName(), "uuid") {
			if dv, ok := templateCol.DefaultValue(); ok && strings.TrimSpace(dv) != "" {
				if err := tx.Exec(`ALTER TABLE format_templates ALTER COLUMN template_id DROP DEFAULT`).Error; err != nil {
					return err
				}
			}
			if err := tx.Exec(`ALTER TABLE format_templates ALTER COLUMN template_id TYPE VARCHAR(100) USING template_id::varchar(100)`).Error; err != nil {
				return err
			}
		}

		// 将历史手写 UNIQUE 表约束收敛为 GORM uniqueIndex 约定的唯一索引，
		// 避免 AutoMigrate MigrateColumnUnique 尝试 DROP 不存在的 uni_format_templates_template_id 失败。
		var uniqueConstraints []string
		if err := tx.Raw(`
			SELECT c.conname
			FROM pg_constraint c
			JOIN pg_class t ON c.conrelid = t.oid
			JOIN pg_namespace n ON n.oid = t.relnamespace
			JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = c.conkey[1]
			WHERE n.nspname = current_schema()
			  AND t.relname = 'format_templates'
			  AND c.contype = 'u'
			  AND array_length(c.conkey, 1) = 1
			  AND a.attname = 'template_id'
		`).Scan(&uniqueConstraints).Error; err != nil {
			return err
		}
		if len(uniqueConstraints) > 0 {
			for _, name := range uniqueConstraints {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				if err := tx.Exec(fmt.Sprintf(`ALTER TABLE format_templates DROP CONSTRAINT IF EXISTS %s`, quotePostgresIdentifier(name))).Error; err != nil {
					return err
				}
			}
			if err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_format_templates_template_id ON format_templates(template_id)`).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func backfillMissingFormatTemplateIDs(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	columnTypes, err := db.Migrator().ColumnTypes("format_templates")
	if err != nil {
		return err
	}
	for _, column := range columnTypes {
		if column.Name() != "template_id" {
			continue
		}
		return db.Exec(formatTemplateIDBackfillSQL(column.DatabaseTypeName())).Error
	}
	return nil
}

func formatTemplateIDBackfillSQL(databaseType string) string {
	if strings.EqualFold(databaseType, "UUID") {
		return `UPDATE format_templates SET template_id = gen_random_uuid() WHERE template_id IS NULL`
	}
	return `UPDATE format_templates SET template_id = gen_random_uuid()::text WHERE template_id IS NULL`
}

// migrateDatabase 迁移数据库表结构（重构后的模型）
func migrateDatabase() error {
	// 自动迁移所有模型
	return DB.AutoMigrate(
		// 核心模型
		&model.User{},
		&model.TokenBlacklist{},
		&model.RefreshToken{},
		&model.University{},
		&model.FormatTemplate{},
		&model.FormatTemplateRuleRevision{},
		&model.Paper{},
		&model.CheckResult{},
		&model.FormatCorrection{},

		// 会员和支付模型
		&model.MemberLevel{},
		&model.Member{},
		&model.Order{},
		&model.PaymentRecord{},
		&model.PromoCode{},
		&model.PromoCodeGrant{},
		// 下载授权幂等凭证（同一 job 只扣一次）
		&model.DownloadGrant{},

		// 计费服务定价与支付设置审计表
		&model.ServicePricing{},
		&model.PricingPlan{},
		&model.PaymentSetting{},
		&model.PaymentCertificate{},
		&model.PaymentAuditLog{},

		// 系统设置与客服留言
		&model.SystemSetting{},
		&model.ContactMessage{},

		// RBAC 权限管理模型
		&model.Role{},
		&model.Permission{},
		&model.UserRole{},
		&model.UserPermission{},
		&model.RolePermission{},
		&model.PermissionPackage{},
		&model.PermissionPackagePermission{},

		// 数据权限模型
		&model.DataPermission{},
		&model.DataPermissionRule{},

		// ACL 行级权限模型
		&model.ResourceACL{},
		&model.ACLUser{},

		// 智能分类器（自进化段落分类系统）
		&model.ParagraphSample{},
		&model.ClassifierModelState{},

		// CMS 帖子系统
		&model.CmsPost{},
		&model.CmsReply{},
		&model.CompiledTemplate{},
		&model.PaperWorkflowJob{},
		&model.PaperWorkflowIssue{},
	)
}

// BillingAndPaymentModels 返回计费定价与支付设置相关的全量数据库模型，供迁移逻辑共用。
func BillingAndPaymentModels() []interface{} {
	return []interface{}{
		&model.ServicePricing{},
		&model.PricingPlan{},
		&model.PaymentSetting{},
		&model.PaymentCertificate{},
		&model.PaymentAuditLog{},
	}
}
