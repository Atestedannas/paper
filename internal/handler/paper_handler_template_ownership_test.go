package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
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
	"github.com/paper-format-checker/backend/internal/middleware"
	"github.com/paper-format-checker/backend/internal/service"
	"gorm.io/gorm"
)

func TestStudentTemplateUploadsCreatePrivateImmutableVersions(t *testing.T) {
	for _, mode := range []string{"sample", "description"} {
		t.Run(mode, func(t *testing.T) {
			t.Chdir(t.TempDir())
			previous := database.DB
			t.Cleanup(func() { database.DB = previous })
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := createUploadTemplateTestTables(db); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
				t.Fatal(err)
			}
			database.DB = db
			if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'回归大学','回归大学','官方描述','[]')`).Error; err != nil {
				t.Fatal(err)
			}
			officialID := uuid.New()
			officialBytes := []byte("official bytes must remain unchanged")
			officialPath := filepath.Join("uploads", "official.docx")
			if err := os.MkdirAll("uploads", 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(officialPath, officialBytes, 0644); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`INSERT INTO format_templates (id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,golden_template_path) VALUES (?,?,?,1,'本科论文','综合',1,1,?,?,?)`, officialID, "official", "官方模板", `{"official":true}`, officialPath, officialPath).Error; err != nil {
				t.Fatal(err)
			}
			gin.SetMode(gin.TestMode)
			router := gin.New()
			h := &PaperHandler{formatParserService: service.NewFormatParserService()}
			router.POST("/api/paper/upload-template", func(c *gin.Context) {
				c.Set("user_id", uuid.MustParse(c.GetHeader("X-Test-User")))
				c.Set("role", "user")
			}, h.UploadTemplate)
			userA, userB := uuid.New(), uuid.New()
			seen := map[uuid.UUID][]byte{}
			paths := map[uuid.UUID]string{}
			for i, actor := range []uuid.UUID{userA, userB, userA} {
				content := templateUploadDOCX(t, []string{"24", "28", "32"}[i])
				var body bytes.Buffer
				writer := multipart.NewWriter(&body)
				for key, value := range map[string]string{"parse_mode": mode, "university_name": "回归大学", "document_type": "本科论文", "subject": "综合", "description": "学生描述不得覆盖官方描述"} {
					if err := writer.WriteField(key, value); err != nil {
						t.Fatal(err)
					}
				}
				part, err := writer.CreateFormFile("file", "school.docx")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write(content); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPost, "/api/paper/upload-template", &body)
				req.Header.Set("Content-Type", writer.FormDataContentType())
				req.Header.Set("X-Test-User", actor.String())
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusCreated {
					t.Fatalf("UploadTemplate(mode=%q,user=%s) status = %d, want %d; body=%s", mode, actor, rec.Code, http.StatusCreated, rec.Body.String())
				}
				var response struct {
					Data struct {
						ID uuid.UUID `json:"id"`
					} `json:"data"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				id := response.Data.ID
				if id == uuid.Nil || id == officialID {
					t.Fatalf("UploadTemplate(%q) returned ID = %s, want a new private UUID different from %s", mode, id, officialID)
				}
				if _, exists := seen[id]; exists {
					t.Fatalf("UploadTemplate(%q) reused ID %s, want immutable version per upload", mode, id)
				}
				var stored struct {
					OwnerUserID        uuid.UUID
					IsPublic           bool
					FilePath           string
					GoldenTemplatePath string
				}
				if err := db.Table("format_templates").Select("owner_user_id,is_public,file_path,golden_template_path").Where("id = ?", id).Scan(&stored).Error; err != nil {
					t.Fatal(err)
				}
				if stored.OwnerUserID != actor || stored.IsPublic {
					t.Errorf("UploadTemplate(%q) owner/public = %s/%t, want %s/false", mode, stored.OwnerUserID, stored.IsPublic, actor)
				}
				if !strings.HasPrefix(filepath.ToSlash(stored.FilePath), "private/template_uploads/"+id.String()+"/") || stored.FilePath != stored.GoldenTemplatePath {
					t.Errorf("UploadTemplate(%q) paths = %q/%q, want matching private immutable path", mode, stored.FilePath, stored.GoldenTemplatePath)
				}
				seen[id], paths[id] = content, stored.FilePath
				for priorID, want := range seen {
					got, err := os.ReadFile(paths[priorID])
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, want) {
						t.Errorf("UploadTemplate(%q) altered version %s after upload by %s", mode, priorID, actor)
					}
				}
			}
			var official struct {
				FormatRules, FilePath, GoldenTemplatePath string
				IsPublic                                  bool
			}
			if err := db.Table("format_templates").Where("id = ?", officialID).Scan(&official).Error; err != nil {
				t.Fatal(err)
			}
			if official.FormatRules != `{"official":true}` || official.FilePath != officialPath || official.GoldenTemplatePath != officialPath || !official.IsPublic {
				t.Errorf("UploadTemplate(%q) changed official metadata: %#v", mode, official)
			}
			got, err := os.ReadFile(officialPath)
			if err != nil || !bytes.Equal(got, officialBytes) {
				t.Errorf("UploadTemplate(%q) official bytes/error = %q/%v, want unchanged %q", mode, got, err, officialBytes)
			}
			var description string
			if err := db.Raw("SELECT description FROM universities WHERE id = 1").Scan(&description).Error; err != nil {
				t.Fatal(err)
			}
			if description != "官方描述" {
				t.Errorf("UploadTemplate(%q) university description = %q, want official description unchanged", mode, description)
			}
		})
	}
}

func TestUploadTemplateRejectsMissingActorBeforeProcessing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := &PaperHandler{}
	router.POST("/api/paper/upload-template", h.UploadTemplate)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/paper/upload-template", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("UploadTemplate(no actor) status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestCatalogueTemplateImportPublishesOnlyThroughProtectedRoute(t *testing.T) {
	for _, tc := range []struct {
		name, route, role string
		wantStatus        int
		wantPublic        bool
	}{
		{name: "admin catalogue import", route: "/api/v1/templates/import", role: "admin", wantStatus: http.StatusCreated, wantPublic: true},
		{name: "student upload cannot publish", route: "/api/paper/upload-template", role: "user", wantStatus: http.StatusCreated},
		{name: "admin student path stays private", route: "/api/paper/upload-template", role: "admin", wantStatus: http.StatusCreated},
		{name: "student cannot use admin route", route: "/api/v1/templates/import", role: "user", wantStatus: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			previous := database.DB
			t.Cleanup(func() { database.DB = previous })
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := createUploadTemplateTestTables(db); err != nil {
				t.Fatal(err)
			}
			database.DB = db
			actor := uuid.New()
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("user_id", actor); c.Set("role", tc.role) })
			h := &PaperHandler{formatParserService: service.NewFormatParserService()}
			router.POST("/api/paper/upload-template", h.UploadTemplate)
			admin := router.Group("/api/v1/templates", middleware.AdminMiddleware())
			admin.POST("/import", h.ImportTemplate)
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			for key, value := range map[string]string{"university_name": "回归大学", "parse_mode": "sample", "is_public": "true", "publish_to_catalogue": "true", "paper.template.catalogue-import": "true"} {
				if err := writer.WriteField(key, value); err != nil {
					t.Fatal(err)
				}
			}
			content := templateUploadDOCX(t, "24")
			part, err := writer.CreateFormFile("file", "school.docx")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(content); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, tc.route, &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("UploadTemplate(route=%q,role=%q) status = %d, want %d; body=%s", tc.route, tc.role, rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusCreated {
				return
			}
			var response struct {
				Data struct {
					ID uuid.UUID `json:"id"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var stored struct {
				OwnerUserID *uuid.UUID
				IsPublic    bool
				FilePath    string
			}
			if err := db.Table("format_templates").Where("id = ?", response.Data.ID).Scan(&stored).Error; err != nil {
				t.Fatal(err)
			}
			if stored.IsPublic != tc.wantPublic {
				t.Errorf("UploadTemplate(route=%q,role=%q) public = %t, want %t", tc.route, tc.role, stored.IsPublic, tc.wantPublic)
			}
			prefix := "private/template_uploads/"
			if tc.wantPublic {
				prefix = "uploads/templates/"
				if stored.OwnerUserID != nil {
					t.Errorf("ImportTemplate(admin route) owner = %v, want nil catalogue ownership", stored.OwnerUserID)
				}
			} else if stored.OwnerUserID == nil || *stored.OwnerUserID != actor {
				t.Errorf("UploadTemplate(student route) owner = %v, want %s", stored.OwnerUserID, actor)
			}
			if !strings.HasPrefix(filepath.ToSlash(stored.FilePath), prefix+response.Data.ID.String()+"/") {
				t.Errorf("UploadTemplate(%q) path = %q, want prefix %q", tc.route, stored.FilePath, prefix)
			}
		})
	}
}

func templateUploadDOCX(t *testing.T, size string) []byte {
	t.Helper()
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	for _, part := range [][2]string{
		{"[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>第1章 绪论</w:t></w:r></w:p><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="` + size + `"/></w:rPr><w:t>回归大学本科论文格式要求：正文宋体小四号，1.5倍行距。</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`},
		{"word/_rels/document.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`},
	} {
		f, err := w.Create(part[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(part[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
