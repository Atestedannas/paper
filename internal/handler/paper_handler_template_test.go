package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/service"
	"gorm.io/gorm"
)

func TestUploadTemplateTextResponseIncludesUniversityForFrontend(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := createUploadTemplateTestTables(db); err != nil {
		t.Fatalf("create test tables: %v", err)
	}
	database.DB = db

	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := &PaperHandler{formatParserService: service.NewFormatParserService()}
	router.POST("/api/paper/upload-template", authenticatedTemplateTestUser, h.UploadTemplate)

	form := url.Values{}
	form.Set("format_text", "body text")
	form.Set("university_name", "Chongqing Engineering College")

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/paper/upload-template", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var body struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got := body.Data["university_name"]; got != "Chongqing Engineering College" {
		t.Fatalf("data.university_name = %#v, want %q", got, "Chongqing Engineering College")
	}
	if _, ok := body.Data["university"].(map[string]interface{}); !ok {
		t.Fatalf("data.university missing or wrong type: %#v", body.Data["university"])
	}
	quality, ok := body.Data["parse_quality"].(map[string]interface{})
	if !ok || quality["ai_used"] != false {
		t.Fatalf("data.parse_quality = %#v, want local fallback metadata", body.Data["parse_quality"])
	}

	var stored string
	if err := db.Raw("SELECT format_rules FROM format_templates LIMIT 1").Scan(&stored).Error; err != nil {
		t.Fatalf("read stored format rules: %v", err)
	}
	if strings.HasPrefix(stored, `"{`) {
		t.Fatalf("format_rules was JSON-encoded twice: %s", stored)
	}
}

func TestUploadTemplateDescriptionDOCXPersistsFileAndDatabasePaths(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := createUploadTemplateTestTables(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (
		id TEXT PRIMARY KEY, format_template_id TEXT NOT NULL, format_rules TEXT NOT NULL,
		template_version TEXT, changed_by TEXT, created_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	database.DB = db
	templateID := uuid.New()
	if err := db.Exec(`INSERT INTO universities (id, name, abbr, tags) VALUES (1, ?, ?, '[]')`,
		"重庆工程学院", "重庆工程学院").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, name, university_id, document_type, subject, is_active, is_public, format_rules)
		VALUES (?, ?, ?, 1, ?, ?, 1, 1, '{}')`,
		templateID, "cqie-undergraduate", "重庆工程学院本科论文格式标准", "本科论文", "综合").Error; err != nil {
		t.Fatal(err)
	}

	var docx bytes.Buffer
	docxWriter := zip.NewWriter(&docx)
	for name, content := range map[string]string{
		"[Content_Types].xml":          `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":                  `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":            `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>重庆工程学院本科论文格式要求：正文宋体小四号，1.5倍行距。</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`,
	} {
		entry, createErr := docxWriter.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write([]byte(content)); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := docxWriter.Close(); err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range map[string]string{
		"parse_mode":      "description",
		"university_name": "重庆工程学院",
		"document_type":   "本科论文",
		"subject":         "综合",
	} {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("file", "school-template.docx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(docx.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := &PaperHandler{formatParserService: service.NewFormatParserService()}
	router.POST("/api/paper/upload-template", authenticatedTemplateTestUser, h.UploadTemplate)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/paper/upload-template", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	var response struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.ID == templateID || response.Data.ID == uuid.Nil {
		t.Fatalf("uploaded template ID = %s, want new private ID different from %s", response.Data.ID, templateID)
	}

	var stored struct {
		FilePath           string
		GoldenTemplatePath string
	}
	if err := db.Raw("SELECT file_path, golden_template_path FROM format_templates WHERE id = ?", response.Data.ID).Scan(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.FilePath == "" || stored.FilePath != stored.GoldenTemplatePath {
		t.Fatalf("stored paths = %#v, want identical non-empty paths", stored)
	}
	if filepath.Base(stored.FilePath) != "template.docx" {
		t.Fatalf("stored path = %q, want stable template.docx", stored.FilePath)
	}
	if filepath.Base(filepath.Dir(stored.FilePath)) != response.Data.ID.String() {
		t.Fatalf("stored path = %q, want uploaded template ID directory %s", stored.FilePath, response.Data.ID)
	}
	if _, err := os.Stat(stored.FilePath); err != nil {
		t.Fatalf("persisted template missing after request completed: %v", err)
	}
}

func TestParseFormatRequirementsUsesDetailedParser(t *testing.T) {
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := createUploadTemplateTestTables(db); err != nil {
		t.Fatalf("create test tables: %v", err)
	}
	database.DB = db

	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := &PaperHandler{formatParserService: service.NewFormatParserService()}
	router.POST("/api/paper/parse-format-requirements", h.ParseFormatRequirements)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/paper/parse-format-requirements",
		strings.NewReader(`{"format_text":"重庆工程学院本科论文格式要求：正文宋体，小四号，1.5倍行距。"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	var body struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	quality, ok := body.Data["parse_quality"].(map[string]interface{})
	if !ok || quality["ai_used"] != false {
		t.Fatalf("parse_quality = %#v", body.Data["parse_quality"])
	}
	if _, ok := body.Data["format_requirements"].(map[string]interface{}); !ok {
		t.Fatalf("format_requirements = %#v", body.Data["format_requirements"])
	}

	var confidence float64
	if err := db.Raw("SELECT parse_confidence FROM format_templates LIMIT 1").Scan(&confidence).Error; err != nil {
		t.Fatalf("read parse confidence: %v", err)
	}
	if confidence != 0.6 {
		t.Fatalf("parse_confidence = %v, want 0.6 local fallback score", confidence)
	}
}

func createUploadTemplateTestTables(db *gorm.DB) error {
	if err := db.Exec(`
		CREATE TABLE universities (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT,
			abbr TEXT,
			description TEXT,
			color TEXT,
			tags TEXT,
			created_at DATETIME,
			updated_at DATETIME
		)
	`).Error; err != nil {
		return err
	}
	return db.Exec(`
		CREATE TABLE format_templates (
			id TEXT PRIMARY KEY DEFAULT '00000000-0000-0000-0000-000000000000',
			owner_user_id TEXT,
			template_id TEXT,
			name TEXT,
			university_id INTEGER,
			document_type TEXT,
			subject TEXT,
			file_path TEXT,
			source TEXT,
			version TEXT,
			is_public INTEGER,
			is_active INTEGER,
			format_rules TEXT,
			parsed_from_paper_id TEXT,
			parse_confidence REAL,
			usage_count INTEGER,
			success_rate REAL,
			golden_template_path TEXT,
			description TEXT,
			created_at DATETIME,
			updated_at DATETIME
		)
	`).Error
}

func authenticatedTemplateTestUser(c *gin.Context) {
	c.Set("user_id", uuid.MustParse("20261104-0000-4000-8000-00000000000a"))
	c.Set("role", "user")
}
