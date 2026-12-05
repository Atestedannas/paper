package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestDeclaredTOCLevelRoundTripPreservesAdjacentFormula(t *testing.T) {
	const styles = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="20"><w:name w:val="toc 2"/><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:leftChars="200" w:left="420"/></w:pPr></w:style></w:styles>`
	template := writeCQRWSTDocxWithEntries(t, `<w:p><w:r><w:t>目录</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": styles})
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	const math = `<m:oMathPara><m:oMath><m:r><m:rPr><m:sty m:val="i"/></m:rPr><m:t>x=1</m:t></m:r></m:oMath></m:oMathPara>`
	const untouched = `<w:p w14:paraId="DEF456"><w:pPr><w:jc w:val="right"/></w:pPr>` + math + `<w:r><w:rPr><w:i/></w:rPr><w:t>(2.1)</w:t></w:r></w:p>`
	student := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABC123"><w:pPr><w:ind w:leftChars="0"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:t>1.1 研究背景 2</w:t></w:r></w:p>`+untouched, map[string]string{"word/styles.xml": styles})
	before := readCQRWSTDocumentXML(t, student)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "toc_entry", LogicalLevel: 2, Trusted: true, Confidence: 1}}
	if changed, err := ApplyRoleFormatPlan(context.Background(), student, profile, roles); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(current declared TOC level2) = %d, %v, want 1/nil", changed, err)
	}
	after := readCQRWSTDocumentXML(t, student)
	if !strings.Contains(after, untouched) || !strings.Contains(after, `w:leftChars="200"`) || !strings.Contains(after, `w:line="360"`) {
		t.Errorf("ApplyRoleFormatPlan(declared TOC) XML=%s, want exact level2 indentation/line and byte-identical adjacent OMML paragraph", after)
	}
	beforeTOC := paragraphContaining(before, "1.1 研究背景 2")
	afterTOC := paragraphContaining(after, "1.1 研究背景 2")
	if strings.Replace(before, beforeTOC, "<target/>", 1) != strings.Replace(after, afterTOC, "<target/>", 1) {
		t.Error("ApplyRoleFormatPlan(declared TOC) modified XML outside its authorized paragraph")
	}
	if saved, err := templateprofile.ResolveDocumentEffectiveStyles(student); err != nil || len(saved) == 0 {
		t.Errorf("ResolveDocumentEffectiveStyles(saved TOC DOCX) = %d styles, %v, want successful saved-package reread", len(saved), err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), student, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved TOC) = %v, %v, want no mismatch", issues, err)
	}
	if changed, err := CheckRoleFormatPlan(context.Background(), student, profile, roles); err != nil || changed != 0 {
		t.Errorf("CheckRoleFormatPlan(saved TOC) = %d, %v, want 0/nil", changed, err)
	}
}
