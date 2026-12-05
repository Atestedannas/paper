package templateapply

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func observedTOCTestDocument(t *testing.T) (string, TOCPageEvidence) {
	t.Helper()
	entry := `<w:p w14:paraId="ABC103"><w:pPr><w:keepNext/></w:pPr><w:hyperlink w:anchor="target"><w:r><w:t>Abstract</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF target \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>VIII</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` + entry + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p><w:p w14:paraId="ABC104"><w:bookmarkStart w:id="1" w:name="target"/><w:r><w:t>Abstract</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml":        `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `</w:body></w:document>`,
		"word/media/protected.bin": "preserved media bytes",
	})
	evidence := TOCPageEvidence{PDFSHA256: strings.Repeat("a", 64), Engine: "test renderer", PageCount: 20,
		Observations: []TOCPageObservation{{NodeID: "p:ABC103", Anchor: "target", CachedText: "AbstractVIII", CachedPage: "VIII", PageLabel: "IX", PhysicalPage: 11}}}
	bindObservedTOCTestSHA(t, path, &evidence)
	return path, evidence
}

func bindObservedTOCTestSHA(t *testing.T, path string, evidence *TOCPageEvidence) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	evidence.DocumentSHA256 = hex.EncodeToString(hash[:])
}

func TestObservedTOCPageCacheChangesOnlyPAGEREFResult(t *testing.T) {
	path, evidence := observedTOCTestDocument(t)
	before := readCQRWSTDocumentXML(t, path)
	applied, err := ApplyObservedTOCPageCaches(path, evidence)
	if err != nil || len(applied) != 1 {
		t.Fatalf("ApplyObservedTOCPageCaches(VIII->IX)=%+v, %v, want one repair", applied, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	if after != strings.Replace(before, `<w:t>VIII</w:t>`, `<w:t>IX</w:t>`, 1) {
		t.Error("ApplyObservedTOCPageCaches(VIII->IX) changed something besides the result text")
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if media, ok := pkg.Get("word/media/protected.bin"); !ok || string(media) != "preserved media bytes" {
		t.Errorf("ApplyObservedTOCPageCaches media=%q, want preserved bytes", media)
	}
	if _, err := ApplyObservedTOCPageCaches(path, evidence); err == nil {
		t.Error("ApplyObservedTOCPageCaches(stale render SHA) succeeded, want rejection")
	}
	bindObservedTOCTestSHA(t, path, &evidence)
	evidence.Observations[0].CachedText, evidence.Observations[0].CachedPage = "AbstractIX", "IX"
	if again, err := ApplyObservedTOCPageCaches(path, evidence); err != nil || len(again) != 0 {
		t.Errorf("ApplyObservedTOCPageCaches(fresh unchanged labels)=%+v, %v, want none", again, err)
	}
}

func TestObservedTOCPageCacheRejectsUnsupportedEvidenceWithoutWriting(t *testing.T) {
	for _, kind := range []string{"stale hash", "missing PDF", "missing engine", "invalid label", "page out of range", "wrong anchor", "wrong cache", "wrong node", "duplicate", "missing bookmark", "outside TOC", "split page result", "duplicate paragraph id", "foreign namespace", "foreign document namespace", "foreign field namespace", "revised cache", "malformed tail", "duplicate expanded anchor", "mixed paragraph ids", "duplicate id attribute", "empty external relationship"} {
		t.Run(kind, func(t *testing.T) {
			path, evidence := observedTOCTestDocument(t)
			switch kind {
			case "stale hash":
				evidence.DocumentSHA256 = strings.Repeat("0", 64)
			case "missing PDF":
				evidence.PDFSHA256 = ""
			case "missing engine":
				evidence.Engine = ""
			case "invalid label":
				evidence.Observations[0].PageLabel = "IC"
			case "page out of range":
				evidence.Observations[0].PhysicalPage = 21
			case "wrong anchor":
				evidence.Observations[0].Anchor = "other"
			case "wrong cache":
				evidence.Observations[0].CachedPage = "VII"
			case "wrong node":
				evidence.Observations[0].NodeID = "p:ABC104"
			case "duplicate":
				evidence.Observations = append(evidence.Observations, evidence.Observations[0])
			default:
				pkg, err := ooxmlpkg.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				document := readCQRWSTDocumentXML(t, path)
				switch kind {
				case "missing bookmark":
					document = strings.ReplaceAll(document, `w:name="target"`, `w:name="other"`)
				case "outside TOC":
					document = strings.Replace(document, `> TOC <`, `> OTHER <`, 1)
				case "split page result":
					document = strings.Replace(document, `<w:t>VIII</w:t>`, `<w:t>VI</w:t></w:r><w:r><w:t>II</w:t>`, 1)
				case "duplicate paragraph id":
					document = strings.ReplaceAll(document, `paraId="ABC104"`, `paraId="ABC103"`)
				case "foreign namespace":
					document = strings.Replace(document, `paraId="ABC103">`, `paraId="ABC103" xmlns:w="urn:foreign">`, 1)
				case "foreign document namespace":
					document = strings.ReplaceAll(document, `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`, `xmlns:w="urn:foreign"`)
				case "foreign field namespace":
					document = strings.Replace(document, `<w:hyperlink w:anchor=`, `<w:hyperlink xmlns:w="urn:foreign" w:anchor=`, 1)
				case "revised cache":
					document = strings.Replace(document, `<w:t>VIII</w:t>`, `<w:ins><w:t>VIII</w:t></w:ins>`, 1)
				case "malformed tail":
					document += `<w:p>`
				case "duplicate expanded anchor":
					document = strings.Replace(document, `<w:hyperlink w:anchor="target">`, `<w:hyperlink xmlns:x="http://schemas.openxmlformats.org/wordprocessingml/2006/main" x:anchor="other" w:anchor="target">`, 1)
				case "mixed paragraph ids":
					document = strings.Replace(document, `w14:paraId="ABC103"`, `w14:paraId="ABC103" w:paraId="ABC105"`, 1)
				case "duplicate id attribute":
					document = strings.Replace(document, `w14:paraId="ABC103"`, `w14:paraId="ABC103" w14:paraId="ABC105"`, 1)
				case "empty external relationship":
					document = strings.Replace(document, `<w:hyperlink w:anchor="target">`, `<w:hyperlink xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="" w:anchor="target">`, 1)
				}
				pkg.Set("word/document.xml", []byte(document))
				if err := pkg.Write(path); err != nil {
					t.Fatal(err)
				}
				bindObservedTOCTestSHA(t, path, &evidence)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if repairs, err := ApplyObservedTOCPageCaches(path, evidence); err == nil {
				t.Errorf("ApplyObservedTOCPageCaches(%s)=%+v, want rejection", kind, repairs)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyObservedTOCPageCaches(%s) changed bytes on rejection", kind)
			}
		})
	}
}

func TestCanonicalTOCPageLabel(t *testing.T) {
	for _, value := range []string{"1", "55", "VIII", "IX", "xiv", "MMMCMXCIX"} {
		if !ValidTOCPageLabel(value) {
			t.Errorf("ValidTOCPageLabel(%q)=false, want true", value)
		}
	}
	for _, value := range []string{"", "0", "01", "+2", "IC", "IIII", "MMMM", "vI", "Error!", "<w:t>9"} {
		if ValidTOCPageLabel(value) {
			t.Errorf("ValidTOCPageLabel(%q)=true, want false", value)
		}
	}
}

func TestObservedTOCPageCachePreservesMultipleLayoutTabs(t *testing.T) {
	path, evidence := observedTOCTestDocument(t)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before := strings.Replace(readCQRWSTDocumentXML(t, path), `<w:tab/>`, `<w:tab/><w:tab/>`, 1)
	pkg.Set("word/document.xml", []byte(before))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	bindObservedTOCTestSHA(t, path, &evidence)
	if applied, err := ApplyObservedTOCPageCaches(path, evidence); err != nil || len(applied) != 1 {
		t.Fatalf("ApplyObservedTOCPageCaches(two tabs)=%+v, %v, want one cache repair", applied, err)
	}
	if after := readCQRWSTDocumentXML(t, path); after != strings.Replace(before, `<w:t>VIII</w:t>`, `<w:t>IX</w:t>`, 1) {
		t.Error("ApplyObservedTOCPageCaches(two tabs) changed entry layout")
	}
}

func TestObservedTOCPageCacheSupportsEnclosingTOCInstructionInSameParagraph(t *testing.T) {
	path, evidence := observedTOCTestDocument(t)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before := readCQRWSTDocumentXML(t, path)
	before = strings.Replace(before, `</w:p><w:p w14:paraId="ABC103">`, "", 1)
	before = strings.Replace(before, `<w:p><w:r><w:fldChar`, `<w:p w14:paraId="ABC103"><w:r><w:fldChar`, 1)
	pkg.Set("word/document.xml", []byte(before))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	bindObservedTOCTestSHA(t, path, &evidence)
	if applied, err := ApplyObservedTOCPageCaches(path, evidence); err != nil || len(applied) != 1 {
		t.Fatalf("ApplyObservedTOCPageCaches(shared TOC paragraph)=%+v, %v, want one cache repair", applied, err)
	}
	if after := readCQRWSTDocumentXML(t, path); after != strings.Replace(before, `<w:t>VIII</w:t>`, `<w:t>IX</w:t>`, 1) {
		t.Error("ApplyObservedTOCPageCaches(shared TOC paragraph) changed its enclosing instruction")
	}
}

func TestPAGEREFFieldKindUsesExpandedXMLAttributes(t *testing.T) {
	for _, tc := range []struct{ tag, want string }{
		{`<w:fldChar w:fldCharType="begin"/>`, "begin"},
		{`<w:fldChar note='w:fldCharType="end"' w:fldCharType="begin"/>`, "begin"},
		{`<w:fldChar note='w:fldCharType="begin"'/>`, ""},
		{`<w:fldChar xmlns:w="urn:foreign" w:fldCharType="begin"/>`, ""},
		{`<w:fldChar w:fldCharType="begin" w:fldCharType="end"/>`, ""},
	} {
		if got := pagerefFieldKind(tc.tag); got != tc.want {
			t.Errorf("pagerefFieldKind(%s)=%q, want %q", tc.tag, got, tc.want)
		}
	}
}

func TestObservedTOCPageCachePreservesUnrelatedMathRunFields(t *testing.T) {
	path, evidence := observedTOCTestDocument(t)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	math := `<w:p><m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><m:r><w:fldChar w:fldCharType="begin"/></m:r><m:r><w:fldChar w:fldCharType="separate"/></m:r><m:r><m:t>3</m:t></m:r><m:r><w:fldChar w:fldCharType="end"/></m:r></m:oMath></w:p>`
	before := strings.Replace(readCQRWSTDocumentXML(t, path), `</w:body>`, math+`</w:body>`, 1)
	pkg.Set("word/document.xml", []byte(before))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	bindObservedTOCTestSHA(t, path, &evidence)
	if applied, err := ApplyObservedTOCPageCaches(path, evidence); err != nil || len(applied) != 1 {
		t.Fatalf("ApplyObservedTOCPageCaches(unrelated Math run fields)=%+v, %v, want one repair", applied, err)
	}
	if after := readCQRWSTDocumentXML(t, path); after != strings.Replace(before, `<w:t>VIII</w:t>`, `<w:t>IX</w:t>`, 1) {
		t.Error("ApplyObservedTOCPageCaches(unrelated Math run fields) changed math or other XML")
	}
}
