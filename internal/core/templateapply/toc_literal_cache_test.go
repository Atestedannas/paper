package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func literalTOCTestDocument(t *testing.T, paragraphAttributes, entry string) (string, string) {
	t.Helper()
	if entry == "" {
		entry = `<w:hyperlink w:anchor="__RefHeading___Toc14716"><w:r><w:t>参考文献</w:t></w:r><w:r><w:rPr><w:b w:val="false"/></w:rPr><w:tab/><w:t>30</w:t></w:r></w:hyperlink>`
	}
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:sdt><w:sdtContent><w:p` + paragraphAttributes + `><w:pPr><w:tabs><w:tab w:val="right" w:pos="9070" w:leader="dot"/></w:tabs></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">TOC \o "1-3" \h \u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` + entry + `<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:sdtContent></w:sdt><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:bookmarkStart w:id="60" w:name="__RefHeading___Toc14716"/><w:bookmarkEnd w:id="60"/><w:r><w:t>参考文献</w:t></w:r></w:p></w:body></w:document>`
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml":        document,
		"word/media/protected.bin": "preserved media bytes",
		"word/custom.xml":          `<other xmlns="urn:protected">unchanged</other>`,
	})
	return path, document
}

func literalTOCEvidence(t *testing.T, path string, target TOCPageCacheTarget) TOCPageEvidence {
	t.Helper()
	evidence := TOCPageEvidence{PDFSHA256: strings.Repeat("a", 64), Engine: "test renderer", PageCount: 39,
		Observations: []TOCPageObservation{{NodeID: target.NodeID, Anchor: target.Anchor, CachedText: target.CachedText, CachedPage: target.CachedPage, PageLabel: "31", PhysicalPage: 38}}}
	bindObservedTOCTestSHA(t, path, &evidence)
	return evidence
}

func TestObservedNativeTOCLiteralCacheWithoutParagraphID(t *testing.T) {
	path, before := literalTOCTestDocument(t, "", "")
	targets, err := InspectTOCPageCaches(before)
	if err != nil || len(targets) != 1 {
		t.Fatalf("InspectTOCPageCaches(native literal without paraId) = %v, %v, want one target", targets, err)
	}
	target := targets[0]
	if target.NodeID != "toc:__RefHeading___Toc14716" || target.Anchor != "__RefHeading___Toc14716" || target.Title != "参考文献" || target.CachedPage != "30" || target.ReviewReason != "" {
		t.Fatalf("InspectTOCPageCaches(native literal without paraId) = %+v, want stable anchor identity and eligible 参考文献/30", target)
	}
	evidence := literalTOCEvidence(t, path, target)
	applied, err := ApplyObservedTOCPageCaches(path, evidence)
	if err != nil || len(applied) != 1 {
		t.Fatalf("ApplyObservedTOCPageCaches(native literal30->31) = %v, %v, want one repair", applied, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	if want := strings.Replace(before, `<w:t>30</w:t>`, `<w:t>31</w:t>`, 1); after != want {
		t.Error("ApplyObservedTOCPageCaches(native literal30->31) changed XML besides the exact page text")
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for part, want := range map[string]string{"word/media/protected.bin": "preserved media bytes", "word/custom.xml": `<other xmlns="urn:protected">unchanged</other>`} {
		if got, ok := pkg.Get(part); !ok || string(got) != want {
			t.Errorf("ApplyObservedTOCPageCaches(native literal) part %s = %q, %t, want unchanged %q", part, got, ok, want)
		}
	}
	updated, err := InspectTOCPageCaches(after)
	if err != nil || len(updated) != 1 || updated[0].NodeID != target.NodeID || updated[0].CachedPage != "31" || updated[0].ReviewReason != "" {
		t.Errorf("InspectTOCPageCaches(updated literal) = %v, %v, want same identity and cache31", updated, err)
	}
	if _, err := ApplyObservedTOCPageCaches(path, evidence); err == nil {
		t.Error("ApplyObservedTOCPageCaches(stale literal evidence) succeeded, want rejection")
	}
}

func TestObservedNativeTOCLiteralCacheWithValidParagraphID(t *testing.T) {
	path, before := literalTOCTestDocument(t, ` w14:paraId="ABC103"`, "")
	targets, err := InspectTOCPageCaches(before)
	if err != nil || len(targets) != 1 || targets[0].NodeID != "p:ABC103" || targets[0].ReviewReason != "" {
		t.Fatalf("InspectTOCPageCaches(native literal with paraId) = %v, %v, want eligible p:ABC103", targets, err)
	}
	if applied, err := ApplyObservedTOCPageCaches(path, literalTOCEvidence(t, path, targets[0])); err != nil || len(applied) != 1 {
		t.Errorf("ApplyObservedTOCPageCaches(native literal with paraId) = %v, %v, want one repair", applied, err)
	}
}

func TestInspectTOCPageCachesRetainsUnlinkedNativeResultRow(t *testing.T) {
	_, raw := literalTOCTestDocument(t, "", "")
	raw = strings.Replace(raw, `<w:hyperlink w:anchor="__RefHeading___Toc14716">`, "", 1)
	raw = strings.Replace(raw, `</w:hyperlink>`, "", 1)
	targets, err := InspectTOCPageCaches(raw)
	if err != nil || len(targets) != 1 {
		t.Fatalf("InspectTOCPageCaches(unlinked native result)=%v,%v, want one retained unsupported row", targets, err)
	}
	if targets[0].ReviewReason == "" {
		t.Error("InspectTOCPageCaches(unlinked native result) lost missing-link review, want rejection")
	}
}

func TestObservedNativeTOCLiteralCacheRejectsDuplicateBookmarkInsideCache(t *testing.T) {
	path, raw := literalTOCTestDocument(t, "", "")
	raw = strings.Replace(raw, `<w:hyperlink w:anchor=`, `<w:bookmarkStart w:id="61" w:name="__RefHeading___Toc14716"/><w:bookmarkEnd w:id="61"/><w:hyperlink w:anchor=`, 1)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := pkg.Set("word/document.xml", []byte(raw)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	targets, err := InspectTOCPageCaches(raw)
	if err != nil || len(targets) != 1 {
		t.Fatalf("InspectTOCPageCaches(duplicate cache bookmark)=%v,%v, want one retained review entry", targets, err)
	}
	if targets[0].ReviewReason == "" {
		t.Error("InspectTOCPageCaches(duplicate cache bookmark) accepted ambiguous native target, want review")
	}
}

func TestObservedNativeTOCLiteralCacheRejectsAmbiguousPatterns(t *testing.T) {
	for _, kind := range []string{"missing tab", "two tabs", "text tab", "split page", "mixed page", "trailing text", "duplicate link", "duplicate target", "bookmark inside cache", "unclosed field", "manual entry", "missing bookmark", "invalid id", "foreign id", "empty id", "mixed id", "external link", "comment", "CDATA", "revision", "extra page field"} {
		t.Run(kind, func(t *testing.T) {
			path, before := literalTOCTestDocument(t, "", "")
			start := strings.Index(before, `<w:hyperlink`)
			end := strings.Index(before, `</w:hyperlink>`) + len(`</w:hyperlink>`)
			entry := before[start:end]
			switch kind {
			case "missing tab":
				before = strings.Replace(before, `<w:tab/><w:t>30`, `<w:t>30`, 1)
			case "two tabs":
				before = strings.Replace(before, `<w:tab/><w:t>30`, `<w:tab/><w:tab/><w:t>30`, 1)
			case "text tab":
				before = strings.Replace(before, `<w:tab/><w:t>30`, "<w:t>\t30", 1)
			case "split page":
				before = strings.Replace(before, `<w:t>30</w:t>`, `<w:t>3</w:t><w:t>0</w:t>`, 1)
			case "mixed page":
				before = strings.Replace(before, `<w:t>30</w:t>`, `<w:t>30abc</w:t>`, 1)
			case "trailing text":
				before = strings.Replace(before, `<w:t>30</w:t>`, `<w:t>30</w:t><w:t>extra</w:t>`, 1)
			case "duplicate link":
				before = strings.Replace(before, entry, entry+entry, 1)
			case "duplicate target":
				before = strings.Replace(before, `</w:sdtContent>`, `<w:p w14:paraId="ABC105">`+entry+`</w:p></w:sdtContent>`, 1)
				before = strings.Replace(before, `<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`, `</w:p>`, 1)
				before = strings.Replace(before, `</w:sdtContent>`, `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:sdtContent>`, 1)
			case "bookmark inside cache":
				before = strings.Replace(before, `<w:bookmarkStart w:id="60" w:name="__RefHeading___Toc14716"/>`, "", 1)
				before = strings.Replace(before, entry, `<w:bookmarkStart w:id="60" w:name="__RefHeading___Toc14716"/>`+entry, 1)
			case "unclosed field":
				before = strings.Replace(before, `<w:r><w:fldChar w:fldCharType="end"/></w:r>`, "", 1)
			case "manual entry":
				before = strings.Replace(before, `>TOC \o`, `>OTHER \o`, 1)
			case "missing bookmark":
				before = strings.Replace(before, `w:name="__RefHeading___Toc14716"`, `w:name="other"`, 1)
			case "invalid id":
				before = strings.Replace(before, `<w:p><w:pPr>`, `<w:p w14:paraId="invalid"><w:pPr>`, 1)
			case "foreign id":
				before = strings.Replace(before, `<w:p><w:pPr>`, `<w:p xmlns:x="urn:foreign" x:paraId="ABC103"><w:pPr>`, 1)
			case "empty id":
				before = strings.Replace(before, `<w:p><w:pPr>`, `<w:p w14:paraId=""><w:pPr>`, 1)
			case "mixed id":
				before = strings.Replace(before, `<w:p><w:pPr>`, `<w:p w14:paraId="ABC103" w:paraId="ABC105"><w:pPr>`, 1)
			case "external link":
				before = strings.Replace(before, `<w:hyperlink w:anchor=`, `<w:hyperlink r:id="external" w:anchor=`, 1)
			case "comment":
				before = strings.Replace(before, `<w:t>30</w:t>`, `<w:t>30<!--keep--></w:t>`, 1)
			case "CDATA":
				before = strings.Replace(before, `<w:t>30</w:t>`, `<w:t><![CDATA[30]]></w:t>`, 1)
			case "revision":
				before = strings.Replace(before, entry, `<w:ins>`+entry+`</w:ins>`, 1)
			case "extra page field":
				before = strings.Replace(before, `<w:t>30</w:t>`, `<w:t>30</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGEREF __RefHeading___Toc14716</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:fldChar w:fldCharType="end"/>`, 1)
			}
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			pkg.Set("word/document.xml", []byte(before))
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			targets, inspectErr := InspectTOCPageCaches(before)
			if inspectErr == nil {
				for _, target := range targets {
					if target.ReviewReason == "" {
						t.Errorf("InspectTOCPageCaches(%s) = %+v, want rejection or review", kind, target)
					}
				}
			}
			evidence := literalTOCEvidence(t, path, TOCPageCacheTarget{NodeID: "toc:__RefHeading___Toc14716", Anchor: "__RefHeading___Toc14716", CachedText: "参考文献30", CachedPage: "30"})
			if repairs, err := ApplyObservedTOCPageCaches(path, evidence); err == nil {
				t.Errorf("ApplyObservedTOCPageCaches(%s) = %v, want rejection", kind, repairs)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(original, after) {
				t.Errorf("ApplyObservedTOCPageCaches(%s) changed package bytes despite rejection", kind)
			}
		})
	}
}
