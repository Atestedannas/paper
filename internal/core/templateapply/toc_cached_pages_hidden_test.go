package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestObservedTOCPageCacheAuditRejectsHiddenField(t *testing.T) {
	for _, kind := range []string{"commented field", "commented result", "CDATA result"} {
		t.Run(kind, func(t *testing.T) {
			path, evidence := observedTOCTestDocument(t)
			document := readCQRWSTDocumentXML(t, path)
			switch kind {
			case "ancestor insertion":
				document = strings.Replace(document, `<w:p w14:paraId="ABC103">`, `<w:ins w:id="77" w:author="review"><w:p w14:paraId="ABC103">`, 1)
				document = strings.Replace(document, `</w:hyperlink></w:p>`, `</w:hyperlink></w:p></w:ins>`, 1)
			case "ancestor deletion":
				document = strings.Replace(document, `<w:p w14:paraId="ABC103">`, `<w:del w:id="77" w:author="review"><w:p w14:paraId="ABC103">`, 1)
				document = strings.Replace(document, `</w:hyperlink></w:p>`, `</w:hyperlink></w:p></w:del>`, 1)
			case "ancestor moved-from":
				document = strings.Replace(document, `<w:p w14:paraId="ABC103">`, `<w:moveFrom w:id="77" w:author="review"><w:p w14:paraId="ABC103">`, 1)
				document = strings.Replace(document, `</w:hyperlink></w:p>`, `</w:hyperlink></w:p></w:moveFrom>`, 1)
			case "commented field":
				document = strings.Replace(document, `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF target \h </w:instrText></w:r>`, `<!--<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF target \h </w:instrText></w:r>`, 1)
				document = strings.Replace(document, `</w:hyperlink>`, `--></w:hyperlink>`, 1)
			case "commented result":
				document = strings.Replace(document, `<w:t>VIII</w:t>`, `<!--<w:t>VIII</w:t>-->`, 1)
			case "CDATA result":
				document = strings.Replace(document, `<w:t>VIII</w:t>`, `<![CDATA[<w:t>VIII</w:t>]]>`, 1)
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
			if err == nil {
				t.Errorf("ApplyObservedTOCPageCaches(%s) = repairs %d, bytesChanged %t, want rejection", kind, len(applied), string(before) != string(after))
			}
			if !bytes.Equal(before, after) {
				t.Errorf("changed bytes on rejection for %s", kind)
			}
		})
	}
}
