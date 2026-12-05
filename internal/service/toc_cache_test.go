package service

import (
	"context"
	"encoding/json"

	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestNestedTOCPageCaches(t *testing.T) {
	path, document, _ := tocTransactionFixture(t)
	outside := `<w:p w14:paraId="DEAD0001"><w:hyperlink w:anchor="intro"><w:r><w:t>Outside</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF intro </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>2</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Set("word/document.xml", []byte(strings.Replace(document, `</w:body>`, outside+`</w:body>`, 1)))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	renderer := &tocTransactionRenderer{t: t, target: path, original: tocTransactionRead(t, path), checkCopy: true}
	pages := append(tocTransactionPages("IX", "5"), "Outside\ntext\n9")
	report, err := refreshLocalTOCWithOptions(t.Context(), path, tocTransactionOptions(t, renderer, pages))
	got := tocTransactionPart(t, path, "word/document.xml")
	if err != nil || !report.Changed || report.Verified != 2 || strings.Count(got, `<w:t>IX</w:t>`) != 1 || strings.Count(got, `<w:t>5</w:t>`) != 1 || !strings.Contains(got, outside) {
		t.Fatalf("nested TOC transaction=%+v, %v, XML=%s; want two caches and untouched outside field", report, err, got)
	}
	before := tocTransactionRead(t, path)
	renderer = &tocTransactionRenderer{t: t, target: path, original: before, checkCopy: true}
	again, err := refreshLocalTOCWithOptions(t.Context(), path, tocTransactionOptions(t, renderer, pages))
	if err != nil || again.Changed || string(before) != string(tocTransactionRead(t, path)) {
		t.Fatalf("idempotent TOC transaction=%+v, %v, want unchanged bytes", again, err)
	}
}

func TestLocalTOCRefreshRealDocument(t *testing.T) {
	path := os.Getenv("PAPER_LOCAL_TOC_TEST_PATH")
	if path == "" {
		t.Skip("opt-in real document pagination")
	}
	report, err := refreshLocalTOC(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("local TOC refresh: %+v", report)
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".toc-refresh.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	if report.Entries == 0 || report.Verified != report.Entries || report.Reason != "" || len(report.Unverified) > 0 {
		t.Fatalf("real TOC refresh incomplete: %+v, want every entry verified after pagination stabilizes", report)
	}
}

func TestLocalTOCRefreshDisabledPreservesDocument(t *testing.T) {
	t.Setenv("LOCAL_TOC_REFRESH_ENABLED", "false")
	t.Setenv("OCR_ENABLED", "false")
	path := filepath.Join(t.TempDir(), "paper.docx")
	writeMinimalWorkflowDocx(t, path, `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC </w:instrText></w:r></w:p><w:p><w:r><w:t>Abstract</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>2</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report, err := refreshLocalTOC(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Changed || report.Reason == "" || string(before) != string(after) {
		t.Fatalf("disabled pagination report=%+v changed=%v", report, string(before) != string(after))
	}
}

func TestSplitTOCInstruction(t *testing.T) {
	path, document, _ := tocTransactionFixture(t)
	split := strings.Replace(document, `<w:instrText> TOC \o "1-3" \h </w:instrText>`, `<w:instrText> T</w:instrText></w:r><w:r><w:instrText>OC \o "1-3" \h </w:instrText>`, 1)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Set("word/document.xml", []byte(split))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	renderer := &tocTransactionRenderer{t: t, target: path, original: tocTransactionRead(t, path), checkCopy: true}
	report, err := refreshLocalTOCWithOptions(t.Context(), path, tocTransactionOptions(t, renderer, tocTransactionPages("IX", "3")))
	if err != nil || !report.Changed || report.Verified != 2 {
		t.Fatalf("split-instruction TOC transaction=%+v, %v, want two verified caches", report, err)
	}
}
