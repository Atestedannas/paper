package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const tocTabTestSection = `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:left="1800" w:right="1800" w:gutter="0"/></w:sectPr>`

func TestTOCPageTabsDoNotInventStopsOrChangeOtherLayouts(t *testing.T) {
	begin := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`
	entry := `<w:p w14:paraId="ABC103"><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="ref"><w:r><w:t>References</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF ref </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>55</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	end := `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	for _, tc := range []struct{ name, tabs, entry, end string }{
		{"missing right", `<w:tab w:val="left" w:pos="960"/>`, entry, end},
		{"right outside page", `<w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="90000"/>`, entry, end},
		{"missing page geometry", `<w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="8296"/>`, entry, end},
		{"two rights", `<w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="4000"/><w:tab w:val="right" w:pos="8296"/>`, entry, end},
		{"center column", `<w:tab w:val="center" w:pos="960"/><w:tab w:val="right" w:pos="8296"/>`, entry, end},
		{"two content tabs", `<w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="8296"/>`, strings.Replace(entry, `<w:tab/>`, `<w:tab/><w:tab/>`, 1), end},
		{"unclosed TOC", `<w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="8296"/>`, entry, ""},
		{"field error cache", `<w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="8296"/>`, strings.Replace(entry, ">55<", ">Error<", 1), end},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := tocTabTestSection
			if tc.name == "missing page geometry" {
				section = ""
			}
			path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + begin + tc.entry + tc.end + section + `</w:body></w:document>`,
				"word/styles.xml":   `<w:styles><w:style w:styleId="TOC1"><w:pPr><w:tabs>` + tc.tabs + `</w:tabs></w:pPr></w:style></w:styles>`,
			})
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			repairs, err := NormalizeTOCPageTabs(path)
			if err != nil || len(repairs) != 0 {
				t.Errorf("NormalizeTOCPageTabs(%s)=%+v, %v, want none", tc.name, repairs, err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("unsupported %s layout changed DOCX bytes", tc.name)
			}
		})
	}
}

func TestTOCPageTabsClearInheritedLeftStopWithoutTouchingFieldContent(t *testing.T) {
	entry := func(id, extra string) string {
		return `<w:p w14:paraId="` + id + `"><w:pPr><w:pStyle w:val="TOC1"/>` + extra + `<w:keepNext/></w:pPr><w:hyperlink w:anchor="references"><w:r><w:t>References</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF references \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>55</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	}
	begin := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`
	end := `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	for _, direct := range []string{"", `<w:tabs><w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs>`} {
		t.Run(direct, func(t *testing.T) {
			outside := entry("ABC104", "")
			path := writeCQRWSTDocx(t, outside+begin+entry("ABC103", direct)+end)
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			doc, _ := pkg.Get("word/document.xml")
			pkg.Set("word/document.xml", []byte(strings.Replace(strings.Replace(string(doc), "<w:document>", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">`, 1), "</w:body>", tocTabTestSection+"</w:body>", 1)))
			styles := `<w:styles><w:style w:styleId="Base"><w:pPr><w:tabs><w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs></w:pPr></w:style><w:style w:styleId="TOC1"><w:name w:val="toc 1"/><w:basedOn w:val="Base"/></w:style></w:styles>`
			pkg.Set("word/styles.xml", []byte(styles))
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			before, err := repaircontract.CaptureStructure(path)
			if err != nil {
				t.Fatal(err)
			}
			repairs, err := NormalizeTOCPageTabs(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(repairs) != 1 || repairs[0].NodeID != "p:ABC103" || len(repairs[0].Cleared) != 1 || repairs[0].Cleared[0] != 960 {
				t.Fatalf("NormalizeTOCPageTabs=%+v, want one clear960 repair", repairs)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, outside) || strings.Count(got, `w:val="clear" w:pos="960"`) != 1 || strings.Count(got, `<w:t>55</w:t>`) != 2 {
				t.Errorf("TOC repair changed outside paragraph or page fields: %s", got)
			}
			set := templateprofile.ResolveDocumentTabStops(got, styles)[3]
			if !TOCPageTabsVerified(set, repairs[0]) {
				t.Errorf("saved page tab set=%+v, want only original right8296", set)
			}
			after, err := repaircontract.CaptureStructure(path)
			if err != nil {
				t.Fatal(err)
			}
			if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
				t.Errorf("page tab structure contract=%v, want none", issues)
			}
			if again, err := NormalizeTOCPageTabs(path); err != nil || len(again) != 0 {
				t.Errorf("second TOC tab repair=%v, %v, want 0/nil", again, err)
			}
		})
	}
}

func TestTOCPageTabRequiresAnActualPAGEREFResult(t *testing.T) {
	field := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF references </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>55</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	tab := `<w:r><w:tab/></w:r>`
	for _, tc := range []struct {
		link string
		want bool
	}{
		{tab + field, true},
		{tab + strings.Replace(field, ">55<", ">XIV<", 1), true},
		{field + tab, false},
		{tab + tab + field, false},
		{tab + strings.Replace(field, ">55<", ">Error! Reference not found<", 1), false},
		{tab + field + `<w:r><w:t>extra column</w:t></w:r>`, false},
	} {
		if got := onePAGEREFPageTab(tc.link); got != tc.want {
			t.Errorf("onePAGEREFPageTab(%s)=%v, want %v", tc.link, got, tc.want)
		}
	}
}
