package renderverify

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLibreOfficeEvidenceExportRequestsBookmarksAndTaggedFooter(t *testing.T) {
	if got := (LibreOfficeRenderer{}).conversionFilter(); got != "pdf" {
		t.Fatalf("default conversion filter=%q, want ordinary PDF export", got)
	}
	filter := (LibreOfficeRenderer{BookmarkDestinations: true}).conversionFilter()
	const prefix = "pdf:writer_pdf_Export:"
	if !strings.HasPrefix(filter, prefix) {
		t.Fatalf("evidence conversion filter=%q, want Writer PDF export", filter)
	}
	var properties map[string]struct{ Type, Value string }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(filter, prefix)), &properties); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ExportBookmarksToPDFDestination", "UseTaggedPDF"} {
		if got := properties[key]; got.Type != "boolean" || got.Value != "true" {
			t.Errorf("evidence export property %s=%+v, want boolean true", key, got)
		}
	}
	if got := properties["SelectPdfVersion"]; got.Type != "long" || got.Value != "17" {
		t.Errorf("evidence export PDF version=%+v, want PDF 1.7 for Pagination/Footer subtypes", got)
	}
}
