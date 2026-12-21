package database

import (
	"log"

	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

// Migration20261217AddTokenVersion 为 users / refresh_tokens 增加会话版本列，
// 用于实现「后登录挤掉前登录」以及阻止旧 refresh token 续命。
// 使用 GORM Migrator 以兼容 PostgreSQL 与 SQLite；AutoMigrate 也会补齐同样的列。
type Migration20261217AddTokenVersion struct{}

func (m *Migration20261217AddTokenVersion) Name() string {
	return "20261217_add_token_version"
}

func (m *Migration20261217AddTokenVersion) Up(tx *gorm.DB) error {
	log.Println("Adding token_version columns to users and refresh_tokens")

	if !tx.Migrator().HasTable(&model.User{}) {
		return nil
	}
	if !tx.Migrator().HasColumn(&model.User{}, "TokenVersion") {
		if err := tx.Migrator().AddColumn(&model.User{}, "TokenVersion"); err != nil {
			return err
		}
	}

	if !tx.Migrator().HasTable(&model.RefreshToken{}) {
		return nil
	}
	if !tx.Migrator().HasColumn(&model.RefreshToken{}, "TokenVersion") {
		if err := tx.Migrator().AddColumn(&model.RefreshToken{}, "TokenVersion"); err != nil {
			return err
		}
	}

	return nil
}

// Down 不删除列，避免回滚后旧令牌校验出现不一致；该迁移为非破坏式。
func (m *Migration20261217AddTokenVersion) Down(tx *gorm.DB) error {
	return nil
}
