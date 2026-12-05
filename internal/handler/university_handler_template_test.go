package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"gorm.io/gorm"
)

func universityTemplateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE universities (
		id integer PRIMARY KEY AUTOINCREMENT, name text, abbr text, description text,
		color text, tags text, created_at datetime, updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (
		id text PRIMARY KEY, template_id text, name text, university_id integer,
		document_type text, subject text, file_path text, source text, version text,
		is_public integer, is_active integer, owner_user_id text, format_rules text,
		parsed_from_paper_id text, parse_confidence real, usage_count integer,
		success_rate real, golden_template_path text, description text,
		created_at datetime, updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	database.DB = db
	return db
}

func TestGetUniversitiesKeepsEachSchoolBoundToItsOwnTemplate(t *testing.T) {
	db := universityTemplateTestDB(t)

	if err := db.Exec(`INSERT INTO universities (id, name, tags) VALUES
		(1, '重庆工程学院', '[]'), (2, '重庆人文科技学院', '[]')`).Error; err != nil {
		t.Fatal(err)
	}
	engineeringTemplateID := uuid.New()
	humanitiesTemplateID := uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, name, university_id, document_type, is_active, is_public, format_rules, updated_at)
		VALUES (?, ?, '工程学院模板', 1, '本科论文', 1, 1, '{}', '2026-07-23'),
		       (?, ?, '人文科技学院模板', 2, '本科论文', 1, 1, '{}', '2026-07-23')`,
		engineeringTemplateID, uuid.NewString(), humanitiesTemplateID, uuid.NewString()).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/universities", NewUniversityHandler().GetUniversities)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/universities", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}

	var payload struct {
		Data struct {
			Items []struct {
				Name       string    `json:"name"`
				TemplateID uuid.UUID `json:"template_id"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	got := map[string]uuid.UUID{}
	for _, item := range payload.Data.Items {
		got[item.Name] = item.TemplateID
	}
	if got["重庆工程学院"] != engineeringTemplateID {
		t.Fatalf("engineering template = %s, want %s", got["重庆工程学院"], engineeringTemplateID)
	}
	if got["重庆人文科技学院"] != humanitiesTemplateID {
		t.Fatalf("humanities template = %s, want %s", got["重庆人文科技学院"], humanitiesTemplateID)
	}
}

func TestPublicUniversityDiscoveryAndRulesExcludeStudentOwnedTemplates(t *testing.T) {
	db := universityTemplateTestDB(t)
	if err := db.Exec(`INSERT INTO universities (id, name, tags) VALUES
		(1, 'Public graduate fallback', '[]'), (2, 'Public undergraduate', '[]'),
		(3, 'Private only', '[]')`).Error; err != nil {
		t.Fatal(err)
	}
	ownerID := uuid.NewString()
	officialGraduate, officialUndergraduate := uuid.New(), uuid.New()
	privateIDs := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, name, university_id, document_type, is_active, is_public, owner_user_id, format_rules, updated_at)
		VALUES (?, ?, 'Official graduate', 1, '硕士论文', 1, 1, NULL, '{"origin":"official"}', '2026-01-01'),
		       (?, ?, 'Official undergraduate', 2, '本科论文', 1, 1, NULL, '{"origin":"official"}', '2026-01-01'),
		       (?, ?, 'Private newer undergraduate', 1, '本科论文', 1, 1, ?, '{"origin":"private-secret"}', '2030-01-01'),
		       (?, ?, 'Private newer undergraduate', 2, '本科论文', 1, 1, ?, '{"origin":"private-secret"}', '2030-01-01'),
		       (?, ?, 'Private only', 3, '本科论文', 1, 0, ?, '{"origin":"private-secret"}', '2030-01-01')`,
		officialGraduate, uuid.NewString(), officialUndergraduate, uuid.NewString(),
		privateIDs[0], uuid.NewString(), ownerID, privateIDs[1], uuid.NewString(), ownerID,
		privateIDs[2], uuid.NewString(), ownerID).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewUniversityHandler()
	router.GET("/universities", handler.GetUniversities)
	router.GET("/universities/:id/template", handler.DownloadTemplate)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/universities", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GetUniversities(public) status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	var payload struct {
		Data struct {
			Items []struct {
				ID         int64      `json:"id"`
				TemplateID *uuid.UUID `json:"template_id"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	want := map[int64]*uuid.UUID{1: &officialGraduate, 2: &officialUndergraduate, 3: nil}
	if len(payload.Data.Items) != len(want) {
		t.Fatalf("GetUniversities(public).Items count = %d, want %d", len(payload.Data.Items), len(want))
	}
	for _, item := range payload.Data.Items {
		expected, ok := want[item.ID]
		if !ok || expected == nil && item.TemplateID != nil || expected != nil && (item.TemplateID == nil || *item.TemplateID != *expected) {
			t.Errorf("GetUniversities(school=%d).TemplateID = %v, want %v", item.ID, item.TemplateID, expected)
		}
	}
	for _, privateID := range privateIDs {
		if strings.Contains(response.Body.String(), privateID.String()) {
			t.Errorf("GetUniversities(public) exposed private template %s", privateID)
		}
	}
	for _, path := range []string{"/universities/1/template", "/universities/2/template", "/universities/3/template"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		expected := http.StatusOK
		if path == "/universities/3/template" {
			expected = http.StatusNotFound
		}
		if response.Code != expected {
			t.Errorf("DownloadTemplate(%q) status = %d, want %d; body=%s", path, response.Code, expected, response.Body.String())
		}
		if strings.Contains(response.Body.String(), "private-secret") {
			t.Errorf("DownloadTemplate(%q) exposed private format rules", path)
		}
		if expected == http.StatusOK && !strings.Contains(response.Body.String(), "official") {
			t.Errorf("DownloadTemplate(%q) body = %s, want official format rules", path, response.Body.String())
		}
	}
}
