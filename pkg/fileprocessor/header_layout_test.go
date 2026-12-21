package fileprocessor

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCopiedHeaderPreservesTemplateSpacing(t *testing.T) {
	dir := t.TempDir()
	templatePath, outputPath := filepath.Join(dir, "template.docx"), filepath.Join(dir, "output.docx")
	header := `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>某校毕业论文</w:t></w:r><w:r><w:t xml:space="preserve">        </w:t></w:r><w:r><w:t>章节名称</w:t></w:r></w:p></w:hdr>`
	template := map[string][]byte{
		"[Content_Types].xml":          []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/></Types>`),
		"word/document.xml":            []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:p><w:r><w:t>Template</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="h"/><w:pgSz w:w="11906"/><w:pgMar w:left="1800" w:right="1800"/></w:sectPr></w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="h" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/></Relationships>`),
		"word/header1.xml":             []byte(header),
	}
	output := map[string][]byte{
		"[Content_Types].xml":          []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`),
		"word/document.xml":            []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Paper</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`),
	}
	if err := writeDocxEntries(templatePath, template); err != nil {
		t.Fatal(err)
	}
	if err := writeDocxEntries(outputPath, output); err != nil {
		t.Fatal(err)
	}
	if err := copyTemplateHeaderFooterPackage(templatePath, outputPath); err != nil {
		t.Fatal(err)
	}
	if got := readDocxEntry(t, outputPath, "word/header1.xml"); got != header {
		t.Fatalf("template header layout changed: %s", got)
	}
}

func TestDeclaredTemplateHeaderFooterSlotsOverrideStudentFormatting(t *testing.T) {
	entries := map[string][]byte{
		"word/_rels/document.xml.rels": []byte(`<Relationships><Relationship Id="studentHeader" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/><Relationship Id="studentFooter" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`),
		"word/header1.xml":             []byte(`<w:hdr><w:p><w:r><w:t>错误学校旧页眉</w:t></w:r></w:p></w:hdr>`),
		"word/footer1.xml":             []byte(`<w:ftr><w:p><w:r><w:t>错误页码格式</w:t></w:r></w:p></w:ftr>`),
	}
	for _, role := range []strictSectionRole{strictSectionAbstractCN, strictSectionAbstractEN, strictSectionTOC, strictSectionBody} {
		for _, kind := range []string{"header", "footer"} {
			for _, slot := range []string{"default", "even", "first"} {
				studentID := "studentHeader"
				if kind == "footer" {
					studentID = "studentFooter"
				}
				ref := `<w:` + kind + `Reference w:type="` + slot + `" r:id="` + studentID + `"/>`
				templateRef := `<w:` + kind + `Reference w:type="` + slot + `" r:id="templateSlot"/>`
				sections := []strictSectionDescriptor{{Role: role, Refs: []string{ref}}}
				got, required, _, _ := mergeSectionHeaderFooterRefsPerSlot(entries, sections, [][]string{{templateRef}})
				if len(got) != 1 || len(got[0]) != 1 || !strings.Contains(got[0][0], `r:id="templateSlot"`) || !required["templateSlot"] {
					t.Errorf("%s %s %s did not adopt template: %v", role, kind, slot, got)
				}
				retained, _, ids, guarded := mergeSectionHeaderFooterRefsPerSlot(entries, sections, nil)
				if retained[0][0] != ref || !ids[studentID] || len(guarded) != 1 {
					t.Errorf("unspecified slot lost: %v", retained)
				}
			}
		}
	}
}

func TestCopyTemplateHeaderFooterPackageRetainsStudentRIDWithoutTemplateCollision(t *testing.T) {
	dir := t.TempDir()
	templatePath, outputPath := filepath.Join(dir, "template.docx"), filepath.Join(dir, "output.docx")

	// 模板中 rId14 指向 footer（与学生保留的 headerReference first rId14 编号撞车但类型相反）。
	template := map[string][]byte{
		"[Content_Types].xml": []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>` +
			`<Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/>` +
			`</Types>`),
		"word/document.xml": []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			`<w:p><w:r><w:t>Template Body</w:t></w:r></w:p>` +
			`<w:sectPr><w:headerReference w:type="default" r:id="rId10"/><w:footerReference w:type="default" r:id="rId14"/><w:pgSz w:w="11906"/></w:sectPr>` +
			`</w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId10" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>` +
			`<Relationship Id="rId14" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>` +
			`</Relationships>`),
		"word/header1.xml": []byte(`<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>模板正文页眉</w:t></w:r></w:p></w:hdr>`),
		"word/footer1.xml": []byte(`<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>1</w:t></w:r></w:p></w:ftr>`),
	}

	output := map[string][]byte{
		"[Content_Types].xml": []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>` +
			`<Override PartName="/word/header_student_first.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>` +
			`<Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/>` +
			`</Types>`),
		"word/document.xml": []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			`<w:p><w:r><w:t>Student Body</w:t></w:r></w:p>` +
			`<w:sectPr><w:headerReference w:type="default" r:id="rId5"/><w:headerReference w:type="first" r:id="rId14"/><w:footerReference w:type="default" r:id="rId7"/><w:pgSz w:w="11906"/></w:sectPr>` +
			`</w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>` +
			`<Relationship Id="rId14" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header_student_first.xml"/>` +
			`<Relationship Id="rId7" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>` +
			`</Relationships>`),
		"word/header1.xml":             []byte(`<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t></w:t></w:r></w:p></w:hdr>`),
		"word/header_student_first.xml": []byte(`<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>学生首页保留页眉</w:t></w:r></w:p></w:hdr>`),
		"word/footer1.xml":             []byte(`<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t></w:t></w:r></w:p></w:ftr>`),
	}

	if err := writeDocxEntries(templatePath, template); err != nil {
		t.Fatal(err)
	}
	if err := writeDocxEntries(outputPath, output); err != nil {
		t.Fatal(err)
	}
	if err := copyTemplateHeaderFooterPackage(templatePath, outputPath); err != nil {
		t.Fatalf("copyTemplateHeaderFooterPackage() error = %v", err)
	}

	if _, _, ok := verifyCopiedHeaderFooterStructure(templatePath, outputPath); !ok {
		t.Fatalf("verifyCopiedHeaderFooterStructure() = false, want true (no type mismatch)")
	}
	docXML := readDocxEntry(t, outputPath, "word/document.xml")
	if !strings.Contains(docXML, `<w:headerReference w:type="first" r:id="rId14"/>`) {
		t.Fatalf("retained student first header ref lost or remapped unexpectedly:\n%s", docXML)
	}
	relsXML := readDocxEntry(t, outputPath, "word/_rels/document.xml.rels")
	if !strings.Contains(relsXML, `Id="rId14" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header_student_first.xml"`) {
		t.Fatalf("rId14 relationship overwritten or corrupted:\n%s", relsXML)
	}
	if strings.Contains(docXML, `<w:footerReference w:type="default" r:id="rId14"/>`) {
		t.Fatalf("template footer collided onto retained rId14:\n%s", docXML)
	}
}
