package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestObservedTOCPageCacheAuditRejectsPseudoBinding(t *testing.T) {
	for _, kind := range []string{"tooltip anchor", "ignorable bookmark attribute", "foreign w14 attribute namespace"} {
		t.Run(kind, func(t *testing.T) {
			path, evidence := observedTOCTestDocument(t)
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			document := readCQRWSTDocumentXML(t, path)
			switch kind {
			case "tooltip anchor":
				document = strings.Replace(document, `<w:hyperlink w:anchor="target">`, `<w:hyperlink w:anchor="other" w:tooltip='w:anchor="target"'>`, 1)
			case "ignorable bookmark attribute":
				document = strings.Replace(document, `<w:document `, `<w:document xmlns:x="urn:example" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="x" `, 1)
				document = strings.Replace(document, `w:name="target"`, `w:name="other" x:note='w:name="target"'`, 1)
			case "foreign w14 attribute namespace":
				document = strings.Replace(document, `xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"`, `xmlns:w14="urn:foreign"`, 1)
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
				t.Errorf("accepted %s, repairs=%d, want rejection", kind, len(applied))
			}
			if !bytes.Equal(before, after) {
				t.Errorf("changed bytes on rejection for %s", kind)
			}

		})
	}
}
