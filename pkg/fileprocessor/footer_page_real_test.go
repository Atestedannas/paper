package fileprocessor

import (
	"os"
	"strings"
	"testing"
)

func TestRealPageFooterProof(t *testing.T) {
	path, parts := os.Getenv("PAPER_PAGE_FOOTER_DOCX"), os.Getenv("PAPER_PAGE_FOOTER_PARTS")
	if path == "" && parts == "" {
		t.Skip("set PAPER_PAGE_FOOTER_DOCX and PARTS to independently inspected PAGE-only footers")
	}
	if path == "" || parts == "" {
		t.Fatal("PAPER_PAGE_FOOTER_DOCX and PARTS must both be set")
	}
	entries, err := readDocxEntries(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range strings.Split(parts, ",") {
		part = strings.TrimSpace(part)
		if !footerContainsOnlyPageFields(entries[part]) {
			t.Errorf("footerContainsOnlyPageFields(%s in %s) = false, want complete PAGE-only footer", part, path)
		}
	}
}
