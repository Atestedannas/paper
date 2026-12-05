package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

func TestNativeOfficePaginationPreservesChineseAcrossPythonPipe(t *testing.T) {
	python := os.Getenv("PDF_TEXT_PYTHON")
	if python == "" {
		t.Skip("explicit PDF_TEXT_PYTHON required for Python adapter integration")
	}
	dir := t.TempDir()
	// A synthetic PDF verifies the real Go->Python UTF-8 boundary, not Office.
	script := `import hashlib,json,sys
from pathlib import Path
from reportlab.pdfgen import canvas
p=Path(sys.argv[1]); source=p/'source.docx';pdf=p/'page.pdf'
source.write_bytes(b'synthetic contract fixture')
c=canvas.Canvas(str(pdf),pagesize=(300,400),invariant=1);c.drawString(140,20,'31');c.save()
sha=lambda q:hashlib.sha256(q.read_bytes()).hexdigest()
native=dict(status='passed',source_unchanged=True,fields_saved_by_office=False,document_sha256=sha(source),pdf_sha256=sha(pdf),engine='synthetic UTF8 fixture',page_count=1,bookmarks=[dict(anchor='target',physical_page=1,adjusted_number=31,page_height=400,footer_top=350)])
Path(str(pdf)+'.native.json').write_text(json.dumps(native),encoding='utf-8')
`
	if output, err := exec.Command(python, "-X", "utf8", "-c", script, dir).CombinedOutput(); err != nil {
		t.Fatalf("prepare native pipe fixture = %v: %s", err, output)
	}
	t.Setenv("PYTHONUTF8", "0")
	target := templateapply.TOCPageCacheTarget{NodeID: "toc:target", Anchor: "target", Title: "参考文献", CachedText: "参考文献30", CachedPage: "30"}
	got, err := (NativeOfficePagination{PythonBinary: python}).ObserveTOCPagination(context.Background(), filepath.Join(dir, "source.docx"), filepath.Join(dir, "page.pdf"), []templateapply.TOCPageCacheTarget{target})
	if err != nil || len(got.Observations) != 1 {
		t.Fatalf("ObserveTOCPagination(Chinese pipe) = %+v, %v, want one observation", got, err)
	}
	if got.Observations[0].CachedText != target.CachedText || got.Observations[0].PageLabel != "31" {
		t.Errorf("ObserveTOCPagination(Chinese pipe) = %+v, want preserved 参考文献30 and printed31", got.Observations[0])
	}
}
