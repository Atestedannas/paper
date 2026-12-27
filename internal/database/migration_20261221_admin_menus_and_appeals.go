package database

import (
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type standardAdminMenuSeed struct {
	Name       string
	Title      string
	Icon       string
	Path       string
	Component  string
	SortOrder  int
	Permission string
}

var standardAdminMenus = []standardAdminMenuSeed{
	{Name: "admin-dashboard", Title: "管理员控制台", Icon: "House", Path: "/admin/dashboard", Component: "admin/AdminDashboardView.vue", SortOrder: 1, Permission: "system:stats:view"},
	{Name: "admin-users", Title: "用户管理", Icon: "User", Path: "/admin/users", Component: "admin/UserManagementView.vue", SortOrder: 10, Permission: "user:list"},
	{Name: "admin-papers", Title: "论文管理", Icon: "Reading", Path: "/admin/papers", Component: "admin/PaperManagementView.vue", SortOrder: 20, Permission: "paper:list"},
	{Name: "admin-paper-format", Title: "论文格式管理", Icon: "EditPen", Path: "/admin/papers/format", Component: "admin/PaperFormatView.vue", SortOrder: 30, Permission: "paper:format:manage"},
	{Name: "admin-templates", Title: "模板规范库", Icon: "Reading", Path: "/admin/templates", Component: "admin/templates/TemplateLibraryView.vue", SortOrder: 35, Permission: "template:manage"},
	{Name: "admin-orders", Title: "订单管理", Icon: "ShoppingCart", Path: "/admin/orders", Component: "admin/OrderManagementView.vue", SortOrder: 40, Permission: "order:list"},
	{Name: "admin-order-appeals", Title: "订单申诉", Icon: "ChatDotRound", Path: "/admin/order-appeals", Component: "admin/OrderAppealsView.vue", SortOrder: 42, Permission: "order:manage"},
	{Name: "admin-stats", Title: "系统统计", Icon: "DataAnalysis", Path: "/admin/stats", Component: "admin/SystemStatsView.vue", SortOrder: 50, Permission: "system:stats:view"},
	{Name: "admin-settings-billing", Title: "计费策略", Icon: "Money", Path: "/admin/settings/billing", Component: "admin/settings/BillingSettingsView.vue", SortOrder: 60, Permission: "billing:manage"},
	{Name: "admin-promo-codes", Title: "推广卡密", Icon: "Ticket", Path: "/admin/promo-codes", Component: "admin/PromoCodeManagementView.vue", SortOrder: 65, Permission: "promo-code:manage"},
	{Name: "admin-settings-profile", Title: "个人设置", Icon: "UserFilled", Path: "/admin/settings/profile", Component: "admin/settings/ProfileSettingsView.vue", SortOrder: 70, Permission: ""},
	{Name: "admin-settings-logs", Title: "操作日志", Icon: "Timer", Path: "/admin/settings/logs", Component: "admin/settings/OperationLogsView.vue", SortOrder: 80, Permission: "system:logs:view"},
	{Name: "admin-settings-payment", Title: "支付设置", Icon: "Setting", Path: "/admin/settings/payment", Component: "admin/settings/PaymentSettingsView.vue", SortOrder: 90, Permission: "payment:manage"},
	{Name: "admin-settings-system", Title: "系统配置", Icon: "Setting", Path: "/admin/settings/system", Component: "admin/settings/SystemSettingsView.vue", SortOrder: 95, Permission: "system:config:update"},
	{Name: "admin-support-contact", Title: "客服联系方式", Icon: "QuestionFilled", Path: "/admin/settings/support-contact", Component: "admin/SupportContactView.vue", SortOrder: 100, Permission: "support:manage"},
	{Name: "admin-contact-messages", Title: "在线留言", Icon: "ChatDotRound", Path: "/admin/contact-messages", Component: "admin/ContactMessagesView.vue", SortOrder: 102, Permission: "support:manage"},
	{Name: "admin-help", Title: "帮助中心", Icon: "QuestionFilled", Path: "/admin/help", Component: "admin/HelpCenterView.vue", SortOrder: 105, Permission: ""},
	{Name: "admin-roles", Title: "角色权限", Icon: "Key", Path: "/admin/settings/roles", Component: "admin/settings/RoleManagementView.vue", SortOrder: 110, Permission: "rbac:role:manage"},
	{Name: "admin-permissions", Title: "权限管理", Icon: "Key", Path: "/admin/settings/permissions", Component: "admin/settings/PermissionManagementView.vue", SortOrder: 115, Permission: "rbac:permission:manage"},
	{Name: "admin-permission-packages", Title: "权限包", Icon: "Box", Path: "/admin/settings/permission-packages", Component: "admin/settings/PermissionPackageView.vue", SortOrder: 120, Permission: "rbac:permission:manage"},
	{Name: "admin-menus", Title: "菜单管理", Icon: "Menu", Path: "/admin/menus", Component: "admin/MenuManagementView.vue", SortOrder: 130, Permission: "system:menu:manage"},
}

// Migration20261221AdminMenusAndAppeals 确保 order_appeals 表与完整标准后台菜单/权限记录存在（不预置新角色）。
type Migration20261221AdminMenusAndAppeals struct{}

func (m *Migration20261221AdminMenusAndAppeals) Name() string {
	return "20261221_admin_menus_and_appeals"
}

func (m *Migration20261221AdminMenusAndAppeals) Up(tx *gorm.DB) error {
	log.Println("Ensuring standard admin menus, permissions and order_appeals table")
	if err := EnsureStandardAdminMenus(tx); err != nil {
		return err
	}
	return nil
}

func (m *Migration20261221AdminMenusAndAppeals) Down(tx *gorm.DB) error {
	return nil
}

// EnsureStandardAdminMenus 幂等确保 21 个标准后台菜单及对应权限记录存在。
// 只补齐缺失项，不覆盖管理员已自定义的菜单名称，也不预置任何业务角色。
func EnsureStandardAdminMenus(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	if err := db.AutoMigrate(&model.Menu{}, &model.RoleMenu{}, &model.Permission{}, &model.RolePermission{}, &model.OrderAppeal{}); err != nil {
		return err
	}
	// 建部分唯一索引前先幂等去重历史重复的活跃申诉，避免老库升级阻断启动
	if err := dedupeActiveOrderAppeals(db); err != nil {
		return err
	}
	// 部分唯一索引：防止并发提交产生同一订单多条进行中申诉（兼容 PostgreSQL 与 SQLite）
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_order_appeals_active_unique ON order_appeals (order_id, user_id) WHERE status IN ('pending', 'processing')`).Error; err != nil {
		return err
	}

	for _, seed := range standardAdminMenus {
		var existing model.Menu
		err := db.Where("name = ? OR path = ?", seed.Name, seed.Path).First(&existing).Error
		if err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			menu := model.Menu{
				ID:         uuid.New(),
				Name:       seed.Name,
				Title:      seed.Title,
				Icon:       seed.Icon,
				Path:       seed.Path,
				Component:  seed.Component,
				SortOrder:  seed.SortOrder,
				MenuType:   "menu",
				Permission: seed.Permission,
				Visible:    true,
			}
			if createErr := db.Create(&menu).Error; createErr != nil {
				return createErr
			}
		} else if existing.Permission == "" && seed.Permission != "" {
			_ = db.Model(&existing).Update("permission", seed.Permission).Error
		}

		if code := strings.TrimSpace(seed.Permission); code != "" {
			perm := model.Permission{
				ID:           uuid.New(),
				Name:         seed.Title,
				Code:         code,
				ResourceType: "api",
				Method:       "*",
				Path:         seed.Path,
				Description:  "标准后台菜单关联权限",
			}
			if err := db.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "code"}},
				DoNothing: true,
			}).Create(&perm).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// dedupeActiveOrderAppeals 保留每组 (order_id, user_id) 最新一条进行中申诉，
// 将其余历史重复记录标记为 rejected，确保后续建立部分唯一索引幂等安全。
func dedupeActiveOrderAppeals(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&model.OrderAppeal{}) {
		return nil
	}
	type activeAppealRow struct {
		ID      uuid.UUID `gorm:"column:id"`
		OrderID uuid.UUID `gorm:"column:order_id"`
		UserID  uuid.UUID `gorm:"column:user_id"`
	}
	var rows []activeAppealRow
	if err := db.Model(&model.OrderAppeal{}).
		Select("id, order_id, user_id").
		Where("status IN ?", []string{"pending", "processing"}).
		Order("order_id ASC, user_id ASC, created_at DESC, id DESC").
		Find(&rows).Error; err != nil {
		return err
	}
	type key struct {
		orderID uuid.UUID
		userID  uuid.UUID
	}
	seen := make(map[key]struct{}, len(rows))
	var duplicateIDs []uuid.UUID
	for _, row := range rows {
		k := key{orderID: row.OrderID, userID: row.UserID}
		if _, exists := seen[k]; exists {
			duplicateIDs = append(duplicateIDs, row.ID)
			continue
		}
		seen[k] = struct{}{}
	}
	if len(duplicateIDs) == 0 {
		return nil
	}
	log.Printf("[MIGRATION] deduping %d duplicate active order_appeals before creating unique index", len(duplicateIDs))
	now := time.Now()
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&model.OrderAppeal{}).
			Where("id IN ?", duplicateIDs).
			Updates(map[string]interface{}{
				"status":      "rejected",
				"admin_reply": "系统升级自动去重：同订单存在更新的进行中申诉",
				"handled_at":  now,
				"updated_at":  now,
			}).Error
	})
}
