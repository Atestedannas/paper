package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRebuildManualTOCToNativeFieldProducesValidInspectableTargets(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="00000101"><w:r><w:t>目  录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000102"><w:r><w:t>1 绪论…………………………………………………………1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000103"><w:pPr><w:sectPr><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>1.1 研究背景………………………………………………2</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000201"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000202"><w:r><w:t>1.1 研究背景</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000203"><w:r><w:t>正文段落内容。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000204"><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000205"><w:r><w:t>致  谢</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	prof := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1418",
			MarginRightTwips: "1418",
		},
		Styles: map[string]templateprofile.StyleRule{
			"toc_1": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Line: "400", LineRule: "exact"},
			"toc_2": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Line: "400", LineRule: "exact", LeftChars: "200"},
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:00000101", Index: 0, Role: "toc_title"},
		{NodeID: "p:00000102", Index: 1, Role: "toc_1"},
		{NodeID: "p:00000103", Index: 2, Role: "toc_2"},
		{NodeID: "p:00000201", Index: 3, Role: "heading_1"},
		{NodeID: "p:00000202", Index: 4, Role: "heading_2"},
		{NodeID: "p:00000203", Index: 5, Role: "body"},
		{NodeID: "p:00000204", Index: 6, Role: "references_title"},
		{NodeID: "p:00000205", Index: 7, Role: "acknowledgements_title"},
	}

	rebuilt, count, filteredAssigns, changed := RebuildManualTOCToNativeFieldInXML(docXML, prof, assignments)
	if !changed || count != 4 {
		t.Fatalf("RebuildManualTOCToNativeFieldInXML() = (count=%d, changed=%v), want (4, true)", count, changed)
	}
	if strings.Contains(rebuilt, "……") {
		t.Errorf("manual dotted TOC lines were not removed:\n%s", rebuilt)
	}
	if !strings.Contains(rebuilt, `w:fmt="upperRoman"`) {
		t.Errorf("section break inside old manual TOC region was lost:\n%s", rebuilt)
	}
	if len(filteredAssigns) != 6 {
		t.Errorf("filteredAssignments len = %d, want 6 (2 old manual toc lines removed)", len(filteredAssigns))
	}

	// 核心契约验证：生成的原生 TOC 域必须 100% 通过 InspectTOCPageCaches 严苛检查，且 ReviewReason 为空，可直接对接 LibreOffice 页码回填！
	targets, err := InspectTOCPageCaches(rebuilt)
	if err != nil {
		t.Fatalf("InspectTOCPageCaches(rebuilt) error = %v", err)
	}
	if len(targets) != 4 {
		t.Fatalf("InspectTOCPageCaches(rebuilt) targets = %d, want 4", len(targets))
	}
	for _, tgt := range targets {
		if tgt.ReviewReason != "" {
			t.Errorf("generated TOC target %+v has unexpected ReviewReason = %q", tgt, tgt.ReviewReason)
		}
	}
}

func TestBuildTOCEntryStyleXMLPreservesLevel3IndentWithoutTOC3(t *testing.T) {
	prof := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_1": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontCS:         "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "400",
				LineRule:       "exact",
				LeftChars:      "0",
			},
			"toc_2": {
				LeftChars: "200",
			},
			"toc_entry_3": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "400",
				LineRule:       "exact",
				LeftChars:      "400",
			},
		},
	}

	pPrLevel3, _ := buildTOCEntryStyleXML(prof, 3, 8306)
	if !strings.Contains(pPrLevel3, `w:leftChars="400"`) {
		t.Fatalf("buildTOCEntryStyleXML(level=3 without toc_3) = %s, want w:leftChars=\"400\" (not overwritten by toc_1)", pPrLevel3)
	}
	if strings.Contains(pPrLevel3, `w:leftChars="0"`) {
		t.Fatalf("buildTOCEntryStyleXML(level=3) unexpectedly got leftChars=0: %s", pPrLevel3)
	}

	// 即使连 toc_entry_3 也缺失，仅从 toc_1 继承字体等时仍必须保留 level=3 默认缩进 400
	profNoLevel3 := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_1": prof.Styles["toc_1"],
		},
	}
	pPrFallback, _ := buildTOCEntryStyleXML(profNoLevel3, 3, 8306)
	if !strings.Contains(pPrFallback, `w:leftChars="400"`) {
		t.Fatalf("buildTOCEntryStyleXML(level=3 fallback to toc_1) = %s, want default w:leftChars=\"400\"", pPrFallback)
	}
}

func TestRebuildManualTOCSkipsTempBookmarksAndAvoidsDoubleAmpersandEscape(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="00000001"><w:r><w:t>目录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000002"><w:r><w:t>1 R&amp;D 系统架构……1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000003"><w:bookmarkStart w:id="9" w:name="_GoBack"/><w:r><w:t>1 R&amp;D 系统架构</w:t></w:r><w:bookmarkEnd w:id="9"/></w:p>` +
		`</w:body></w:document>`
	roles := []roleclassify.Assignment{
		{NodeID: "p:00000001", Role: "toc_title", Index: 0, Trusted: true},
		{NodeID: "p:00000002", Role: "toc_entry", Index: 1, Trusted: true},
		{NodeID: "p:00000003", Role: "heading_1", Index: 2, Trusted: true},
	}

	rebuilt, count, _, changed := RebuildManualTOCToNativeFieldInXML(docXML, &templateprofile.Profile{}, roles)
	if !changed || count != 1 {
		t.Fatalf("changed=%v count=%d, want true/1", changed, count)
	}
	if strings.Contains(rebuilt, `w:anchor="_GoBack"`) || strings.Contains(rebuilt, `PAGEREF _GoBack`) {
		t.Fatalf("TOC must not bind volatile _GoBack bookmark: %s", rebuilt)
	}
	if !strings.Contains(rebuilt, `w:anchor="_TocAuto0001"`) {
		t.Fatalf("expected stable _TocAuto0001 anchor: %s", rebuilt)
	}
	if strings.Contains(rebuilt, `&amp;amp;`) || !strings.Contains(rebuilt, `<w:t>1 R&amp;D 系统架构</w:t>`) {
		t.Fatalf("expected single XML-escaped ampersand in TOC entry: %s", rebuilt)
	}
}
