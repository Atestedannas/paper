package repaircontract

import (
	"strings"
	"testing"
)

func TestTableObjectBindings(t *testing.T) {
	const formulaA = `<m:oMath><m:r><m:t>x</m:t></m:r></m:oMath>`
	const formulaB = `<m:oMath><m:r><m:t>y</m:t></m:r></m:oMath>`
	const imageA = `<w:r><w:drawing><a:blip r:embed="rId1"/></w:drawing></w:r>`
	const imageB = `<w:r><w:drawing><a:blip r:embed="rId2"/></w:drawing></w:r>`
	const rels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/a.png"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/b.png"/></Relationships>`
	wrap := func(a, b string) string {
		return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:tbl><w:tr><w:tc><w:p>` + a + `</w:p></w:tc><w:tc><w:p>` + b + `</w:p></w:tc></w:tr></w:tbl></w:body></w:document>`
	}
	for _, tc := range []struct{ name, a, b string }{{"formula", formulaA, formulaB}, {"image", imageA, imageB}, {"VML image", `<w:r><w:pict><v:imagedata r:id="rId1"/></w:pict></w:r>`, `<w:r><w:pict><v:imagedata r:id="rId2"/></w:pict></w:r>`}} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := func(xml, relationships string) StructureSnapshot {
				t.Helper()
				s, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": xml, "word/_rels/document.xml.rels": relationships, "word/media/a.png": "image-A", "word/media/b.png": "image-B"}))
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := snapshot(wrap(tc.a, tc.b), rels)
			after := snapshot(wrap(tc.b, tc.a), rels)
			if issues := ValidateStructurePreserved(before, after); !hasStructureIssue(issues, "structure_table_content") {
				t.Errorf("swapped %s: got %v, want structure_table_content", tc.name, issues)
			}
			// Relationship renumbering and Word run formatting do not move objects.
			harmless := strings.ReplaceAll(wrap(tc.a, tc.b), "rId1", "renamed")
			harmless = strings.ReplaceAll(harmless, "<m:r>", `<m:r><w:rPr><w:b/></w:rPr>`)
			if issues := ValidateStructurePreserved(before, snapshot(harmless, strings.ReplaceAll(rels, "rId1", "renamed"))); len(issues) != 0 {
				t.Errorf("harmless %s change: got %v, want no issues", tc.name, issues)
			}
		})
	}
}
