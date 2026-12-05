package database

import (
	"log"

	"gorm.io/gorm"
)

// Migration20261019DownloadGrants 创建下载授权表。
//
// (job_id, user_id) 唯一索引是整套计费的核心不变式：
// 同一个 job 对同一个用户只扣一次，重复下载幂等放行。
type Migration20261019DownloadGrants struct{}

func (m *Migration20261019DownloadGrants) Name() string {
	return "20261019_download_grants"
}

func (m *Migration20261019DownloadGrants) Up(tx *gorm.DB) error {
	log.Println("Creating download_grants table")
	if err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS download_grants (
			id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			job_id uuid NOT NULL,
			user_id uuid NOT NULL,
			paper_id uuid NOT NULL,
			source varchar(32) NOT NULL,
			ref_id uuid,
			created_at timestamptz DEFAULT CURRENT_TIMESTAMP
		)
	`).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_download_grants_job_user
		ON download_grants(job_id, user_id)
	`).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS idx_download_grants_paper_id
		ON download_grants(paper_id)
	`).Error; err != nil {
		return err
	}
	return tx.Exec(`
		CREATE INDEX IF NOT EXISTS idx_download_grants_user_id
		ON download_grants(user_id)
	`).Error
}

func (m *Migration20261019DownloadGrants) Down(tx *gorm.DB) error {
	return tx.Exec(`DROP TABLE IF EXISTS download_grants`).Error
}
