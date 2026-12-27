package service

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestUserMenuTreeUsesAssignedPermissions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE users (id text primary key, username text, email text, status text, role text)`,
		`CREATE TABLE roles (id text primary key, name text, description text, type text, parent_id text, code text, sort_order integer, created_at datetime, updated_at datetime)`,
		`CREATE TABLE permissions (id text primary key, name text, code text, resource_type text, method text, path text, description text, created_at datetime)`,
		`CREATE TABLE user_roles (user_id text, role_id text)`,
		`CREATE TABLE user_permissions (user_id text, permission_id text)`,
		`CREATE TABLE role_permissions (role_id text, permission_id text)`,
		`CREATE TABLE menus (id text primary key, parent_id text, name text, title text, path text, sort_order integer, menu_type text, permission text, visible boolean)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	previousDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previousDB })

	userID := uuid.New()
	permissionID := uuid.New()
	if err := db.Exec(`INSERT INTO users (id, username, email, status, role) VALUES (?, 'manager', 'manager@example.com', 'active', 'admin')`, userID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO permissions (id, name, code, resource_type, method) VALUES (?, 'Billing', 'billing:manage', 'api', '*')`, permissionID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_permissions (user_id, permission_id) VALUES (?, ?)`, userID, permissionID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO menus (id, name, title, path, sort_order, menu_type, permission, visible) VALUES
		(?, 'billing', '计费策略', '/admin/settings/billing', 1, 'menu', 'billing:manage', true),
		(?, 'payment', '支付设置', '/admin/settings/payment', 2, 'menu', 'payment:manage', true)`, uuid.New(), uuid.New()).Error; err != nil {
		t.Fatal(err)
	}

	tree, err := (&menuService{db: db}).GetUserMenuTree(userID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || tree[0].Permission != "billing:manage" {
		t.Fatalf("menu tree = %#v, want only billing:manage", tree)
	}
}

func TestAssignMenusToRoleDrivesUserMenuTreeAndSyncedPermissions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE users (id text primary key, username text, email text, status text, role text)`,
		`CREATE TABLE roles (id text primary key, name text, description text, type text, parent_id text, code text, sort_order integer, created_at datetime, updated_at datetime)`,
		`CREATE TABLE permissions (id text primary key, name text, code text unique, resource_type text, method text, path text, description text, created_at datetime)`,
		`CREATE TABLE user_roles (user_id text, role_id text, primary key (user_id, role_id))`,
		`CREATE TABLE user_permissions (user_id text, permission_id text, primary key (user_id, permission_id))`,
		`CREATE TABLE role_permissions (role_id text, permission_id text, created_at datetime, primary key (role_id, permission_id))`,
		`CREATE TABLE role_menus (role_id text, menu_id text, created_at datetime, primary key (role_id, menu_id))`,
		`CREATE TABLE menus (id text primary key, parent_id text, name text, title text, icon text, path text, component text, sort_order integer, menu_type text, permission text, visible boolean, keep_alive boolean, redirect text, meta text, created_at datetime, updated_at datetime)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	previousDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previousDB })

	userID := uuid.New()
	roleID := uuid.New()
	ordersMenuID := uuid.New()
	profileMenuID := uuid.New()
	billingMenuID := uuid.New()

	if err := db.Exec(`INSERT INTO users (id, username, email, status, role) VALUES (?, 'ops', 'ops@example.com', 'active', 'user')`, userID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO roles (id, name, code, type) VALUES (?, '网站运维', 'site_ops', 'business')`, roleID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)`, userID, roleID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO menus (id, name, title, path, sort_order, menu_type, permission, visible) VALUES
		(?, 'admin-orders', '订单管理', '/admin/orders', 1, 'menu', 'order:manage', true),
		(?, 'admin-profile', '个人设置', '/admin/settings/profile', 2, 'menu', '', true),
		(?, 'admin-billing', '计费策略', '/admin/settings/billing', 3, 'menu', 'billing:manage', true)`,
		ordersMenuID, profileMenuID, billingMenuID).Error; err != nil {
		t.Fatal(err)
	}

	svc := &menuService{db: db}
	if err := svc.AssignMenusToRole(roleID, []uuid.UUID{ordersMenuID}); err != nil {
		t.Fatalf("AssignMenusToRole failed: %v", err)
	}

	// 1. 自定义角色已分配菜单 -> 可以进入后台
	if !UserCanAccessAdmin(nil, db, userID, "user") {
		t.Fatalf("expected UserCanAccessAdmin = true for role with assigned menus")
	}

	// 2. GetUserMenuTree 严格只返回已勾选菜单，不得泄露未勾选的空权限菜单或计费菜单
	tree, err := svc.GetUserMenuTree(userID)
	if err != nil {
		t.Fatalf("GetUserMenuTree failed: %v", err)
	}
	if len(tree) != 1 || tree[0].ID != ordersMenuID {
		t.Fatalf("menu tree = %#v, want strictly only admin-orders", tree)
	}

	// 3. AssignMenusToRole 自动联动同步了 role_permissions，且 order:manage 支持 GET/PUT/DELETE
	rbac, _ := NewRBACService()
	allowed, err := rbac.HasPermission(userID, "order", "GET")
	if err != nil || !allowed {
		t.Fatalf("HasPermission(order, GET) = %v, %v; want true", allowed, err)
	}
	denied, err := rbac.HasPermission(userID, "billing", "GET")
	if err != nil || denied {
		t.Fatalf("HasPermission(billing, GET) = %v, %v; want false", denied, err)
	}

	// 4. 取消菜单分配后自动收回联动权限
	if err := svc.AssignMenusToRole(roleID, []uuid.UUID{billingMenuID}); err != nil {
		t.Fatalf("reassign menus failed: %v", err)
	}
	allowedOrder, _ := rbac.HasPermission(userID, "order", "GET")
	if allowedOrder {
		t.Fatalf("expected order permission to be revoked after unassigning orders menu")
	}
	allowedBilling, _ := rbac.HasPermission(userID, "billing", "PUT")
	if !allowedBilling {
		t.Fatalf("expected billing permission to be granted after assigning billing menu")
	}
}
