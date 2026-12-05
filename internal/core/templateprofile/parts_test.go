package templateprofile

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestExtractPartRefactorGoldenProfile(t *testing.T) {
	templatePath := filepath.Join(t.TempDir(), "template.docx")
	writePartExtractorFixture(t, templatePath)
	profile, err := Extract(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	profile.TemplateSHA = ""
	if profile.Version != Version {
		t.Fatalf("extractor version = %q, want %q", profile.Version, Version)
	}
	// This fixture asserts extracted content, independent of cache revisions.
	// Effective bold now includes inherited/default-off values and per-source evidence.
	if got := profile.Styles["body_start"]; !got.Bold || !got.BoldSet {
		t.Fatalf("heading bold = %#v, want inherited true", got)
	}
	if got := profile.Styles["body_start"]; got.FontSizeHalfPt != "30" || got.FontASCII != "Minor Latin" || got.FontEastAsia != "Minor Hans" {
		t.Fatalf("heading formatting = %#v, want 15pt and theme-resolved Minor Latin/Minor Hans", got)
	}
	// This fixture declares no pagination flags. Check the new evidence, then
	// compare the original projection against its unchanged content baseline.
	for _, name := range []string{"KeepNext", "KeepLines", "WidowControl", "LeftTwips", "RightTwips", "LeftChars", "RightChars", "HangingTwips", "HangingChars"} {
		want := PropertyEvidence{State: "unspecified", Source: "no_declaration"}
		if got := profile.Styles["body_start"].PropertyEvidence[name]; got != want {
			t.Errorf("heading %s evidence = %+v, want %+v", name, got, want)
		}
		for role, rule := range profile.Styles {
			evidenceMaps := []map[string]PropertyEvidence{rule.PropertyEvidence}
			for _, source := range rule.Sources {
				evidenceMaps = append(evidenceMaps, source.PropertyEvidence)
			}
			for _, evidence := range evidenceMaps {
				if got, exists := evidence[name]; exists {
					if got != want {
						t.Errorf("%s %s evidence = %+v, want %+v", role, name, got, want)
					}
					delete(evidence, name)
				}
			}
		}
	}
	// Chinese abstract flow is now sampled too. This fixture has no boundary
	// evidence, so retain the explicit unknown observation without forcing a page.
	wantChineseFlow := SectionRule{Label: "abstract_cn", DetectedFrom: "not_found"}
	if got, exists := profile.Sections["abstract_cn"]; !exists || got != wantChineseFlow {
		t.Errorf("Extract(part fixture).Sections[abstract_cn] = (%+v, exists=%v), want %+v", got, exists, wantChineseFlow)
	}
	// Keep the old part-refactor projection and hash unchanged; the added
	// Chinese-flow observation is independently asserted above.
	delete(profile.Sections, "abstract_cn")
	profile.Version = "template-profile-v6"
	got := fmt.Sprintf("%x", sha256.Sum256([]byte(Marshal(profile))))
	const want = "eb768d0b7dcdd5eae4881c3b94072ba88e8f506dc0bcc0e217f022c0e02a32bd"
	if got != want {
		t.Fatalf("Extract output changed during part refactor: got %s want %s", got, want)
	}
}

func TestTemplatePartExtractorsPreservePartSources(t *testing.T) {
	templatePath := filepath.Join(t.TempDir(), "template.docx")
	writePartExtractorFixture(t, templatePath)
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := extractTemplateParts(pkg)
	if err != nil {
		t.Fatal(err)
	}
	for label, part := range map[string]templatePart{
		"document":      parts.Document,
		"relationships": parts.DocumentRelationships,
		"styles":        parts.Styles,
		"numbering":     parts.Numbering,
		"theme":         parts.Theme,
	} {
		if part.Name == "" || part.XML == "" {
			t.Fatalf("%s source missing: %#v", label, part)
		}
	}
	if parts.Document.Name != "word/document.xml" ||
		parts.DocumentRelationships.Name != "word/_rels/document.xml.rels" ||
		parts.Styles.Name != "word/styles.xml" ||
		parts.Numbering.Name != "word/numbering.xml" ||
		parts.Theme.Name != "word/theme/theme1.xml" {
		t.Fatalf("wrong fixed part sources: %#v", parts)
	}
	if len(parts.Headers) != 1 || parts.Headers[0].Name != "word/header1.xml" ||
		len(parts.Footers) != 1 || parts.Footers[0].Name != "word/footer1.xml" {
		t.Fatalf("wrong header/footer sources: headers=%#v footers=%#v", parts.Headers, parts.Footers)
	}
	document, err := extractDocumentPart(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if document != parts.Document ||
		extractStylesPart(pkg) != parts.Styles ||
		extractNumberingPart(pkg) != parts.Numbering ||
		extractThemePart(pkg) != parts.Theme ||
		!reflect.DeepEqual(extractHeaderParts(pkg), parts.Headers) ||
		!reflect.DeepEqual(extractFooterParts(pkg), parts.Footers) {
		t.Fatal("aggregate part extraction diverged from independent extractors")
	}
}

func writePartExtractorFixture(t *testing.T, templatePath string) {
	t.Helper()
	writeDocxEntries(t, templatePath, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			`<w:p><w:r><w:t>&#25688;&#35201;</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:pStyle w:val="Heading1"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>1 Introduction</w:t></w:r></w:p>` +
			`<w:sectPr><w:headerReference w:type="default" r:id="rIdHeader"/><w:footerReference w:type="default" r:id="rIdFooter"/></w:sectPr>` +
			`</w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="rIdHeader" Target="header1.xml"/><Relationship Id="rIdFooter" Target="footer1.xml"/></Relationships>`,
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
			`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:asciiTheme="minorAscii" w:eastAsiaTheme="minorEastAsia"/><w:lang w:eastAsia="zh-CN"/></w:rPr></w:rPrDefault></w:docDefaults>` +
			`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="Heading 1"/><w:rPr><w:b/><w:sz w:val="30"/></w:rPr></w:style></w:styles>`,
		"word/numbering.xml":    `<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/><w:pStyle w:val="Heading1"/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`,
		"word/theme/theme1.xml": `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:fontScheme><a:majorFont><a:latin typeface="Major Latin"/></a:majorFont><a:minorFont><a:latin typeface="Minor Latin"/><a:font script="Hans" typeface="Minor Hans"/></a:minorFont></a:fontScheme></a:themeElements></a:theme>`,
		"word/header1.xml":      `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>fixture header</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml":      `<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:instrText> PAGE </w:instrText></w:r></w:p></w:ftr>`,
	})
}
