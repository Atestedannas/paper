package handler

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/paper-format-checker/backend/internal/config"
)

func TestPaperUploadAcceptsOnlyDocx(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &PaperHandler{config: &config.Config{File: config.FileConfig{MaxSize: 1 << 20}}}
	for _, test := range []struct {
		name string
		ok   bool
	}{{"paper.docx", true}, {"paper.doc", false}, {"paper.pdf", false}} {
		t.Run(test.name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", test.name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = part.Write([]byte("content"))
			_ = writer.Close()

			context, _ := gin.CreateTestContext(httptest.NewRecorder())
			context.Request = httptest.NewRequest(http.MethodPost, "/upload", &body)
			context.Request.Header.Set("Content-Type", writer.FormDataContentType())
			_, fileType, err := handler.parseAndValidateUploadFile(context)
			if (err == nil) != test.ok {
				t.Fatalf("error = %v, want accepted = %v", err, test.ok)
			}
			if test.ok && fileType != "docx" {
				t.Fatalf("file type = %q, want docx", fileType)
			}
		})
	}
}
