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
