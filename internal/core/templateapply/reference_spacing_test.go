package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestReferenceWriterUsesSelectedTemplateSpacing(t *testing.T) {
	for _, tc := range []struct{ line, mode string }{{"340", "exact"}, {"360", "auto"}, {"300", "atLeast"}} {
		t.Run(tc.line+tc.mode, func(t *testing.T) {
			file := writeCQRWSTDocx(t, `<w:p><w:r><w:t>参考文献</w:t></w:r></w:p><w:p><w:pPr><w:spacing w:line="`+tc.line+`" w:lineRule="`+tc.mode+`"/></w:pPr><w:r><w:t>[1] Template example</w:t></w:r></w:p><w:p><w:r><w:t>[2] Undeclared example</w:t></w:r></w:p>`)
			profile, err := templateprofile.Extract(file)
			if err != nil {
				t.Fatal(err)
			}
			doc := `<w:document><w:body><w:p w14:paraId="ABCD"><w:pPr><w:spacing w:line="999" w:lineRule="exact"/></w:pPr><w:r><w:t>[1] Student reference</w:t></w:r></w:p></w:body></w:document>`
			assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "references", Trusted: true}}
			got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
			if !strings.Contains(got, `w:line="`+tc.line+`"`) || !strings.Contains(got, `w:lineRule="`+tc.mode+`"`) {
				t.Fatalf("writer spacing does not follow template %s/%s: %s", tc.line, tc.mode, got)
			}
		})
	}
}
