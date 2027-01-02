package eval

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// TestUncoveredFourCategoriesAccuracy 补齐 accuracy-report-current.json 中
// uncovered_categories (page / table / header_footer / toc) 四大盲区的端到端确定性回归评测。
func TestUncoveredFourCategoriesAccuracy(t *testing.T) {
	ctx := context.Background()

	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:    "11906",
			PageHeightTwips:   "16838",
			MarginTopTwips:    "1440",
			MarginBottomTwips: "1440",
			MarginLeftTwips:   "1800",
			MarginRightTwips:  "1800",
			HeaderMarginTwips: "851",
			FooterMarginTwips: "992",
		},
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			HasUnderline:   true,
			FontEastAsia:   "宋体",
			FontAscii:      "Times New Roman",
			FontSizeHalfPt: "18",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:         true,
			HasPageField:   true,
			FontEastAsia:   "宋体",
			FontAscii:      "Times New Roman",
			FontSizeHalfPt: "18",
		},
		RulePack: templateprofile.RulePack{
			TableStyle:                 "three-line",
			TableTopBorderEighthPt:     12,
			TableHeaderBorderEighthPt:  8,
			TableBottomBorderEighthPt:  12,
			TableCellMarginSet:         true,
			TableCellMarginTopTwips:    45,
			TableCellMarginBottomTwips: 45,
			TableCellMarginLeftTwips:   90,
			TableCellMarginRightTwips:  90,
			HeaderPolicy:               "chapter_dynamic",
			OddHeaderText:              "chapter",
			HeaderLine:                 "single",
			PageNumbering:              "front_roman_body_arabic_center",
			FrontPageFormat:            "upperRoman",
			BodyPageFormat:             "decimal",
			BodyPageStart:              1,
			TOCNoFooter:                true,
		},
		Styles: map[string]templateprofile.StyleRule{
			"table_header": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: true, BoldSet: true},
			"table_body":   {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: false, BoldSet: true},
			"toc_1":        {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Line: "360", LineRule: "auto"},
			"toc_2":        {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Line: "360", LineRule: "auto", LeftChars: "200"},
		},
	}

	t.Run("page_and_header_footer_multi_section", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "thesis_hf.docx")
		body := `<w:p w14:paraId="C001"><w:r><w:t>毕业论文题目</w:t></w:r></w:p>` +
			`<w:p w14:paraId="C002"><w:r><w:t>学号：20260001</w:t></w:r></w:p>` +
			`<w:p w14:paraId="A001"><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p w14:paraId="A002"><w:r><w:t>本文研究了自动化排版系统。</w:t></w:r></w:p>` +
			`<w:p w14:paraId="T001"><w:r><w:t>目录</w:t></w:r></w:p>` +
			`<w:p w14:paraId="T002"><w:r><w:t>1 绪论……1</w:t></w:r></w:p>` +
			`<w:p w14:paraId="H001"><w:pPr><w:pStyle w:val="CustomChap"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p w14:paraId="B001"><w:r><w:t>正文第一段。</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1000" w:right="1000" w:bottom="1000" w:left="1000"/></w:sectPr>`
		styles := `<w:style w:type="paragraph" w:styleId="CustomChap"><w:name w:val="SchoolChapter"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style>`
		writeDOCX(t, path, []byte(body), []byte(styles))

		assignments := []roleclassify.Assignment{
			{NodeID: "p:C001", Index: 0, Role: "cover_title"},
			{NodeID: "p:C002", Index: 1, Role: "cover_field"},
			{NodeID: "p:A001", Index: 2, Role: "abstract_title"},
			{NodeID: "p:A002", Index: 3, Role: "abstract_body"},
			{NodeID: "p:T001", Index: 4, Role: "toc_title"},
			{NodeID: "p:T002", Index: 5, Role: "toc_entry"},
			{NodeID: "p:H001", Index: 6, Role: "heading_1"},
			{NodeID: "p:B001", Index: 7, Role: "body"},
		}
		if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, path, profile, assignments); err != nil {
			t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering error = %v", err)
		}
		if _, err := templateapply.NormalizeDocumentPhysicalLayer(ctx, path, profile, assignments); err != nil {
			t.Fatalf("NormalizeDocumentPhysicalLayer error = %v", err)
		}

		pkg, err := ooxmlpkg.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		docRaw, _ := pkg.Get("word/document.xml")
		docXML := string(docRaw)
		// page 维度：A4 尺寸与页边距同步
		for _, want := range []string{`w:w="11906"`, `w:h="16838"`, `w:left="1800"`, `w:right="1800"`, `w:top="1440"`, `w:bottom="1440"`} {
			if !strings.Contains(docXML, want) {
				t.Errorf("[page] missing %s in document.xml", want)
			}
		}
		// header_footer 维度：应自动拆出多节，前置 roman、正文 decimal start=1，动态 STYLEREF 引用真实自定义样式名，页脚带模板字号 18
		if !strings.Contains(docXML, `w:fmt="upperRoman"`) || !strings.Contains(docXML, `w:fmt="decimal"`) {
			t.Errorf("[header_footer] missing roman/decimal pgNumType in document.xml: %s", docXML)
		}
		foundStyleRef, foundFooterSize := false, false
		for _, name := range pkg.Names() {
			raw, _ := pkg.Get(name)
			s := string(raw)
			if strings.HasPrefix(name, "word/header") && strings.Contains(s, `STYLEREF "SchoolChapter"`) {
				foundStyleRef = true
			}
			if strings.HasPrefix(name, "word/footer") && strings.Contains(s, `w:val="18"`) && strings.Contains(s, "PAGE") {
				foundFooterSize = true
			}
		}
		if !foundStyleRef {
			t.Errorf("[header_footer] expected STYLEREF referencing detected SchoolChapter style")
		}
		if !foundFooterSize {
			t.Errorf("[header_footer] expected footer PAGE field carrying template font size 18")
		}
	})

	t.Run("table_three_line_with_omath_and_note", func(t *testing.T) {
		doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body>` +
			`<w:p><w:r><w:t>表2.1 参数定义表</w:t></w:r></w:p>` +
			`<w:tbl><w:tblPr><w:tblW w:w="9000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="3000"/><w:gridCol w:w="6000"/></w:tblGrid>` +
			`<w:tr><w:tc><w:p><w:r><w:t>符号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>说明</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:p><w:r><m:oMath><m:r><m:t>λ</m:t></m:r></m:oMath></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>正则权重</w:t></w:r></w:p></w:tc></w:tr>` +
			`</w:tbl>` +
			`<w:p><w:r><w:t>注：表中权重为默认值。</w:t></w:r></w:p>` +
			`</w:body></w:document>`
		got, changed := templateapply.ApplyTableFormattingToDocumentXML(doc, profile)
		if changed < 2 {
			t.Fatalf("[table] expected table + caption/note formatted, changed=%d", changed)
		}
		for _, want := range []string{`<w:tblHeader/>`, `<w:cantSplit/>`, `<w:left w:val="nil"/>`, `<w:top w:w="45" w:type="dxa"/>`, `<m:oMath><m:r><m:t>λ</m:t></m:r></m:oMath>`, `<w:jc w:val="left"/>`} {
			if !strings.Contains(got, want) {
				t.Errorf("[table] missing %s in formatted XML", want)
			}
		}
	})

	t.Run("toc_rebuild_and_outline_sync", func(t *testing.T) {
		doc := `<?xml version="1.0" encoding="UTF-8"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
			`<w:p w14:paraId="00000101"><w:r><w:t>目  录</w:t></w:r></w:p>` +
			`<w:p w14:paraId="00000102"><w:r><w:t>1 绪论……1</w:t></w:r></w:p>` +
			`<w:p w14:paraId="00000103"><w:r><w:t>1.1 背景……2</w:t></w:r></w:p>` +
			`<w:p w14:paraId="00000201"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p w14:paraId="00000202"><w:r><w:t>1.1 背景</w:t></w:r></w:p>` +
			`<w:p w14:paraId="00000203"><w:r><w:t>参考文献</w:t></w:r></w:p>` +
			`</w:body></w:document>`
		assigns := []roleclassify.Assignment{
			{NodeID: "p:00000101", Index: 0, Role: "toc_title"},
			{NodeID: "p:00000102", Index: 1, Role: "toc_1"},
			{NodeID: "p:00000103", Index: 2, Role: "toc_2"},
			{NodeID: "p:00000201", Index: 3, Role: "heading_1"},
			{NodeID: "p:00000202", Index: 4, Role: "heading_2"},
			{NodeID: "p:00000203", Index: 5, Role: "references_title"},
		}
		rebuilt, built, _, changed := templateapply.RebuildManualTOCToNativeFieldInXML(doc, profile, assigns)
		if !changed || built != 3 {
			t.Fatalf("[toc] RebuildManualTOCToNativeFieldInXML built=%d changed=%v, want 3/true", built, changed)
		}
		targets, err := templateapply.InspectTOCPageCaches(rebuilt)
		if err != nil || len(targets) != 3 {
			t.Fatalf("[toc] InspectTOCPageCaches len=%d err=%v, want 3/nil", len(targets), err)
		}
	})

	t.Run("layout_audit_enhanced_rules", func(t *testing.T) {
		pages := []renderverify.PageLayout{
			{
				Page:      1,
				Width:     595,
				Height:    842,
				Extractor: "pymupdf",
				Blocks: []renderverify.PageBlock{
					{Text: "目录", X0: 250, Y0: 90, X1: 320, Y1: 110},
					{Text: "1 绪论……1", X0: 80, Y0: 140, X1: 500, Y1: 158},
					{Text: "2 方法……5", X0: 80, Y0: 165, X1: 500, Y1: 183},
				},
			},
			{
				Page:      2,
				Width:     595,
				Height:    842,
				Extractor: "pymupdf",
				Blocks: []renderverify.PageBlock{
					{Text: "1 绪论", X0: 80, Y0: 90, X1: 180, Y1: 110},
					{Text: "表2.1 实验结果", X0: 220, Y0: 700, X1: 360, Y1: 720},
					{Text: "1", X0: 290, Y0: 790, X1: 300, Y1: 805},
				},
				Drawings: []renderverify.PageRect{{X0: 100, Y0: 520, X1: 480, Y1: 660}},
			},
			{
				Page:      3,
				Width:     595,
				Height:    842,
				Extractor: "pymupdf",
				Blocks: []renderverify.PageBlock{
					{Text: "图2.1 系统架构", X0: 220, Y0: 95, X1: 360, Y1: 115},
					{Text: "2 方法", X0: 80, Y0: 180, X1: 180, Y1: 200},
					{Text: "3", X0: 290, Y0: 790, X1: 300, Y1: 805}, // 跳号: 1 -> 3
				},
			},
		}
		report := renderverify.AuditPDFPages(pages, renderverify.LayoutAuditOptions{
			CheckCaptionOrphan:        true,
			CheckPageNumberContinuity: true,
			CheckTOCPageConsistency:   true,
			ExpectBodyPageStart:       1,
		})
		kinds := map[string]int{}
		for _, d := range report.Defects {
			kinds[d.Kind]++
		}
		if kinds["rendered_caption_orphan"] < 2 {
			t.Errorf("[layout] expected both table and figure orphan captions detected, got %+v", report.Defects)
		}
		if kinds["rendered_page_number_discontinuity"] != 1 {
			t.Errorf("[layout] expected 1 page discontinuity (1->3), got %+v", report.Defects)
		}
		if kinds["rendered_toc_page_mismatch"] != 1 {
			t.Errorf("[layout] expected 1 toc page mismatch (2 方法: 5 vs 3), got %+v", report.Defects)
		}
	})
}
