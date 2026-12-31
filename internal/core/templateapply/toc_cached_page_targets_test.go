package templateapply

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestInspectTOCPageCachesKeepsRomanAndUnsupportedTargets(t *testing.T) {
	for _, kind := range []string{"Roman", "split Roman", "missing bookmark", "foreign paragraph id namespace"} {
		t.Run(kind, func(t *testing.T) {
			path, _ := observedTOCTestDocument(t)
			document := readCQRWSTDocumentXML(t, path)
			switch kind {
			case "split Roman":
				document = strings.Replace(document, `<w:t>VIII</w:t>`, `<w:t>VI</w:t></w:r><w:r><w:t>II</w:t>`, 1)
			case "missing bookmark":
				document = strings.Replace(document, `w:name="target"`, `w:name="other"`, 1)
			case "foreign paragraph id namespace":
				document = strings.Replace(document, `xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"`, `xmlns:w14="urn:foreign"`, 1)
			}
			targets, err := InspectTOCPageCaches(document)
			if err != nil || len(targets) != 1 {
				t.Fatalf("InspectTOCPageCaches(%s)=%+v, %v, want one entry retained", kind, targets, err)
			}
			if (targets[0].ReviewReason == "") != (kind == "Roman") {
				t.Errorf("InspectTOCPageCaches(%s) review=%q, want review only for unsupported variants", kind, targets[0].ReviewReason)
			}
			if kind == "Roman" && (targets[0].CachedPage != "VIII" || targets[0].Title != "Abstract") {
				t.Errorf("InspectTOCPageCaches(Roman)=%+v, want Abstract/VIII", targets[0])
			}
		})
	}
}

func TestInspectActualTOCPageCacheDenominator(t *testing.T) {
	path, output := os.Getenv("PAPER_TOC_INSPECT_INPUT"), os.Getenv("PAPER_TOC_INSPECT_OUTPUT")
	if path == "" || output == "" {
		t.Skip("opt-in existing real TOC inspection")
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing document part")
	}
	targets, err := InspectTOCPageCaches(string(doc))
	if err != nil || len(targets) != 51 {
		t.Fatalf("InspectTOCPageCaches(%s) entries=%d, %v, want 51 actual linked entries", path, len(targets), err)
	}
	roman := 0
	for _, target := range targets {
		if strings.ContainsAny(target.CachedPage, "IVXLCDMivxlcdm") {
			roman++
		}
		if target.ReviewReason != "" {
			t.Errorf("actual TOC target %s unexpected binding review: %s", target.NodeID, target.ReviewReason)
		}
	}
	if roman != 4 {
		t.Errorf("InspectTOCPageCaches(%s) Roman=%d, want original four frontmatter caches included", path, roman)
	}
	encoded, err := json.MarshalIndent(map[string]any{"source": path, "linked_entries": len(targets), "roman_entries": roman, "targets": targets, "production_accuracy_claim": false}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, encoded, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestInspectTOCPageCachesAllowsWhitespaceRunBeforePageRef(t *testing.T) {
	makeDoc := func(gapText string) string {
		return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
			`<w:p w14:paraId="7BE0AA18"><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
			`<w:hyperlink w:anchor="_Toc1"><w:r><w:t>摘要</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t xml:space="preserve">` + gapText + `</w:t></w:r>` +
			`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc1 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>VIII</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink>` +
			`<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
			`<w:p w14:paraId="11111111"><w:bookmarkStart w:id="1" w:name="_Toc1"/><w:r><w:t>摘要</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
			`</w:body></w:document>`
	}
	okTargets, err := InspectTOCPageCaches(makeDoc(" "))
	if err != nil || len(okTargets) != 1 || okTargets[0].ReviewReason != "" {
		t.Fatalf("whitespace spacer before PAGEREF should be accepted, got targets=%+v err=%v", okTargets, err)
	}
	if okTargets[0].CachedPage != "VIII" {
		t.Fatalf("expected CachedPage=VIII, got %q", okTargets[0].CachedPage)
	}
	badTargets, err := InspectTOCPageCaches(makeDoc("12"))
	if err != nil || len(badTargets) != 1 || !strings.Contains(badTargets[0].ReviewReason, "ambiguous") {
		t.Fatalf("non-empty literal before PAGEREF must still be rejected as ambiguous, got targets=%+v err=%v", badTargets, err)
	}
}
