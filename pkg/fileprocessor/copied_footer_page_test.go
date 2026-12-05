package fileprocessor

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCopiedFooterUsesDestinationPartAndPreservesOriginal(t *testing.T) {
	for _, tc := range []struct {
		name, original string
		wantPage       bool
	}{
		{"original PAGE field", `<w:fldSimple w:instr=" PAGE "><w:r><w:t>10</w:t></w:r></w:fldSimple>`, true},
		{"original static number", `<w:r><w:t>7</w:t></w:r>`, false},
		{"original unrelated field", `<w:fldSimple w:instr=" SEQ Figure "><w:r><w:t>7</w:t></w:r></w:fldSimple>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			templatePath, outputPath := filepath.Join(dir, "template.docx"), filepath.Join(dir, "output.docx")
			base := func(footer string) map[string][]byte {
				return map[string][]byte{
					"[Content_Types].xml":          []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`),
					"word/document.xml":            []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:sectPr><w:footerReference w:type="default" r:id="footer"/></w:sectPr></w:body></w:document>`),
					"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="footer" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`),
					"word/footer1.xml":             []byte(`<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p>` + footer + `</w:p></w:ftr>`),
				}
			}
			original := base(tc.original)
			if err := writeDocxEntries(outputPath, original); err != nil {
				t.Fatal(err)
			}
			if err := writeDocxEntries(templatePath, base(`<w:r><w:t>3</w:t></w:r>`)); err != nil {
				t.Fatal(err)
			}
			if err := copyTemplateHeaderFooterPackage(templatePath, outputPath); err != nil {
				t.Fatal(err)
			}
			entries, err := readDocxEntries(outputPath)
			if err != nil {
				t.Fatal(err)
			}
			refs := describeStrictSections(string(entries["word/document.xml"]))[0].Refs
			parts := resolveDocumentHeaderFooterPartNames(entries, refs)
			if len(parts) != 1 || parts[0] == "word/footer1.xml" {
				t.Fatalf("copyTemplateHeaderFooterPackage(%s) parts = %v, want distinct copied footer", tc.name, parts)
			}
			if got := strings.Contains(string(entries[parts[0]]), " PAGE "); got != tc.wantPage {
				t.Errorf("copyTemplateHeaderFooterPackage(%s) copied PAGE = %t, want %t", tc.name, got, tc.wantPage)
			}
			if got := string(entries["word/footer1.xml"]); got != string(original["word/footer1.xml"]) {
				t.Errorf("copyTemplateHeaderFooterPackage(%s) changed original footer, want original part bytes preserved", tc.name)
			}
		})
	}
}

func TestTemplateDefaultFooterInheritanceAndExplicitBlank(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		section := `<w:sectPr><w:headerReference w:type="default" r:id="englishHeader"/>`
		want := `r:id="romanFooter"`
		if explicit {
			section += `<w:footerReference w:type="default" r:id="blankFooter"/>`
			want = `r:id="blankFooter"`
		}
		xml := `<w:document><w:body><w:p><w:r><w:t>Cover</w:t></w:r></w:p><w:p><w:pPr><w:sectPr/></w:pPr></w:p>` +
			`<w:p><w:r><w:t>摘要</w:t></w:r></w:p><w:p><w:pPr><w:sectPr><w:footerReference w:type="default" r:id="romanFooter"/></w:sectPr></w:pPr></w:p>` +
			`<w:p><w:r><w:t>Abstract</w:t></w:r></w:p>` + section + `</w:sectPr></w:body></w:document>`
		got := mapTemplateSectionHeaderFooterRefs(xml, xml)
		if len(got) != 3 || !strings.Contains(strings.Join(got[2], ""), want) {
			t.Errorf("mapTemplateSectionHeaderFooterRefs(explicit=%t) = %v, want English section footer %s", explicit, got, want)
		}
	}
}

func TestFooterContainsOnlyCompletePageFields(t *testing.T) {
	simple := `<w:fldSimple w:instr=" PAGE "><w:r><w:t>10</w:t></w:r></w:fldSimple>`
	begin := `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`
	code := `<w:r><w:instrText xml:space="preserve"> PAGE </w:instrText></w:r>`
	separate := `<w:r><w:fldChar w:fldCharType="separate"/></w:r>`
	cache := `<w:r><w:t>IV</w:t></w:r>`
	end := `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	complex := begin + code + separate + cache + end
	drawing := `<w:r><w:drawing><wp:anchor><a:graphic><a:graphicData><wps:wsp><wps:txbx><w:txbxContent><w:p>` + complex + `</w:p></w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r>`
	positionedDrawing := strings.Replace(drawing, `<wp:anchor>`, `<wp:anchor><wp:positionH relativeFrom="margin"><wp:align>center</wp:align></wp:positionH><wp:positionV relativeFrom="paragraph"><wp:posOffset>635</wp:posOffset></wp:positionV>`, 1)
	vml := `<w:r><w:pict><v:rect><v:textbox><w:txbxContent><w:p>` + simple + `</w:p></w:txbxContent></v:textbox></v:rect></w:pict></w:r>`
	emptyDrawing := strings.Replace(drawing, complex, "", 1)
	emptyDrawing = strings.Replace(emptyDrawing, `<wps:wsp>`, `<wps:wsp><wps:spPr><a:solidFill><a:srgbClr val="FFFFFF"><a:alpha val="0"/></a:srgbClr></a:solidFill></wps:spPr>`, 1)
	emptyVML := strings.Replace(strings.Replace(vml, simple, "", 1), `<v:rect>`, `<v:rect><v:fill opacity="0f"/>`, 1)
	for _, tc := range []struct {
		name, content string
		want          bool
	}{
		{name: "simple PAGE", content: simple, want: true},
		{name: "namespace alias PAGE", content: `<x:fldSimple xmlns:x="http://schemas.openxmlformats.org/wordprocessingml/2006/main" x:instr=" PAGE "><x:r><x:t>10</x:t></x:r></x:fldSimple>`, want: true},
		{name: "complete complex PAGE", content: complex, want: true},
		{name: "split instruction", content: begin + `<w:r><w:instrText> PA</w:instrText></w:r><w:r><w:instrText>GE </w:instrText></w:r>` + separate + cache + end, want: true},
		{name: "PAGE textbox DrawingML", content: drawing, want: true},
		{name: "positioned PAGE textbox DrawingML", content: positionedDrawing, want: true},
		{name: "transparent empty placeholders next to PAGE", content: `<mc:AlternateContent><mc:Choice Requires="wps">` + emptyDrawing + `</mc:Choice><mc:Fallback>` + emptyVML + `</mc:Fallback></mc:AlternateContent>` + simple, want: true},
		{name: "opaque empty textbox next to PAGE", content: strings.Replace(emptyDrawing, `val="0"`, `val="100000"`, 1) + simple},
		{name: "transparent placeholders without PAGE", content: emptyDrawing + emptyVML},
		{name: "invalid frame alignment", content: strings.Replace(positionedDrawing, ">center<", ">logo<", 1)},
		{name: "invalid frame offset", content: strings.Replace(positionedDrawing, ">635<", ">PAGE<", 1)},
		{name: "independent DrawingML text", content: simple + `<a:t>2024</a:t>`},
		{name: "PAGE textbox VML", content: vml, want: true},
		{name: "alternate complete representations", content: `<mc:AlternateContent><mc:Choice Requires="wps">` + drawing + `</mc:Choice><mc:Fallback>` + vml + `</mc:Fallback></mc:AlternateContent>`, want: true},
		{name: "outside whitespace", content: `<w:r><w:t xml:space="preserve"> </w:t></w:r>` + simple, want: true},
		{name: "static number", content: `<w:r><w:t>3</w:t></w:r>`},
		{name: "independent year next to PAGE", content: simple + `<w:r><w:t>2024</w:t></w:r>`},
		{name: "independent roman label next to PAGE", content: simple + `<w:r><w:t>IV</w:t></w:r>`},
		{name: "orphan PAGE instruction", content: code + cache},
		{name: "complex missing separator", content: begin + code + cache + end},
		{name: "complex missing end", content: begin + code + separate + cache},
		{name: "orphan end marker", content: simple + end},
		{name: "cache before separator", content: begin + code + cache + separate + cache + end},
		{name: "nested field", content: begin + code + separate + simple + cache + end},
		{name: "unrelated field", content: simple + `<w:fldSimple w:instr=" SEQ Figure "><w:r><w:t>3</w:t></w:r></w:fldSimple>`},
		{name: "empty PAGE cache", content: `<w:fldSimple w:instr=" PAGE "><w:r><w:t></w:t></w:r></w:fldSimple>`},
		{name: "revision ambiguity", content: `<w:ins>` + simple + `</w:ins>`},
		{name: "picture next to PAGE", content: simple + `<w:r><w:drawing><pic:pic><a:blip r:embed="logo"/></pic:pic></w:drawing></w:r>`},
		{name: "VML image next to PAGE", content: simple + `<w:r><w:pict><v:shape><v:imagedata r:id="logo"/></v:shape></w:pict></w:r>`},
		{name: "image fill on PAGE textbox", content: strings.Replace(vml, `<v:textbox>`, `<v:fill r:id="logo"/><v:textbox>`, 1)},
		{name: "object next to PAGE", content: simple + `<w:r><w:object/></w:r>`},
		{name: "nontext shape next to PAGE", content: simple + `<w:r><w:pict><v:rect/></w:pict></w:r>`},
		{name: "nested markup in text", content: `<w:fldSimple w:instr=" PAGE "><w:r><w:t>1<a:blip r:embed="logo"/></w:t></w:r></w:fldSimple>`},
		{name: "field across alternate branches", content: `<mc:AlternateContent><mc:Choice Requires="wps">` + begin + code + `</mc:Choice><mc:Fallback>` + separate + cache + end + `</mc:Fallback></mc:AlternateContent>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:v="urn:schemas-microsoft-com:vml" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><w:p>` + tc.content + `</w:p></w:ftr>`
			if got := footerContainsOnlyPageFields([]byte(raw)); got != tc.want {
				t.Errorf("footerContainsOnlyPageFields(%s)=%t, want %t", tc.name, got, tc.want)
			}
		})
	}
}
