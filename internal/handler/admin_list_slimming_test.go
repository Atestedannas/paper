package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"gorm.io/gorm"
)

func TestAdminListEndpointsOmitHeavyFormatRulesAndDetailRestoresThem(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	ddls := []string{
		`CREATE TABLE universities (id INTEGER PRIMARY KEY, name TEXT, abbr TEXT, description TEXT, color TEXT, tags TEXT, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE format_templates (id TEXT PRIMARY KEY, template_id TEXT, name TEXT, university_id INTEGER, document_type TEXT, subject TEXT, file_path TEXT, golden_template_path TEXT, source TEXT, version TEXT, is_public BOOLEAN, is_active BOOLEAN, format_rules TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	database.DB = db

	docxPath := filepath.Join(t.TempDir(), "school.docx")
	if err := os.WriteFile(docxPath, []byte("docx-content"), 0600); err != nil {
		t.Fatalf("write docx: %v", err)
	}
	heavyRuleSentinel := `{"heavy_sentinel_key":"SHOULD_NOT_APPEAR_IN_LIST"}`
	templateID := uuid.New()
	db.Exec(`INSERT INTO universities (id, name, abbr, description, color, tags, created_at, updated_at) VALUES (1, '重庆大学', 'CQU', '', '#1890ff', '[]', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	db.Exec(`INSERT INTO format_templates (id, template_id, name, university_id, document_type, subject, file_path, source, version, is_public, is_active, format_rules, description, created_at, updated_at) VALUES (?, 'cqu_ug', '重庆大学本科模板', 1, '本科论文', '工科', ?, 'system', '1.0', 1, 1, ?, 'desc', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		templateID, docxPath, heavyRuleSentinel)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "super_admin")
		c.Next()
	})
	univHandler := NewAdminUniversityHandler()
	tmplHandler := NewAdminTemplateHandler()
	r.GET("/api/v1/admin/universities", univHandler.GetUniversities)
	r.GET("/api/v1/admin/universities/:id", univHandler.GetUniversity)
	r.GET("/api/v1/admin/templates", tmplHandler.GetTemplates)

	// 1. 高校列表不能返回超大 format_rules 和冗余 templates
	univListRec := httptest.NewRecorder()
	r.ServeHTTP(univListRec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/universities?page=1&page_size=20", nil))
	if univListRec.Code != http.StatusOK {
		t.Fatalf("GetUniversities status=%d body=%s", univListRec.Code, univListRec.Body.String())
	}
	univListBody := univListRec.Body.String()
	if strings.Contains(univListBody, "SHOULD_NOT_APPEAR_IN_LIST") {
		t.Fatalf("GetUniversities leaked heavy format_rules in list response: %s", univListBody)
	}
	if !strings.Contains(univListBody, "重庆大学") || !strings.Contains(univListBody, "本科论文") {
		t.Fatalf("GetUniversities missing expected lightweight fields: %s", univListBody)
	}

	// 2. 高校详情必须按需返回完整 format_requirements 和 docx_template_url
	univDetailRec := httptest.NewRecorder()
	r.ServeHTTP(univDetailRec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/universities/1", nil))
	if univDetailRec.Code != http.StatusOK {
		t.Fatalf("GetUniversity status=%d body=%s", univDetailRec.Code, univDetailRec.Body.String())
	}
	univDetailBody := univDetailRec.Body.String()
	if !strings.Contains(univDetailBody, "SHOULD_NOT_APPEAR_IN_LIST") {
		t.Fatalf("GetUniversity missing format_requirements: %s", univDetailBody)
	}
	if !strings.Contains(univDetailBody, "/api/v1/admin/universities/1/template-file?type=docx") {
		t.Fatalf("GetUniversity missing docx_template_url: %s", univDetailBody)
	}

	// 3. 模板库列表不能返回 format_rules 和冗余 templates 字段
	tmplListRec := httptest.NewRecorder()
	r.ServeHTTP(tmplListRec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/templates?page=1&page_size=20", nil))
	if tmplListRec.Code != http.StatusOK {
		t.Fatalf("GetTemplates status=%d body=%s", tmplListRec.Code, tmplListRec.Body.String())
	}
	tmplListBody := tmplListRec.Body.String()
	if strings.Contains(tmplListBody, "SHOULD_NOT_APPEAR_IN_LIST") || strings.Contains(tmplListBody, `"templates":`) {
		t.Fatalf("GetTemplates leaked heavy format_rules or templates array: %s", tmplListBody)
	}
	if !strings.Contains(tmplListBody, "重庆大学本科模板") {
		t.Fatalf("GetTemplates missing expected item name: %s", tmplListBody)
	}
}
