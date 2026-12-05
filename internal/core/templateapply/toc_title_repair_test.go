package templateapply

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
)

const titleRepairBegin = `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`
const titleRepairEnd = `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
const titleRepairLink = `<w:hyperlink w:anchor="target"><w:r><w:rPr><w:b/></w:rPr><w:t>2.2.1 技术</w:t></w:r><w:r><w:t>方面的可行性分析</w:t></w:r><w:r><w:t>：</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF target \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>6</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink>`
const titleRepairHeading = `<w:p w14:paraId="ABC456"><w:pPr><w:outlineLvl w:val="2"/></w:pPr><w:bookmarkStart w:id="1" w:name="target"/><w:r><w:t>2.2.1 技术方面的可行性分析</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`

func writeTitleRepairDocx(t *testing.T, body string) string {
	t.Helper()
	return writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:x="urn:foreign"><w:body>` + body + `</w:body></w:document>`,
	})
}

func TestTOCTitleRepairRejectsStaleOrUnsafeRawEvidenceWithoutWriting(t *testing.T) {
	for _, mode := range []string{"different heading", "different cache", "missing anchor", "duplicate anchor", "duplicate paragraph id", "manual TOC", "unclosed field", "heading in result region", "revised heading", "revised cache", "foreign heading", "foreign cache", "cdata cache", "cdata heading", "fake comment cache"} {
		t.Run(mode, func(t *testing.T) {
			path := writeTitleRepairDocx(t, titleRepairBody())
			source, err := paperast.Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			document, _ := pkg.Get("word/document.xml")
			raw := string(document)
			switch mode {
			case "different heading":
				raw = strings.Replace(raw, `>2.2.1 技术方面的可行性分析<`, `>2.2.1 经济方面的可行性分析<`, 1)
			case "different cache":
				raw = strings.Replace(raw, `>2.2.1 技术<`, `>2.2.1 经济<`, 1)
			case "missing anchor":
				raw = strings.Replace(raw, ` w:name="target"`, ` w:name="other"`, 1)
			case "duplicate anchor":
				raw = strings.Replace(raw, `<w:bookmarkStart w:id="1" w:name="target"/>`, `<w:bookmarkStart w:id="1" w:name="target"/><w:bookmarkStart w:id="2" w:name="target"/>`, 1)
			case "duplicate paragraph id":
				raw = strings.Replace(raw, `w14:paraId="ABC111"`, `w14:paraId="ABC123"`, 1)
			case "manual TOC":
				raw = strings.Replace(raw, titleRepairBegin, "", 1)
				raw = strings.Replace(raw, titleRepairEnd+`</w:p><w:p w14:paraId="ABC111">`, `</w:p><w:p w14:paraId="ABC111">`, 1)
			case "unclosed field":
				raw = strings.Replace(raw, titleRepairEnd+`</w:p><w:p w14:paraId="ABC111">`, `</w:p><w:p w14:paraId="ABC111">`, 1)
			case "heading in result region":
				raw = strings.Replace(raw, titleRepairEnd+`</w:p><w:p w14:paraId="ABC111">`, `</w:p><w:p w14:paraId="ABC111">`, 1)
				raw = strings.Replace(raw, `</w:body>`, `<w:p>`+titleRepairEnd+`</w:p></w:body>`, 1)
			case "revised heading":
				raw = strings.Replace(raw, `<w:r><w:t>2.2.1 技术方面的可行性分析</w:t></w:r>`, `<w:ins><w:r><w:t>2.2.1 技术方面的可行性分析</w:t></w:r></w:ins>`, 1)
			case "revised cache":
				raw = strings.Replace(raw, titleRepairLink, `<w:ins>`+titleRepairLink+`</w:ins>`, 1)
			case "foreign heading":
				raw = strings.Replace(raw, `<w:r><w:t>2.2.1 技术方面的可行性分析</w:t></w:r>`, `<x:wrap><w:r><w:t>2.2.1 技术方面的可行性分析</w:t></w:r></x:wrap>`, 1)
			case "foreign cache":
				raw = strings.Replace(raw, titleRepairLink, `<x:wrap>`+titleRepairLink+`</x:wrap>`, 1)
			case "cdata cache":
				raw = strings.Replace(raw, `>：</w:t>`, `><![CDATA[：]]></w:t>`, 1)
			case "cdata heading":
				raw = strings.Replace(raw, `>2.2.1 技术方面的可行性分析</w:t>`, `><![CDATA[2.2.1 技术方面的可行性分析]]></w:t>`, 1)
			case "fake comment cache":
				raw = strings.Replace(raw, `</w:body>`, `<!--`+titleRepairBody()+`--></w:body>`, 1)
			}
			if err := pkg.Set("word/document.xml", []byte(raw)); err != nil {
				t.Fatal(err)
			}
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if repairs, err := ApplyTOCTitleRepairs(path, source.Nodes); err == nil || len(repairs) != 0 {
				t.Errorf("ApplyTOCTitleRepairs(%s) = %+v, %v, want rejection without any repair", mode, repairs, err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyTOCTitleRepairs(%s) changed package bytes after rejection", mode)
			}
		})
	}
}

func TestRealTOCTitleRepairSynchronizesAllThreeLuEntries(t *testing.T) {
	input := os.Getenv("PAPER_TOC_TITLE_REPAIR_INPUT")
	if input == "" {
		t.Skip("opt-in unchanged Lu source")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "derived.docx")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	source, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	before, err := repaircontract.CaptureStructure(input)
	if err != nil {
		t.Fatal(err)
	}
	repairs, err := ApplyTOCTitleRepairs(path, source.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(repairs) != 3 {
		t.Fatalf("ApplyTOCTitleRepairs(Lu original) = %+v, want all three punctuation-only changes", repairs)
	}
	final, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := paperast.ValidateLinkedTOC(final.Nodes); len(issues) != 0 {
		t.Errorf("ValidateLinkedTOC(Lu repaired) = %+v, want no issues", issues)
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructureWithTOCTitleRepairs(before, after, source.Nodes, repairs); len(issues) != 0 {
		t.Errorf("derived structure validation = %+v, want no issues", issues)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(source, final); len(issues) != 0 {
		t.Errorf("visible content validation = %+v, want no source content changes", issues)
	}
	left, err := ooxmlpkg.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	right, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range left.Names() {
		if name == "word/document.xml" {
			continue
		}
		original, _ := left.Get(name)
		current, _ := right.Get(name)
		if !bytes.Equal(original, current) {
			t.Errorf("title repair changed protected part %s", name)
		}
	}
	for _, node := range source.Nodes {
		if node.SemanticRole == "heading" {
			found := false
			for _, current := range final.Nodes {
				found = found || current.NodeID == node.NodeID && current.Text == node.Text
			}
			if !found {
				t.Errorf("source heading %s = %q changed", node.NodeID, node.Text)
			}
		}
	}
}

func titleRepairBody() string {
	return `<w:p w14:paraId="ABC123">` + titleRepairBegin + titleRepairLink + titleRepairEnd + `</w:p><w:p w14:paraId="ABC111"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>2 系统需求分析</w:t></w:r></w:p>` + titleRepairHeading
}

func TestDerivedTOCTitlePunctuationRepairPreservesNativeFieldAndRuns(t *testing.T) {
	path := writeTitleRepairDocx(t, titleRepairBody())
	before, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	structure, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	repairs, err := ApplyTOCTitleRepairs(path, before.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(repairs) != 1 || repairs[0].BeforeTitle != "2.2.1 技术方面的可行性分析：" || repairs[0].AfterTitle != "2.2.1 技术方面的可行性分析" {
		t.Fatalf("derived TOC punctuation repair = %+v, want one title synchronized with the unchanged unique body heading", repairs)
	}
	got := readCQRWSTDocumentXML(t, path)
	want := strings.Replace(titleRepairBody(), `<w:t>：</w:t>`, `<w:t></w:t>`, 1)
	if !strings.Contains(got, want) {
		t.Errorf("saved XML = %s, want only the generated colon removed with all runs, page fields and heading bytes unchanged", got)
	}
	final, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := paperast.ValidateLinkedTOC(final.Nodes); len(issues) != 0 {
		t.Errorf("ValidateLinkedTOC(repaired native title) = %+v, want no issues", issues)
	}
	afterStructure, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(structure, afterStructure); len(issues) == 0 {
		t.Error("ordinary structure contract accepted a changed link title without derived authority")
	}
	if issues := repaircontract.ValidateStructureWithTOCTitleRepairs(structure, afterStructure, before.Nodes, repairs); len(issues) != 0 {
		t.Errorf("ValidateStructureWithTOCTitleRepairs = %+v, want no issues", issues)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(before, final); len(issues) != 0 {
		t.Errorf("ValidateVisibleContentPreserved = %+v, want no body content changes", issues)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ApplyTOCTitleRepairs(path, final.Nodes); err != nil || len(again) != 0 {
		t.Errorf("second derived title repair = %+v, %v, want no changes", again, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, after) {
		t.Error("idempotent title repair changed package bytes")
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pkg.Get("word/document.xml"); !ok {
		t.Fatal("saved native document missing")
	}
}

func TestTOCTitleSpacingRepairRequiresExistingBoundarySpacePreservation(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		t.Run(map[bool]string{false: "unpreserved", true: "preserved"}[preserve], func(t *testing.T) {
			body := strings.Replace(titleRepairBody(), `<w:t>2.2.1 技术方面的可行性分析</w:t>`, `<w:t>2.2.1 技术 方面的可行性分析</w:t>`, 1)
			if preserve {
				body = strings.Replace(body, `<w:t>方面的可行性分析</w:t>`, `<w:t xml:space="preserve">方面的可行性分析</w:t>`, 1)
			}
			path := writeTitleRepairDocx(t, body)
			source, err := paperast.Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			repairs, err := ApplyTOCTitleRepairs(path, source.Nodes)
			if preserve {
				if err != nil || len(repairs) != 1 {
					t.Fatalf("ApplyTOCTitleRepairs(preserved spaces) = %+v, %v, want one supported spacing repair", repairs, err)
				}
				got := readCQRWSTDocumentXML(t, path)
				if !strings.Contains(got, `<w:t xml:space="preserve"> 方面的可行性分析</w:t>`) {
					t.Errorf("spacing repair = %s, want source spacing with lexical characters retained in their original run", got)
				}
				return
			}
			if err == nil || len(repairs) != 0 {
				t.Errorf("ApplyTOCTitleRepairs(unpreserved spaces) = %+v, %v, want rejection", repairs, err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Error("unsupported boundary spacing changed package bytes")
			}
		})
	}
}
