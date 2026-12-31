package roleclassify

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestAnalyzeDocumentSkeletonPreservesEmbeddedVisioObject(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
		`<w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:object><v:shape id="s1"><v:imagedata r:id="rId1"/></v:shape>` +
		`<o:OLEObject Type="Embed" ProgID="Visio.Drawing.15" r:id="rId2"/></w:object></w:r></w:p>` +
		`<w:p><w:r><w:t>正文段落。</w:t></w:r></w:p>` +
		`<w:sectPr/></w:body></w:document>`

	path := filepath.Join(t.TempDir(), "visio.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(docXML)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	skel, err := AnalyzeDocumentSkeleton(path, nil)
	if err != nil {
		t.Fatalf("AnalyzeDocumentSkeleton failed: %v", err)
	}
	found := false
	for _, n := range skel.Nodes {
		if n.Index == 1 {
			found = true
			if !n.HasMedia {
				t.Errorf("expected HasMedia=true for embedded Visio w:object node, got false")
			}
			if n.Role == "wild_blank" {
				t.Errorf("embedded Visio w:object node must not be classified as wild_blank")
			}
		}
	}
	if !found {
		t.Fatalf("visio object node not found in skeleton nodes: %+v", skel.Nodes)
	}
}
