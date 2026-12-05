package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestObservedTOCPageCacheAuditRejectsRevisedEnclosingInstruction(t *testing.T) {
	path, e := observedTOCTestDocument(t)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	doc := readCQRWSTDocumentXML(t, path)
	doc = strings.Replace(doc, `<w:r><w:instrText> TOC </w:instrText></w:r>`, `<w:ins w:id="27" w:author="review"><w:r><w:instrText> TOC </w:instrText></w:r></w:ins>`, 1)
	pkg.Set("word/document.xml", []byte(doc))
	if err = pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	bindObservedTOCTestSHA(t, path, &e)
	before, _ := os.ReadFile(path)
	applied, err := ApplyObservedTOCPageCaches(path, e)
	after, _ := os.ReadFile(path)
	if err == nil {
		t.Errorf("accepted enclosing TOC instruction supplied by tracked insertion, applied=%d changed=%t", len(applied), !bytes.Equal(before, after))
	}
}
