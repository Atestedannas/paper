package database

import (
	"log"

	"gorm.io/gorm"
)

// Migration20261019V2PaperWriteback 让 v2 闭环的产物能被 paper 层读到。
//
// 背景：v2 只写 paper_workflow_jobs，历史页与 v1 兼容接口读的是 papers 表。
// 不回写会导致 corrected_file_path 恒为空、status 永远停在 uploaded。
// 本次新增两列：
//   - papers.latest_job_id         历史页据此直接进 v2 对比页
//   - paper_workflow_jobs.result_summary_json 后端聚合的修正统计
type Migration20261019V2PaperWriteback struct{}

func (m *Migration20261019V2PaperWriteback) Name() string {
	return "20261019_v2_paper_writeback"
}

func (m *Migration20261019V2PaperWriteback) Up(tx *gorm.DB) error {
	log.Println("Adding latest_job_id to papers table")
	if err := tx.Exec(`
		ALTER TABLE papers
		ADD COLUMN IF NOT EXISTS latest_job_id uuid
	`).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS idx_papers_latest_job_id
		ON papers(latest_job_id)
	`).Error; err != nil {
		return err
	}

	log.Println("Adding result_summary_json to paper_workflow_jobs table")
	return tx.Exec(`
		ALTER TABLE paper_workflow_jobs
		ADD COLUMN IF NOT EXISTS result_summary_json jsonb NOT NULL DEFAULT '{}'::jsonb
	`).Error
}

func (m *Migration20261019V2PaperWriteback) Down(tx *gorm.DB) error {
	if err := tx.Exec(`DROP INDEX IF EXISTS idx_papers_latest_job_id`).Error; err != nil {
		return err
	}
	if err := tx.Exec(`ALTER TABLE papers DROP COLUMN IF EXISTS latest_job_id`).Error; err != nil {
		return err
	}
	return tx.Exec(`ALTER TABLE paper_workflow_jobs DROP COLUMN IF EXISTS result_summary_json`).Error
}
