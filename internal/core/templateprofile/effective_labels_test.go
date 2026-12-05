package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestDocumentEffectiveStylesIncludingLabelsRetainsSeparateRunEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inline-label-evidence.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>Keywords:</w:t></w:r><w:r><w:rPr><w:b w:val="0"/><w:sz w:val="21"/></w:rPr><w:t>alpha; beta</w:t></w:r></w:p></w:body></w:document>`,
	})
	body, err := ResolveDocumentEffectiveStyles(path)
	if err != nil {
		t.Fatal(err)
	}
	full, err := ResolveDocumentEffectiveStylesIncludingLabels(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(body[0].RunStyles) != 1 || body[0].RunStyles[0].Text != "alpha; beta" || body[0].FontSizeHalfPt != "21" || body[0].Bold {
		t.Errorf("ResolveDocumentEffectiveStyles(inline label) = %+v, want original body-only21/nonbold evidence", body[0])
	}
	runs := full[0].RunStyles
	if len(runs) != 2 {
		t.Fatalf("ResolveDocumentEffectiveStylesIncludingLabels = %d runs, want label and content", len(runs))
	}
	if runs[0].Text != "Keywords:" || !runs[0].Style.Bold || runs[0].Style.FontSizeHalfPt != "24" || runs[1].Text != "alpha; beta" || runs[1].Style.Bold || runs[1].Style.FontSizeHalfPt != "21" {
		t.Errorf("ResolveDocumentEffectiveStylesIncludingLabels = %+v, want label bold24 and independent content nonbold21", runs)
	}
}
