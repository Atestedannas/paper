package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestObservedTOCPageCacheAuditRejectsMisplacedInstructions(t *testing.T) {
	for _, kind := range []string{"instruction before begin", "instruction after separate", "instruction after end"} {
		t.Run(kind, func(t *testing.T) {
			path, evidence := observedTOCTestDocument(t)
			document := readCQRWSTDocumentXML(t, path)
			instruction := `<w:r><w:instrText> PAGEREF target \h </w:instrText></w:r>`
			document = strings.Replace(document, instruction, "", 1)
			switch kind {
			case "instruction before begin":
				document = strings.Replace(document, `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`, instruction+`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`, 1)
			case "instruction after separate":
				document = strings.Replace(document, `<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:rPr>`, `<w:r><w:fldChar w:fldCharType="separate"/></w:r>`+instruction+`<w:r><w:rPr>`, 1)
			case "instruction after end":
				document = strings.Replace(document, `<w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink>`, `<w:r><w:fldChar w:fldCharType="end"/></w:r>`+instruction+`</w:hyperlink>`, 1)
			}
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			pkg.Set("word/document.xml", []byte(document))
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			bindObservedTOCTestSHA(t, path, &evidence)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			applied, err := ApplyObservedTOCPageCaches(path, evidence)
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("changed bytes on rejection for %s", kind)
			}
			if err == nil {
				t.Errorf("ApplyObservedTOCPageCaches(%s) = repairs %d, want rejection", kind, len(applied))
			}
		})
	}
}
