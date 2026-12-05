package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTranslationCannotReceiveMainReferenceOrAbstractRules(t *testing.T) {
	var body strings.Builder
	texts := []string{"参考文献", "[1] Author. Research. 2024.", "翻译部分", "英文原文", "Abstract", "Translation abstract.", "1 Introduction", "Translation prose with original emphasis.", "Figure 1: Converter topology"}
	for _, text := range texts {
		body.WriteString(`<w:p><w:r><w:rPr><w:i/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`)
	}
	path := writeCQRWSTDocx(t, body.String())
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(snapshot.Nodes))
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"references":     {FontEastAsia: "宋体", FontSizeHalfPt: "21"},
		"abstract_en":    {FontASCII: "Arial", FontSizeHalfPt: "32"},
		"body":           {FontASCII: "Arial", FontSizeHalfPt: "24"},
		"heading_1":      {FontASCII: "Arial", FontSizeHalfPt: "32"},
		"figure_caption": {FontASCII: "Arial", FontSizeHalfPt: "21"},
	}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(translation after references)=%d,%v, want only one real reference repaired", n, err)
	}
	output := readCQRWSTDocumentXML(t, path)
	for _, text := range texts[2:] {
		original := `<w:p><w:r><w:rPr><w:i/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
		if !strings.Contains(output, original) {
			t.Errorf("ApplyRoleFormatPlan(%q) altered translation XML, want original paragraph retained", text)
		}
	}
	if len(assignments) != len(texts) {
		t.Errorf("Freeze(translation) count=%d, want all %d nodes retained in denominator", len(assignments), len(texts))
	}
}
