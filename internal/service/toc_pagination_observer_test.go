package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

// These PDFs model the documented LO destination/footer structures. They are
// deliberately synthetic; passing this test does not validate a real exporter.
type bookmarkSyntheticRenderer struct {
	binary string
	footer bool
}

func (r bookmarkSyntheticRenderer) RenderPDF(ctx context.Context, _ string, dir string) (renderverify.PDFArtifact, error) {
	pdf := filepath.Join(dir, "synthetic.pdf")
	footer := "false"
	if r.footer {
		footer = "true"
	}
	script := `import sys
from pypdf import PdfWriter
from pypdf.generic import DictionaryObject, NameObject, ArrayObject, NumberObject, DecodedStreamObject
w=PdfWriter()
font=DictionaryObject({NameObject('/Type'):NameObject('/Font'),NameObject('/Subtype'):NameObject('/Type1'),NameObject('/BaseFont'):NameObject('/Helvetica')})
fontref=w._add_object(font)
dests=DictionaryObject()
for name,label in [('abstract','IX'),('intro','3')]:
 p=w.add_blank_page(width=300,height=400)
 p[NameObject('/Resources')]=DictionaryObject({NameObject('/Font'):DictionaryObject({NameObject('/F1'):fontref})})
 stream=DecodedStreamObject()
 text='BT /F1 12 Tf 20 200 Td (2 Methods) Tj ET '
 if sys.argv[2]=='true': text+='/Artifact << /Type /Pagination /Subtype /Footer >> BDC '
 text+='BT /F1 10 Tf 140 20 Td ('+label+') Tj ET '
 if sys.argv[2]=='true': text+='EMC '
 text+='BT /F1 12 Tf 20 100 Td (99) Tj ET'
 stream.set_data(text.encode('ascii'))
 p[NameObject('/Contents')]=w._add_object(stream)
 dests[NameObject('/'+name)]=ArrayObject([p.indirect_reference,NameObject('/XYZ'),NumberObject(20),NumberObject(300),NumberObject(0)])
w._root_object[NameObject('/Dests')]=dests
w.add_metadata({'/Producer':'LibreOffice 99.0 synthetic engineering fixture'})
w.write(sys.argv[1])
`
	command := exec.CommandContext(ctx, r.binary, "-c", script, pdf, footer)
	if output, err := command.CombinedOutput(); err != nil {
		return renderverify.PDFArtifact{}, errors.New(string(output) + ": " + err.Error())
	}
	return renderverify.PDFArtifact{Path: pdf}, nil
}

func TestBookmarkPDFTOCObserverHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := (bookmarkPDFTOCExtractor{binary: filepath.Join(t.TempDir(), "not-started.exe")}).ObserveTOCPagination(ctx, "unused.docx", "unused.pdf", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled pagination observer=%v, want context.Canceled", err)
	}
}

func TestBookmarkPDFTOCObserverSyntheticTransactionUsesAnchorAndTaggedFooter(t *testing.T) {
	binary := os.Getenv("PAPER_TOC_OBSERVER_PYTHON")
	if binary == "" {
		t.Skip("opt-in bundled Python/pypdf engineering integration")
	}
	for _, footer := range []bool{true, false} {
		t.Run(map[bool]string{true: "tagged_footer", false: "plain_text_is_insufficient"}[footer], func(t *testing.T) {
			path, document, _ := tocTransactionFixture(t)
			// The misleading cache text cannot choose an unrelated body's page.
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			pkg.Set("word/document.xml", []byte(strings.Replace(document, `<w:t>Abstract</w:t>`, `<w:t>2 Methods</w:t>`, 1)))
			pkg.Set("word/header1.xml", []byte(`<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>protected header bytes</w:t></w:r></w:p></w:hdr>`))
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			before := tocTransactionRead(t, path)
			report, err := refreshLocalTOCWithOptions(t.Context(), path, renderverify.Options{Enabled: true,
				Renderer: bookmarkSyntheticRenderer{binary: binary, footer: footer}, TextExtractor: bookmarkPDFTOCExtractor{binary: binary}})
			if !footer {
				if err == nil || report.Changed || report.Verified != 0 || len(report.Unverified) != 2 || !bytes.Equal(before, tocTransactionRead(t, path)) {
					t.Fatalf("plain-text-only PDF transaction=%+v,%v, want no writes and all entries unverified", report, err)
				}
				return
			}
			if err != nil || !report.Changed || report.Verified != 2 || report.Reason != "" || len(report.Unverified) != 0 {
				t.Fatalf("synthetic bookmark/footer transaction=%+v,%v", report, err)
			}
			targets, err := templateapply.InspectTOCPageCaches(tocTransactionPart(t, path, "word/document.xml"))
			if err != nil || len(targets) != 2 || targets[0].CachedPage != "IX" || targets[1].CachedPage != "3" || targets[0].Title != "2 Methods" {
				t.Fatalf("saved synthetic targets=%+v,%v; want actual abstract bookmark IX despite misleading title", targets, err)
			}
			stable := tocTransactionRead(t, path)
			again, err := refreshLocalTOCWithOptions(t.Context(), path, renderverify.Options{Enabled: true,
				Renderer: bookmarkSyntheticRenderer{binary: binary, footer: true}, TextExtractor: bookmarkPDFTOCExtractor{binary: binary}})
			if err != nil || again.Changed || again.Verified != 2 || !bytes.Equal(stable, tocTransactionRead(t, path)) {
				t.Fatalf("stable synthetic transaction=%+v,%v, want byte-identical no-op", again, err)
			}
		})
	}
}
