package templateapply

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestEnglishAbstractPaginationComesFromSelectedTemplate(t *testing.T) {
	for _, tc := range []struct {
		name, ppr string
		want      bool
	}{
		{"undeclared", "", false},
		{"explicit false", `<w:pageBreakBefore w:val="0"/>`, false},
		{"explicit true", `<w:pageBreakBefore/>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeCQRWSTDocx(t, `<w:p><w:r><w:t>摘 要</w:t></w:r></w:p><w:p><w:pPr>`+tc.ppr+`</w:pPr><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>Abstract</w:t></w:r></w:p>`)
			profile, err := templateprofile.Extract(file)
			if err != nil {
				t.Fatal(err)
			}
			doc := `<w:document><w:body><w:p w14:paraId="ABCD"><w:r><w:t>Abstract</w:t></w:r></w:p></w:body></w:document>`
			got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "abstract_en", Text: "Abstract", Trusted: true}})
			if actual := ooxmlpatch.ParagraphPageBreakBefore(got); actual != tc.want {
				t.Errorf("template %s page break=%t, want %t: %s", tc.name, actual, tc.want, got)
			}
		})
	}
}

func TestChapterPaginationIsNotInventedWithoutTemplateEvidence(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "32"}}}
	doc := `<w:document><w:body><w:p w14:paraId="AAAA"><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p w14:paraId="BBBB"><w:r><w:t>2 方法</w:t></w:r></w:p></w:body></w:document>`
	assignments := []roleclassify.Assignment{{NodeID: "p:AAAA", Role: "heading_1", Trusted: true}, {NodeID: "p:BBBB", Role: "heading_1", Trusted: true, Index: 1}}
	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	if ooxmlpatch.ParagraphPageBreakBefore(paragraphContaining(got, "2 方法")) {
		t.Fatalf("invented a chapter page break without template evidence: %s", got)
	}
}
