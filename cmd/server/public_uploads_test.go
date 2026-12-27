package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRegisterPublicUploadRoutesRestrictsToWhitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root := t.TempDir()

	files := map[string]string{
		"images/qr.png":                             "public-qr",
		"avatars/user.png":                          "public-avatar",
		"workflow_inputs/u1/paper.docx":             "secret-source",
		"workflow_outputs/j1/final.docx":            "secret-output",
		"workflow_outputs/.preview_pdf_cache/x.pdf": "secret-pdf",
		"templates/t1/template.docx":                "secret-template",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	apiV1 := router.Group("/api/v1")
	registerPublicUploadRoutes(router, apiV1, root)

	// 白名单静态图片与头像可正常访问
	for _, path := range []string{
		"/uploads/images/qr.png",
		"/api/v1/uploads/images/qr.png",
		"/uploads/avatars/user.png",
		"/api/v1/uploads/avatars/user.png",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}

	// 禁止目录列表及访问任何非白名单受保护目录/路径穿越
	for _, path := range []string{
		"/uploads/images/",
		"/api/v1/uploads/images/",
		"/uploads/workflow_inputs/u1/paper.docx",
		"/api/v1/uploads/workflow_inputs/u1/paper.docx",
		"/uploads/workflow_outputs/j1/final.docx",
		"/api/v1/uploads/workflow_outputs/j1/final.docx",
		"/uploads/workflow_outputs/.preview_pdf_cache/x.pdf",
		"/api/v1/uploads/workflow_outputs/.preview_pdf_cache/x.pdf",
		"/uploads/templates/t1/template.docx",
		"/api/v1/uploads/templates/t1/template.docx",
		"/uploads/images/../workflow_outputs/j1/final.docx",
		"/api/v1/uploads/images/../workflow_outputs/j1/final.docx",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusOK {
			t.Errorf("GET %s unexpectedly returned 200 (body=%q)", path, rec.Body.String())
		}
	}
}
