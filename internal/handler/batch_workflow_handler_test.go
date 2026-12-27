package handler

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
)

func TestWriteBatchZipStreamDeduplicatesAndIncludesCSV(t *testing.T) {
	tmp := t.TempDir()
	f1 := filepath.Join(tmp, "a.docx")
	f2 := filepath.Join(tmp, "b.docx")
	if err := os.WriteFile(f1, []byte("DOCX_CONTENT_1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("DOCX_CONTENT_2"), 0600); err != nil {
		t.Fatal(err)
	}

	items := []service.BatchItemView{
		{ID: uuid.New(), Sequence: 1, OriginalFilename: "论文.docx", Status: model.BatchItemCompleted, AutoFixedCount: 12, DownloadPath: f1},
		{ID: uuid.New(), Sequence: 2, OriginalFilename: "论文.docx", Status: model.BatchItemManualReview, AutoFixedCount: 8, NeedsReview: true, DownloadPath: f2},
		{ID: uuid.New(), Sequence: 3, OriginalFilename: "损坏.docx", Status: model.BatchItemFailed, ErrorMessage: "文件损坏", QuotaRefunded: true},
	}

	var buf bytes.Buffer
	writeBatchZipStream(&buf, items, map[uuid.UUID]bool{})

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("invalid zip output: %v", err)
	}

	names := map[string]string{}
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		names[zf.Name] = string(data)
	}

	if names["修正稿_论文.docx"] != "DOCX_CONTENT_1" {
		t.Fatalf("missing first entry in zip: %v", names)
	}
	if names["修正稿_论文_(2).docx"] != "DOCX_CONTENT_2" {
		t.Fatalf("expected deduplicated second entry, got keys: %v", names)
	}
	csvBody, ok := names["处理汇总清单.csv"]
	if !ok {
		t.Fatalf("missing summary csv in zip")
	}
	if !strings.HasPrefix(csvBody, "\xEF\xBB\xBF") {
		t.Fatalf("summary csv must include UTF-8 BOM")
	}
	if !strings.Contains(csvBody, "损坏.docx") || !strings.Contains(csvBody, "是") {
		t.Fatalf("summary csv missing failed/refund row: %s", csvBody)
	}
}
