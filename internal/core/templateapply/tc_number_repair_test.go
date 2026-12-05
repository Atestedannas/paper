package templateapply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
)

func TestTCSourceNumberRepairPreservesCacheAndOtherInstructions(t *testing.T) {
	for name, tocCode := range map[string]string{"typed": ` TOC \F C `, "all TC classes": ` TOC \f `} {
		t.Run(name, func(t *testing.T) {
			cache := `<w:p w14:paraId="ABC103"><w:pPr><w:pStyle w:val="TOC2"/></w:pPr><w:hyperlink w:anchor="english"><w:r><w:t>1.2 Conclusion</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>9</w:t></w:r></w:hyperlink></w:p>`
			body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \F C </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` + cache + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Methods</w:t></w:r></w:p><w:p w14:paraId="ABC106"><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>结论（Conclusion）</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TC "</w:instrText></w:r><w:bookmarkStart w:id="1" w:name="english"/><w:r><w:instrText>1.</w:instrText></w:r><w:r><w:instrText>5 Conclusion</w:instrText></w:r><w:bookmarkEnd w:id="1"/><w:r><w:instrText>" \f C \l "2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
			body = strings.Replace(body, ` TOC \F C `, tocCode, 1)
			path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
				"word/document.xml":  `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `</w:body></w:document>`,
				"word/styles.xml":    `<w:styles><w:style w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="22"/></w:numPr><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:styleId="Heading2"><w:name w:val="heading 2"/><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="22"/></w:numPr><w:outlineLvl w:val="1"/></w:pPr></w:style><w:style w:styleId="TOC2"><w:name w:val="toc 2"/></w:style></w:styles>`,
				"word/numbering.xml": `<w:numbering><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/></w:lvl><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1.%2"/></w:lvl></w:abstractNum><w:num w:numId="22"><w:abstractNumId w:val="1"/></w:num></w:numbering>`,
			})
			source, err := paperast.Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"bookmark no longer overlaps", "second TC in bookmark"} {
				t.Run(mode, func(t *testing.T) {
					pkg, err := ooxmlpkg.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					doc, _ := pkg.Get("word/document.xml")
					const start = `<w:bookmarkStart w:id="1" w:name="english"/>`
					const end = `<w:bookmarkEnd w:id="1"/>`
					raw := strings.Replace(string(doc), end, "", 1)
					if mode == "bookmark no longer overlaps" {
						raw = strings.Replace(raw, start, "", 1)
						raw = strings.Replace(raw, `<w:t>结论（Conclusion）</w:t></w:r>`, `<w:t>结论（Conclusion）</w:t></w:r>`+start+end, 1)
					} else {
						second := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TC "1.4 Conclusion" \f C \l 2 </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
						raw = strings.Replace(raw, `</w:body>`, second+end+`</w:body>`, 1)
						// Keep both fields on the same source paragraph and in one bookmark.
						raw = strings.Replace(raw, `</w:p>`+second, second+`</w:p>`, 1)
						raw = strings.Replace(raw, `</w:p>`+end, end+`</w:p>`, 1)
						current := paperast.ExtractDocumentXML(raw)
						found := false
						for _, node := range current.Nodes {
							if node.NodeID == "p:ABC106" {
								found = true
								if len(node.TCEntries) != 2 {
									t.Fatalf("fixture has %d TC fields, want two", len(node.TCEntries))
								}
								for _, field := range node.TCEntries {
									if len(field.Bookmarks) != 1 || field.Bookmarks[0] != "english" {
										t.Fatalf("fixture TC scope=%v", field.Bookmarks)
									}
								}
							}
						}
						if !found {
							t.Fatal("fixture source paragraph missing")
						}
					}
					pkg.Set("word/document.xml", []byte(raw))
					changed := filepath.Join(t.TempDir(), "changed.docx")
					if err := pkg.Write(changed); err != nil {
						t.Fatal(err)
					}
					original, err := os.ReadFile(changed)
					if err != nil {
						t.Fatal(err)
					}
					if got, err := ApplyTCNumberRepairs(changed, source.Nodes); err == nil || len(got) != 0 {
						t.Fatalf("changed TC scope applied=%+v, error=%v; want rejection", got, err)
					}
					finalBytes, err := os.ReadFile(changed)
					if err != nil || string(finalBytes) != string(original) {
						t.Error("scope rejection changed DOCX bytes")
					}
				})
			}
			before, err := repaircontract.CaptureStructure(path)
			if err != nil {
				t.Fatal(err)
			}
			repairs, err := ApplyTCNumberRepairs(path, source.Nodes)
			if err != nil {
				t.Fatal(err)
			}
			if len(repairs) != 1 || repairs[0].AfterInstruction != ` TC "1.2 Conclusion" \f C \l "2" ` {
				t.Fatalf("ApplyTCNumberRepairs=%+v, want one exact source prefix correction", repairs)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, cache) || !strings.Contains(got, `<w:instrText>1.2</w:instrText>`) || !strings.Contains(got, `<w:instrText> Conclusion</w:instrText>`) || !strings.Contains(got, `<w:t>结论（Conclusion）</w:t>`) {
				t.Errorf("TC repair changed cache/body or did not preserve split runs: %s", got)
			}
			final, err := paperast.Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			after, err := repaircontract.CaptureStructure(path)
			if err != nil {
				t.Fatal(err)
			}
			if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) == 0 {
				t.Error("ordinary structure contract accepts TC instruction change without source-number authority")
			}
			if issues := repaircontract.ValidateTCNumberRepairs(before, after, source.Nodes, final.Nodes, repairs); len(issues) != 0 {
				t.Errorf("TC numeric structure contract=%v, want none", issues)
			}
			misbound := append([]paperast.Node(nil), final.Nodes...)
			for i := range misbound {
				if misbound[i].NodeID == repairs[0].NodeID {
					misbound[i].TCEntries = append([]paperast.TCEntry(nil), misbound[i].TCEntries...)
					misbound[i].TCEntries[repairs[0].Ordinal].Bookmarks = []string{"other"}
				}
			}
			if issues := repaircontract.ValidateTCNumberRepairs(before, after, source.Nodes, misbound, repairs); len(issues) == 0 {
				t.Error("TC source accepted after its bookmark no longer overlaps the field")
			}
			forged := append([]paperast.TCNumberRepair(nil), repairs...)
			forged[0].AfterInstruction = `TC "Rewritten thesis title"`
			if issues := repaircontract.ValidateTCNumberRepairs(before, after, source.Nodes, final.Nodes, forged); len(issues) == 0 {
				t.Error("forged TC text rewrite accepted")
			}
			if again, err := ApplyTCNumberRepairs(path, source.Nodes); err != nil || len(again) != 0 {
				t.Errorf("TC repair with original authority second pass=%v, %v, want none", again, err)
			}
			if plan := paperast.PlanTCNumberRepairs(final.Nodes); len(plan) != 0 {
				t.Errorf("rebuilt source still contains stale TC numbers: %+v", plan)
			}
		})
	}
}
