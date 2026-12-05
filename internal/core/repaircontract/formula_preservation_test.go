package repaircontract

import (
	"strings"
	"testing"
)

func TestFormulaMutationMustNotPassWithSameCount(t *testing.T) {
	const start = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body><w:p>`
	const end = `</w:p></w:body></w:document>`
	const original = `<m:oMath><m:f><m:num><m:r><m:t>x</m:t></m:r></m:num><m:den><m:r><m:t>2</m:t></m:r></m:den></m:f></m:oMath>`
	for _, tc := range []struct {
		name, formula string
		damaged       bool
	}{
		{"unchanged", original, false},
		{"number", strings.Replace(original, ">2<", ">3<", 1), true},
		{"operator structure", strings.ReplaceAll(strings.ReplaceAll(original, "m:num", "m:e"), "m:den", "m:sub"), true},
		{"prefix", strings.ReplaceAll(original, "m:", "math:"), false},
		{"run font only", strings.Replace(original, "<m:r>", `<m:r><w:rPr><w:sz w:val="24"/></w:rPr>`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforePath := writeStructurePackage(t, map[string]string{"word/document.xml": start + original + end})
			afterStart := strings.Replace(start, `<w:body>`, `<w:body xmlns:math="http://schemas.openxmlformats.org/officeDocument/2006/math">`, 1)
			afterPath := writeStructurePackage(t, map[string]string{"word/document.xml": afterStart + tc.formula + end})
			before, err := CaptureStructure(beforePath)
			if err != nil {
				t.Fatal(err)
			}
			after, err := CaptureStructure(afterPath)
			if err != nil {
				t.Fatal(err)
			}
			issues := ValidateStructurePreserved(before, after)
			if got := hasStructureIssue(issues, "structure_formula_content"); got != tc.damaged {
				t.Errorf("ValidateStructurePreserved(%s) formula damage=%t, want %t; issues=%v", tc.name, got, tc.damaged, issues)
			}
		})
	}
}
