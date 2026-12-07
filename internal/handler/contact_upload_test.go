package handler

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
)

type stubContactService struct {
	created []*model.ContactMessage
}

func (s *stubContactService) CreateContactMessage(message *model.ContactMessage) error {
	s.created = append(s.created, message)
	return nil
}

func (s *stubContactService) GetContactMessages() ([]model.ContactMessage, error) {
	return nil, nil
}

func (s *stubContactService) GetContactMessageByID(id uuid.UUID) (*model.ContactMessage, error) {
	return nil, nil
}

func (s *stubContactService) UpdateContactMessage(message *model.ContactMessage) error {
	return nil
}

func (s *stubContactService) DeleteContactMessage(id uuid.UUID) error {
	return nil
}

func TestUploadImageFallbackAndPathPrefix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	h := &AdminSystemHandler{}
	r := gin.New()
	r.POST("/api/v1/upload/image", h.UploadImage)

	// 1. 合法 PNG 上传
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	reqBody := &bytes.Buffer{}
	writer := multipart.NewWriter(reqBody)
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="file"; filename="avatar.png"`)
	hdr.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(hdr)
	if err != nil {
		t.Fatalf("create multipart: %v", err)
	}
	if _, err := part.Write(pngBuf.Bytes()); err != nil {
		t.Fatalf("write png: %v", err)
	}
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/upload/image", reqBody)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for PNG upload, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			URL  string `json:"url"`
			Path string `json:"path"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !strings.HasPrefix(resp.Data.URL, "/api/v1/uploads/images/") {
		t.Fatalf("unexpected image url prefix: %q", resp.Data.URL)
	}
	savedBytes, err := os.ReadFile(filepath.Join(tmpDir, resp.Data.Path))
	if err != nil || len(savedBytes) == 0 {
		t.Fatalf("expected non-empty saved image file at %s, err=%v", resp.Data.Path, err)
	}

	// 2. WebP 上传回退保留原始字节且带 .webp 后缀（不写 0 字节文件）
	webpPayload := []byte("RIFF\x18\x00\x00\x00WEBPVP8 \x0c\x00\x00\x000123456789ab")
	webpBody := &bytes.Buffer{}
	webpWriter := multipart.NewWriter(webpBody)
	whdr := textproto.MIMEHeader{}
	whdr.Set("Content-Disposition", `form-data; name="file"; filename="qr.webp"`)
	whdr.Set("Content-Type", "image/webp")
	wpart, _ := webpWriter.CreatePart(whdr)
	_, _ = wpart.Write(webpPayload)
	_ = webpWriter.Close()

	wreq := httptest.NewRequest(http.MethodPost, "/api/v1/upload/image", webpBody)
	wreq.Header.Set("Content-Type", webpWriter.FormDataContentType())
	wrec := httptest.NewRecorder()
	r.ServeHTTP(wrec, wreq)
	if wrec.Code != http.StatusOK {
		t.Fatalf("expected 200 for WebP upload, got %d: %s", wrec.Code, wrec.Body.String())
	}
	var wresp struct {
		Data struct {
			URL  string `json:"url"`
			Path string `json:"path"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wrec.Body.Bytes(), &wresp)
	if !strings.HasSuffix(wresp.Data.URL, ".webp") {
		t.Fatalf("expected .webp suffix, got %q", wresp.Data.URL)
	}
	rawSaved, err := os.ReadFile(filepath.Join(tmpDir, wresp.Data.Path))
	if err != nil || !bytes.Equal(rawSaved, webpPayload) {
		t.Fatalf("expected preserved webp bytes, err=%v len=%d", err, len(rawSaved))
	}
}

func TestCreateContactMessageEmailValidationAndTrim(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &stubContactService{}
	h := &ContactHandler{contactService: stub}
	r := gin.New()
	r.POST("/api/v1/contact/messages", h.CreateContactMessage)

	// 支持非 QQ 邮箱（含首尾空格）、单字姓名与默认主题
	body := `{"name":" 李 ","email":" support.user+1@163.com ","message":" 请问支持自定义学校模板吗？ "}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/contact/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid contact message, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(stub.created) != 1 {
		t.Fatalf("expected 1 created message, got %d", len(stub.created))
	}
	got := stub.created[0]
	if got.Name != "李" || got.Email != "support.user+1@163.com" || got.Subject != "在线留言" {
		t.Fatalf("unexpected trimmed contact message: %+v", got)
	}

	// 非法邮箱应被拦截
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/contact/messages", strings.NewReader(`{"name":"张三","email":"not-an-email","message":"测试留言内容至少五个字"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	r.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid email, got %d: %s", badRec.Code, badRec.Body.String())
	}
}
