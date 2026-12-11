package database

import (
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

// Migration20261211DownloadGrantExpiry 为 download_grants 增加 expires_at 与 download_count 列。
type Migration20261211DownloadGrantExpiry struct{}

func (m *Migration20261211DownloadGrantExpiry) Name() string {
	return "20261211_download_grant_expiry"
}

func (m *Migration20261211DownloadGrantExpiry) Up(tx *gorm.DB) error {
	if !tx.Migrator().HasTable("download_grants") {
		return nil
	}
	if !tx.Migrator().HasColumn(&model.DownloadGrant{}, "expires_at") {
		if err := tx.Migrator().AddColumn(&model.DownloadGrant{}, "ExpiresAt"); err != nil {
			return err
		}
	}
	if !tx.Migrator().HasColumn(&model.DownloadGrant{}, "download_count") {
		if err := tx.Migrator().AddColumn(&model.DownloadGrant{}, "DownloadCount"); err != nil {
			return err
		}
	}
	return nil
}

func (m *Migration20261211DownloadGrantExpiry) Down(tx *gorm.DB) error {
	return nil
}
