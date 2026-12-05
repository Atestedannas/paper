package fileprocessor

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyTemplateHeaderFooterMaterializesPageSamplesWithFormatSwitches(t *testing.T) {
	begin := `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`
	instruction := func(value string) string {
		return `<w:r><w:instrText xml:space="preserve">` + value + `</w:instrText></w:r>`
	}
	cache := `<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>2</w:t></w:r>`
	end := `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	page := begin + instruction(`PAGE   \* MERGEFORMAT`) + cache + end
	control := func(properties, content string) string {
		return `<w:sdt><w:sdtPr>` + properties + `</w:sdtPr><w:sdtEndPr><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:cs="Times New Roman"/><w:sz w:val="21"/><w:szCs w:val="21"/></w:rPr></w:sdtEndPr><w:sdtContent><w:p>` + content + `</w:p></w:sdtContent></w:sdt>`
	}
	gallery := `<w:id w:val="237989422"/><w:docPartObj><w:docPartGallery w:val="Page Numbers (Bottom of Page)"/><w:docPartUnique/></w:docPartObj>`
	for _, tc := range []struct {
		name, original string
		wantPage       bool
		block          bool
	}{
		{name: "Word page number building block", original: control(gallery, page), wantPage: true, block: true},
		{name: "data bound building block", original: control(gallery+`<w:dataBinding w:xpath="/number" w:storeItemID="binding"/>`, page), block: true},
		{name: "locked building block", original: control(gallery+`<w:lock w:val="sdtLocked"/>`, page), block: true},
		{name: "placeholder building block", original: control(gallery+`<w:placeholder><w:docPart w:val="placeholder"/></w:placeholder>`, page), block: true},
		{name: "showing placeholder building block", original: control(gallery+`<w:showingPlcHdr/>`, page), block: true},
		{name: "arbitrary building block", original: control(`<w:docPartObj><w:docPartGallery w:val="Custom"/></w:docPartObj>`, page), block: true},
		{name: "gallery missing building block", original: control(``, page), block: true},
		{name: "page building block with text", original: control(gallery, page+`<w:r><w:t>Confidential</w:t></w:r>`), block: true},
		{name: "page building block with numpages", original: control(gallery, begin+instruction(`NUMPAGES`)+cache+end), block: true},
		{name: "page building block with drawing", original: control(gallery, page+`<w:r><w:drawing/></w:r>`), block: true},
		{name: "field ending outside building block", original: control(gallery, begin+instruction(`PAGE`)+cache) + `<w:p>` + end + `</w:p>`, block: true},
		{name: "field beginning outside building block", original: `<w:p>` + begin + instruction(`PAGE`) + `</w:p>` + control(gallery, cache+end), block: true},
		{name: "nested page building block", original: control(gallery, control(gallery, page)), block: true},
		{name: "complex mergeformat", original: begin + instruction(`PAGE   \* MERGEFORMAT`) + cache + end, wantPage: true},
		{name: "split instruction and mixed case", original: begin + instruction(`pa`) + instruction(`ge \* mer`) + instruction(`geFormat`) + cache + end, wantPage: true},
		{name: "simple charformat", original: `<w:fldSimple w:instr=" pAgE \* cHaRfOrMaT "><w:r><w:t>2</w:t></w:r></w:fldSimple>`, wantPage: true},
		{name: "paired formatting switches", original: begin + instruction(`PAGE \* CHARFORMAT \* MERGEFORMAT`) + cache + end, wantPage: true},
		{name: "attached switch argument", original: begin + instruction(`PAGE \*MERGEFORMAT`) + cache + end, wantPage: true},
		{name: "seq", original: begin + instruction(`SEQ Figure \* MERGEFORMAT`) + cache + end},
		{name: "ref", original: begin + instruction(`REF bookmark \* MERGEFORMAT`) + cache + end},
		{name: "date", original: begin + instruction(`DATE \* MERGEFORMAT`) + cache + end},
		{name: "numpages", original: begin + instruction(`NUMPAGES \* MERGEFORMAT`) + cache + end},
		{name: "sectionpages", original: begin + instruction(`SECTIONPAGES \* MERGEFORMAT`) + cache + end},
		{name: "pageref", original: begin + instruction(`PAGEREF bookmark \* MERGEFORMAT`) + cache + end},
		{name: "pages prefix", original: begin + instruction(`PAGES \* MERGEFORMAT`) + cache + end},
		{name: "mixed page and numpages", original: begin + instruction(`PAGE \* MERGEFORMAT`) + cache + end + begin + instruction(`NUMPAGES`) + cache + end},
		{name: "extra field token", original: begin + instruction(`PAGE \* MERGEFORMAT SEQ`) + cache + end},
		{name: "missing switch argument", original: begin + instruction(`PAGE \*`) + cache + end},
		{name: "unknown switch", original: begin + instruction(`PAGE \* UNKNOWN`) + cache + end},
		{name: "unclosed field", original: begin + instruction(`PAGE \* MERGEFORMAT`) + cache},
		{name: "nested field", original: begin + instruction(`PAGE \* MERGEFORMAT`) + begin + instruction(`PAGE`) + cache + end + cache + end},
		{name: "independent footer text", original: begin + instruction(`PAGE \* MERGEFORMAT`) + cache + end + `<w:r><w:t>Confidential</w:t></w:r>`},
		{name: "independent footer number", original: begin + instruction(`PAGE \* MERGEFORMAT`) + cache + end + `<w:r><w:t>2026</w:t></w:r>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			templatePath, outputPath := filepath.Join(dir, "template.docx"), filepath.Join(dir, "output.docx")
			base := func(footer string) map[string][]byte {
				return map[string][]byte{
					"[Content_Types].xml":          []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`),
					"word/document.xml":            []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:sectPr><w:footerReference w:type="default" r:id="footer"/><w:pgNumType w:fmt="decimal"/></w:sectPr></w:body></w:document>`),
					"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="footer" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`),
					"word/settings.xml":            []byte(`<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`),
					"word/footer1.xml":             []byte(`<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + footer + `</w:ftr>`),
				}
			}
			body := tc.original
			if !tc.block {
				body = `<w:p>` + body + `</w:p>`
			}
			original := base(body)
			if err := writeDocxEntries(outputPath, original); err != nil {
				t.Fatal(err)
			}
			if err := writeDocxEntries(templatePath, base(`<w:p><w:r><w:t>3</w:t></w:r></w:p>`)); err != nil {
				t.Fatal(err)
			}
			if err := CopyTemplateHeaderFooter(templatePath, outputPath, nil); err != nil {
				t.Fatalf("CopyTemplateHeaderFooter(%s) error = %v, want nil", tc.name, err)
			}
			entries, err := readDocxEntries(outputPath)
			if err != nil {
				t.Fatal(err)
			}
			sections := describeStrictSections(string(entries["word/document.xml"]))
			if len(sections) != 1 {
				t.Fatalf("CopyTemplateHeaderFooter(%s) sections = %d, want 1", tc.name, len(sections))
			}
			parts := resolveDocumentHeaderFooterPartNames(entries, sections[0].Refs)
			if len(parts) != 1 || parts[0] == "word/footer1.xml" {
				t.Fatalf("CopyTemplateHeaderFooter(%s) footer parts = %v, want distinct copied footer", tc.name, parts)
			}
			// Decode the generated field independently of the eligibility predicate.
			decoder := xml.NewDecoder(bytes.NewReader(entries[parts[0]]))
			var instructions, markers []string
			for {
				token, err := decoder.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				element, ok := token.(xml.StartElement)
				if !ok || element.Name.Space != "http://schemas.openxmlformats.org/wordprocessingml/2006/main" {
					continue
				}
				if element.Name.Local == "instrText" {
					var value string
					if err := decoder.DecodeElement(&value, &element); err != nil {
						t.Fatal(err)
					}
					instructions = append(instructions, strings.TrimSpace(value))
				} else if element.Name.Local == "fldChar" {
					for _, attr := range element.Attr {
						if attr.Name.Local == "fldCharType" {
							markers = append(markers, attr.Value)
						}
					}
				}
			}
			gotPage := strings.Join(instructions, " ") == "PAGE" && strings.Join(markers, " ") == "begin separate end"
			if gotPage != tc.wantPage {
				t.Errorf("CopyTemplateHeaderFooter(%s) PAGE field = %t (instructions %v, markers %v), want %t", tc.name, gotPage, instructions, markers, tc.wantPage)
			}
			if !bytes.Equal(entries["word/footer1.xml"], original["word/footer1.xml"]) {
				t.Errorf("CopyTemplateHeaderFooter(%s) original footer changed, want identical original bytes", tc.name)
			}
			sectPr := extractSectPrBlocks(string(entries["word/document.xml"]))[0]
			if !strings.Contains(sectPr, `<w:pgNumType w:fmt="decimal"/>`) || strings.Contains(sectPr, `w:start=`) {
				t.Errorf("CopyTemplateHeaderFooter(%s) section numbering = %s, want decimal with no restart", tc.name, sectPr)
			}
		})
	}
}

func TestCopyTemplateHeaderFooterMaterializesCQGoldPageFooters(t *testing.T) {
	sourcePath, templatePath := os.Getenv("PAPER_CQ_GOLD_DOCX"), os.Getenv("PAPER_CQ_TEMPLATE_DOCX")
	if sourcePath == "" || templatePath == "" {
		t.Skip("set PAPER_CQ_GOLD_DOCX and PAPER_CQ_TEMPLATE_DOCX for the inspected source/template feedback loop")
	}
	original, err := readDocxEntries(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(t.TempDir(), "copied.docx")
	if err := writeDocxEntries(outputPath, original); err != nil {
		t.Fatal(err)
	}
	if err := CopyTemplateHeaderFooter(templatePath, outputPath, nil); err != nil {
		t.Fatalf("CopyTemplateHeaderFooter(gold, template) error = %v, want nil", err)
	}
	entries, err := readDocxEntries(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	sections := describeStrictSections(string(entries["word/document.xml"]))
	if len(sections) < 2 {
		t.Fatalf("CopyTemplateHeaderFooter(gold, template) sections = %d, want at least 2", len(sections))
	}
	for index, section := range sections[len(sections)-2:] {
		parts := resolveDocumentHeaderFooterPartNames(entries, section.Refs)
		footerFound := false
		for _, part := range parts {
			if !strings.HasPrefix(part, "word/footer") {
				continue
			}
			footerFound = true
			if !bytes.Contains(entries[part], []byte(" PAGE ")) {
				t.Errorf("CopyTemplateHeaderFooter(gold, template) tail section %d footer %s has no materialized PAGE field", index, part)
			}
		}
		if !footerFound {
			t.Errorf("CopyTemplateHeaderFooter(gold, template) tail section %d has no footer, want copied PAGE footer", index)
		}
	}
	if !bytes.Equal(entries["word/footer4.xml"], original["word/footer4.xml"]) {
		t.Error("CopyTemplateHeaderFooter(gold, template) changed original footer4.xml, want identical original bytes")
	}
}
