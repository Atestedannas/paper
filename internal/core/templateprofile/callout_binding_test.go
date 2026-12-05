package templateprofile

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestExtractParagraphHostAndCalloutsDeduplicatesFallback(t *testing.T) {
	rawPara := `<w:p xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:v="urn:schemas-microsoft-com:vml">` +
		`<mc:AlternateContent>` +
		`<mc:Choice Requires="wps"><w:drawing><w:txbxContent><w:p><w:r><w:t>三号黑体，居中（中间间隔两字符）</w:t></w:r></w:p></w:txbxContent></w:drawing></mc:Choice>` +
		`<mc:Fallback><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:r><w:t>三号黑体，居中（中间间隔两字符）</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></mc:Fallback>` +
		`</mc:AlternateContent>` +
		`<w:r><w:t>摘  要</w:t></w:r></w:p>`

	host, callouts := ExtractParagraphHostAndCallouts(rawPara)
	if host != "摘  要" {
		t.Errorf("ExtractParagraphHostAndCallouts() host = %q, want %q", host, "摘  要")
	}
	if len(callouts) != 1 || callouts[0] != "三号黑体，居中（中间间隔两字符）" {
		t.Errorf("ExtractParagraphHostAndCallouts() callouts = %#v, want single deduplicated item", callouts)
	}

	parsed := ParseCalloutFormatRule(callouts[0])
	if parsed.FontEastAsia != "黑体" || parsed.FontSizeHalfPt != "32" || parsed.Alignment != "center" || !parsed.TwoCharCenterTitleSpace {
		t.Errorf("ParseCalloutFormatRule(%q) = %+v, want 黑体/32/center/TwoCharCenterTitleSpace", callouts[0], parsed)
	}
}

func TestStripInstructionCalloutsPreservesRealImagesAndValidXML(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">` +
		`<w:body>` +
		`<w:p><mc:AlternateContent><mc:Choice><w:drawing><w:txbxContent><w:p><w:r><w:t>小四号宋体，首行缩进两字符</w:t></w:r></w:p></w:txbxContent></w:drawing></mc:Choice></mc:AlternateContent><w:r><w:t>正文内容</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><w:inline><w:docPr id="1" name="Picture 1"/></w:inline></w:drawing></w:r></w:p>` +
		`</w:body></w:document>`

	cleaned, removed := StripInstructionCalloutsFromXML(docXML)
	if removed != 1 {
		t.Fatalf("StripInstructionCalloutsFromXML() removed = %d, want 1", removed)
	}
	if strings.Contains(cleaned, "小四号宋体") {
		t.Errorf("StripInstructionCalloutsFromXML() left instruction text in %s", cleaned)
	}
	if !strings.Contains(cleaned, `name="Picture 1"`) || !strings.Contains(cleaned, "正文内容") {
		t.Errorf("StripInstructionCalloutsFromXML() stripped real image or host text: %s", cleaned)
	}
	decoder := xml.NewDecoder(strings.NewReader(cleaned))
	for {
		if _, err := decoder.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("cleaned XML is malformed: %v\n%s", err, cleaned)
		}
	}
}

func TestRealCQTemplateCalloutBindingsAndStrip(t *testing.T) {
	cqPath := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	if _, err := os.Stat(cqPath); err != nil {
		t.Skipf("real CQ template unavailable: %v", err)
	}
	pkg, err := ooxmlpkg.Open(cqPath)
	if err != nil {
		t.Fatalf("Open(%s): %v", cqPath, err)
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing word/document.xml")
	}
	docXML := string(docBytes)
	scope, _ := SelectTemplateScope(collectParagraphs(docXML))
	bindings := ExtractCalloutRoleBindings(docXML, &scope, SampleScience)
	if len(bindings) < 5 {
		t.Fatalf("ExtractCalloutRoleBindings(cq science) len = %d, want >= 5", len(bindings))
	}

	foundAbstractCN := false
	for _, b := range bindings {
		if b.Role == "abstract_cn" && b.Parsed.FontEastAsia == "黑体" && b.Parsed.FontSizeHalfPt == "32" {
			foundAbstractCN = true
		}
	}
	if !foundAbstractCN {
		t.Errorf("ExtractCalloutRoleBindings(cq science) did not bind abstract_cn callout (三号黑体): %+v", bindings)
	}

	cleaned, removed := StripInstructionCalloutsFromXML(docXML)
	if removed < 20 {
		t.Errorf("StripInstructionCalloutsFromXML(cq) removed = %d, want >= 20", removed)
	}
	decoder := xml.NewDecoder(strings.NewReader(cleaned))
	for {
		if _, err := decoder.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("stripped CQ document.xml is malformed: %v", err)
		}
	}
}
