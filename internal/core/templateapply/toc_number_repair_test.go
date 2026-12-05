package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
)

func TestDerivedTOCNumberRepairPreservesBindingsAndRuns(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p><w:p w14:paraId="ABC103"><w:pPr><w:pStyle w:val="TOC2"/></w:pPr><w:hyperlink w:anchor="target"><w:r><w:rPr><w:b/></w:rPr><w:t>1.</w:t></w:r><w:r><w:t>5</w:t></w:r><w:r><w:t xml:space="preserve"> Conclusion</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>9</w:t></w:r></w:hyperlink></w:p><w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Methods</w:t></w:r></w:p><w:p w14:paraId="ABC106"><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:bookmarkStart w:id="1" w:name="target"/><w:r><w:t>结论（Conclusion）</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	document, _ := pkg.Get("word/document.xml")
	pkg.Set("word/document.xml", []byte(strings.Replace(string(document), "<w:document>", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">`, 1)))
	pkg.Set("word/styles.xml", []byte(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:styleId="Heading1" w:type="paragraph"><w:name w:val="heading 1"/><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="22"/></w:numPr><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:styleId="Heading2" w:type="paragraph"><w:name w:val="heading 2"/><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="22"/></w:numPr><w:outlineLvl w:val="1"/></w:pPr></w:style><w:style w:styleId="TOC2" w:type="paragraph"><w:name w:val="toc 2"/></w:style></w:styles>`))
	pkg.Set("word/numbering.xml", []byte(`<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/></w:lvl><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1.%2"/></w:lvl></w:abstractNum><w:num w:numId="22"><w:abstractNumId w:val="1"/></w:num></w:numbering>`))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	beforeAST, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	repairs, err := ApplyTOCNumberRepairs(path, beforeAST.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(repairs) != 1 || repairs[0].AfterTitle != "1.2 Conclusion" {
		t.Fatalf("ApplyTOCNumberRepairs=%+v, nodes=%+v, want one 1.2 Conclusion repair", repairs, beforeAST.Nodes)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, token := range []string{`<w:rPr><w:b/></w:rPr><w:t>1.2</w:t>`, `<w:r><w:t></w:t></w:r>`, `<w:t>9</w:t>`, `w:anchor="target"`, `<w:t>结论（Conclusion）</w:t>`} {
		if !strings.Contains(got, token) {
			t.Errorf("repaired XML lacks %s", token)
		}
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) == 0 {
		t.Error("ordinary structure contract unexpectedly permits a title change without derived evidence")
	}
	if issues := repaircontract.ValidateStructureWithTOCNumberRepairs(before, after, beforeAST.Nodes, repairs); len(issues) != 0 {
		t.Errorf("derived repair contract=%v, want no issues", issues)
	}
	for _, bad := range [][]paperast.TOCNumberRepair{{}, append(append([]paperast.TOCNumberRepair{}, repairs...), repairs[0])} {
		if issues := repaircontract.ValidateStructureWithTOCNumberRepairs(before, after, beforeAST.Nodes, bad); len(issues) == 0 {
			t.Error("derived contract accepts missing/duplicated authorization")
		}
	}
	forged := append([]paperast.TOCNumberRepair(nil), repairs...)
	forged[0].AfterTitle = "1.3 Changed content"
	if issues := repaircontract.ValidateStructureWithTOCNumberRepairs(before, after, beforeAST.Nodes, forged); len(issues) == 0 {
		t.Error("derived contract accepts forged title evidence")
	}
	finalAST, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ApplyTOCNumberRepairs(path, finalAST.Nodes); err != nil || len(again) != 0 {
		t.Errorf("second repair=%v, %v, want no changes", again, err)
	}
}
