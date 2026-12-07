package service

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestRunOnlineRenderLayoutGateSkipsGracefullyWhenDisabledOrNoLibreOffice(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "sample.docx")
	if err := writeMinimalValidDocxForGateTest(tmp); err != nil {
		t.Fatal(err)
	}
	result := workflow.RunResult{Status: workflow.StatusVerifiedPass}
	result.VerifyResult.Passed = true

	t.Setenv(renderLayoutGateDisabledEnv, "true")
	changed, err := runOnlineRenderLayoutGate(context.Background(), tmp, nil, nil, &result)
	if err != nil || changed || !result.VerifyResult.Passed {
		t.Fatalf("disabled gate expected safe skip, got changed=%v err=%v passed=%v", changed, err, result.VerifyResult.Passed)
	}
}

func TestExtractWPGLandmarksFromUserDocx(t *testing.T) {
	userDocx := filepath.Join("..", "..", "uploads", "user.docx")
	landmarks := extractWPGLandmarksFromDocx(userDocx)
	if len(landmarks) == 0 {
		t.Fatalf("expected non-empty WPG landmarks from uploads/user.docx")
	}
	if landmarks[0].StartText == "" || landmarks[0].EndText == "" || landmarks[0].StartText == landmarks[0].EndText {
		t.Fatalf("unexpected WPG landmark: %+v", landmarks[0])
	}
}

func writeMinimalValidDocxForGateTest(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`,
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
