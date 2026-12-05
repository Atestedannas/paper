package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestExtractDisplayFormulaParagraphEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "formula.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body><w:p><w:r><w:t>摘要</w:t></w:r></w:p><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:pPr><w:jc w:val="center"/><w:ind w:firstLineChars="0"/><w:spacing w:before="120"/></w:pPr><m:oMathPara><m:oMath><m:r><m:t>x=1</m:t></m:r></m:oMath></m:oMathPara></w:p></w:body></w:document>`,
	})
	p, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	rule, found := p.Styles["formula"]
	if !found || rule.Alignment != "center" || rule.FirstLineChars != "0" || rule.BeforeTwips != "120" || rule.FontSizeHalfPt != "" {
		t.Errorf("Extract(display formula) found=%t rule=%+v, want paragraph-only center/0/120", found, rule)
	}
}

func TestExplicitFormulaAndReferenceRules(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "公式居中，编号右对齐。"}, {Text: "参考文献：宋体五号。"}}, nil)
	if p.Styles["formula"].Alignment != "center" || p.Styles["formula_number"].Alignment != "right" || p.Styles["references"].FontSizeHalfPt != "21" {
		t.Errorf("applyNormativeLayout(explicit formula/reference rules) = %+v, want center/right/21", p.Styles)
	}
}
