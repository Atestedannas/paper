package repaircontract

import (
	"strings"
	"testing"
)

func TestEnglishTOCLinkBinding(t *testing.T) {
	const body = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:hyperlink w:anchor="Introduction"><w:r><w:t>Introduction</w:t><w:tab/><w:t>1</w:t></w:r></w:hyperlink></w:p><w:p><w:hyperlink w:anchor="Methods"><w:r><w:t>Methods</w:t><w:tab/><w:t>2</w:t></w:r></w:hyperlink></w:p></w:body></w:document>`
	swapped := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(body, `anchor="Introduction"`, `anchor="TMP"`), `anchor="Methods"`, `anchor="Introduction"`), `anchor="TMP"`, `anchor="Methods"`)
	for _, tc := range []struct {
		name, xml string
		damaged   bool
	}{
		{"same", body, false},
		{"swapped targets", swapped, true},
		{"refresh page cache", strings.Replace(body, ">1<", ">10<", 1), false},
		{"font size", strings.Replace(body, "<w:r>", `<w:r><w:rPr><w:sz w:val="24"/></w:rPr>`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": body}))
			if err != nil {
				t.Fatal(err)
			}
			after, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": tc.xml}))
			if err != nil {
				t.Fatal(err)
			}
			issues := ValidateStructurePreserved(before, after)
			if got := hasStructureIssue(issues, "structure_link_binding"); got != tc.damaged {
				t.Errorf("ValidateStructurePreserved(%s) binding damage=%t, want %t: %v", tc.name, got, tc.damaged, issues)
			}
		})
	}
}

func TestTOCPageOnlyFieldCacheIsMutable(t *testing.T) {
	for _, field := range []string{
		`<w:fldSimple w:instr=" PAGEREF Target "><w:r><w:t>1</w:t></w:r></w:fldSimple>`,
		`<w:r><w:fldChar w:fldCharType="begin"/><w:instrText> PAGE</w:instrText></w:r><w:r><w:instrText>REF Target </w:instrText><w:fldChar w:fldCharType="separate"/><w:t>1</w:t><w:fldChar w:fldCharType="end"/></w:r>`,
	} {
		body := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:hyperlink w:anchor="Target">` + field + `</w:hyperlink></w:p></w:body></w:document>`
		before, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": body}))
		if err != nil {
			t.Fatal(err)
		}
		after, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": strings.Replace(body, ">1<", ">9<", 1)}))
		if err != nil {
			t.Fatal(err)
		}
		if issues := ValidateStructurePreserved(before, after); len(issues) != 0 {
			t.Errorf("page-only cache refresh issues=%v, want none", issues)
		}
	}
}
