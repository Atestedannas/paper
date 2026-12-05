package database

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func TestUpdateFormatTemplateWithAuditStoresPreviousRules(t *testing.T) {
	oldDB := DB
	t.Cleanup(func() { DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE format_templates (id TEXT PRIMARY KEY, format_rules TEXT NOT NULL, version TEXT, updated_at DATETIME)`,
		`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT NOT NULL, format_rules TEXT NOT NULL, template_version TEXT, changed_by TEXT, created_at DATETIME)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	DB = db
	template := model.FormatTemplate{ID: uuid.New(), FormatRules: `{"body":{"font":"宋体"}}`, Version: "1.0"}
	previousRules := template.FormatRules
	if err := db.Exec(`INSERT INTO format_templates (id, format_rules, version) VALUES (?, ?, ?)`, template.ID, template.FormatRules, template.Version).Error; err != nil {
		t.Fatal(err)
	}
	if err := UpdateFormatTemplateWithAudit(&template, map[string]interface{}{"format_rules": `{"body":{"font":"黑体"}}`}, nil); err != nil {
		t.Fatal(err)
	}
	var revision model.FormatTemplateRuleRevision
	if err := db.First(&revision).Error; err != nil {
		t.Fatal(err)
	}
	if revision.FormatRules != previousRules {
		t.Fatalf("revision rules = %s, want previous rules %s", revision.FormatRules, previousRules)
	}
}
