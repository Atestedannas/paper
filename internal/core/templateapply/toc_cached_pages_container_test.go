package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestObservedTOCPageCacheAuditRejectsNonLiveContainers(t *testing.T) {
	for _, kind := range []string{"ignorable paragraph ancestor", "ignorable result run ancestor", "processing instruction in text"} {
		t.Run(kind, func(t *testing.T) {
			path, evidence := observedTOCTestDocument(t)
			document := readCQRWSTDocumentXML(t, path)
			document = strings.Replace(document, `<w:document `, `<w:document xmlns:x="urn:review-ignored" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="x" `, 1)
			switch kind {
			case "ignorable paragraph ancestor":
				document = strings.Replace(document, `<w:p w14:paraId="ABC103">`, `<x:ignored><w:p w14:paraId="ABC103">`, 1)
				document = strings.Replace(document, `</w:hyperlink></w:p>`, `</w:hyperlink></w:p></x:ignored>`, 1)
			case "ignorable result run ancestor":
				document = strings.Replace(document, `<w:r><w:rPr><w:b/></w:rPr><w:t>VIII</w:t></w:r>`, `<x:ignored><w:r><w:rPr><w:b/></w:rPr><w:t>VIII</w:t></w:r></x:ignored>`, 1)
			case "processing instruction in text":
				document = strings.Replace(document, `<w:t>VIII</w:t>`, `<w:t>VI<?review preserved?>II</w:t>`, 1)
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
			if err == nil {
				after := readCQRWSTDocumentXML(t, path)
				t.Errorf("ApplyObservedTOCPageCaches(%s) = repairs %d, textChanged %t, processingInstructionRetained %t, want rejection", kind, len(applied), document != after, strings.Contains(after, `<?review preserved?>`))
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyObservedTOCPageCaches(%s) changed package bytes despite rejection", kind)
			}
		})
	}
}
