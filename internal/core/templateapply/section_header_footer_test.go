package templateapply

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestApplyMultiSectionHeaderFooterAndPageNumbering(t *testing.T) {
	// 3 节文档：Section 0 封面 -> Section 1 摘要 -> Section 2 正文
	doc := `<w:p w14:paraId="C001"><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rId9"/><w:footerReference w:type="default" r:id="rId10"/><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>毕业设计论文 学号 2026001</w:t></w:r></w:p>` +
		`<w:p w14:paraId="F001"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "chapter",
			FontEastAsia:   "宋体",
			FontSizeHalfPt: "18",
			HasUnderline:   true,
		},
		HeaderEven: templateprofile.HeaderFooterRule{
			Exists: true,
			Text:   "xx大学毕业论文",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:       true,
			HasPageField: true,
		},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:    "odd_even",
			OddHeaderText:   "chapter",
			EvenHeaderText:  "xx大学毕业论文",
			HeaderLine:      "single",
			PageNumbering:   "front_roman_body_arabic_center",
			FrontPageFormat: "upperRoman",
			BodyPageFormat:  "decimal",
			BodyPageStart:   1,
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:F001", Role: "abstract_title", Confidence: 0.99, Trusted: true, Index: 1},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 2},
	}

	changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments)
	if err != nil || changed == 0 {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering = %d, %v", changed, err)
	}

	got := readCQRWSTDocumentXML(t, path)
	sections := docSectPrPattern.FindAllString(got, -1)
	if len(sections) != 3 {
		t.Fatalf("expected 3 sections, got %d: %s", len(sections), got)
	}
	// Section 0 (Cover): 无页眉页脚与页码
	if strings.Contains(sections[0], "<w:headerReference") || strings.Contains(sections[0], "<w:footerReference") || strings.Contains(sections[0], "<w:pgNumType") {
		t.Errorf("cover section should not retain header/footer/pgNumType: %s", sections[0])
	}
	// Section 1 (Frontmatter): 无页眉，有页脚，大写罗马从 1 开始
	if strings.Contains(sections[1], "<w:headerReference") || !strings.Contains(sections[1], "<w:footerReference") || !strings.Contains(sections[1], `w:fmt="upperRoman" w:start="1"`) {
		t.Errorf("frontmatter section mismatch: %s", sections[1])
	}
	// Section 2 (Body): 奇偶页眉 + 页脚 + 阿拉伯数字从 1 开始
	if !strings.Contains(sections[2], `<w:headerReference w:type="default"`) || !strings.Contains(sections[2], `<w:headerReference w:type="even"`) || !strings.Contains(sections[2], `<w:footerReference w:type="default"`) || !strings.Contains(sections[2], `w:fmt="decimal" w:start="1"`) {
		t.Errorf("body section mismatch: %s", sections[2])
	}

	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := pkg.Get("word/settings.xml")
	if !strings.Contains(string(settings), "<w:evenAndOddHeaders/>") {
		t.Errorf("expected evenAndOddHeaders in word/settings.xml: %s", string(settings))
	}
}

func TestApplyMultiSectionHeaderFooter_SingleSectionDocFollowsTemplatePolicy(t *testing.T) {
	t.Run("splits single-section student paper according to template cover/front/toc/body requirements", func(t *testing.T) {
		doc := `<w:p w14:paraId="C001"><w:r><w:t>本科毕业论文 学号 2026001</w:t></w:r></w:p>` +
			`<w:p w14:paraId="A001"><w:r><w:t>摘要：本文研究文档排版引擎。</w:t></w:r></w:p>` +
			`<w:p w14:paraId="T001"><w:r><w:t>目录</w:t></w:r></w:p>` +
			`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
		path := writeCQRWSTDocx(t, doc)

		profile := &templateprofile.Profile{
			Header: templateprofile.HeaderFooterRule{
				Exists:         true,
				Text:           "某大学本科毕业论文",
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "18",
			},
			Footer: templateprofile.HeaderFooterRule{
				Exists:       true,
				HasPageField: true,
			},
			RulePack: templateprofile.RulePack{
				StaticHeaderText:       "某大学本科毕业论文",
				PageNumbering:          "front_roman_body_arabic_center",
				FrontPageFormat:        "upperRoman",
				BodyPageFormat:         "decimal",
				BodyPageStart:          1,
				HeaderStartsAtAbstract: true,
				TOCNoFooter:            true,
			},
		}
		assignments := []roleclassify.Assignment{
			{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
			{NodeID: "p:A001", Role: "abstract_body", Confidence: 0.99, Trusted: true, Index: 1},
			{NodeID: "p:T001", Role: "toc_title", Confidence: 0.99, Trusted: true, Index: 2},
			{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 3},
		}

		changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments)
		if err != nil || changed == 0 {
			t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering = %d, %v", changed, err)
		}

		got := readCQRWSTDocumentXML(t, path)
		sections := docSectPrPattern.FindAllString(got, -1)
		if len(sections) != 4 {
			t.Fatalf("expected 4 sections derived from template policy, got %d: %s", len(sections), got)
		}
		if strings.Contains(sections[0], "<w:headerReference") || strings.Contains(sections[0], "<w:pgNumType") {
			t.Errorf("cover section should have no header/pageNumber: %s", sections[0])
		}
		if !strings.Contains(sections[1], "<w:headerReference") || !strings.Contains(sections[1], `w:fmt="upperRoman"`) {
			t.Errorf("abstract section should follow template (header + upperRoman): %s", sections[1])
		}
		if !strings.Contains(sections[2], "<w:headerReference") || strings.Contains(sections[2], "<w:pgNumType") {
			t.Errorf("toc section should suppress footer per TOCNoFooter: %s", sections[2])
		}
		if !strings.Contains(sections[3], "<w:headerReference") || !strings.Contains(sections[3], `w:fmt="decimal" w:start="1"`) {
			t.Errorf("body section should use decimal starting at 1: %s", sections[3])
		}
	})

	t.Run("keeps single section intact when template requires neither header nor page number", func(t *testing.T) {
		doc := `<w:p w14:paraId="C001"><w:r><w:t>本科毕业论文 学号 2026001</w:t></w:r></w:p>` +
			`<w:p w14:paraId="A001"><w:r><w:t>摘要：本文研究文档排版引擎。</w:t></w:r></w:p>` +
			`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
		path := writeCQRWSTDocx(t, doc)

		profile := &templateprofile.Profile{}
		assignments := []roleclassify.Assignment{
			{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
			{NodeID: "p:A001", Role: "abstract_body", Confidence: 0.99, Trusted: true, Index: 1},
			{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 2},
		}

		changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if changed != 0 {
			t.Fatalf("expected 0 changes when template sets no header/footer, got %d", changed)
		}
		got := readCQRWSTDocumentXML(t, path)
		sections := docSectPrPattern.FindAllString(got, -1)
		if len(sections) != 1 {
			t.Fatalf("expected 1 section preserved, got %d", len(sections))
		}
	})
}

func TestApplyMultiSectionHeaderFooterPropagatesTemplateFontASCII(t *testing.T) {
	doc := `<w:p w14:paraId="C001"><w:pPr><w:sectPr/></w:pPr><w:r><w:t>本科毕业论文 学号 2026001</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p><w:sectPr/>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "某大学本科生毕业论文（设计）",
			FontEastAsia:   "楷体",
			FontAscii:      "楷体",
			FontSizeHalfPt: "18",
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 1},
	}

	changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments)
	if err != nil || changed == 0 {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering = %d, %v", changed, err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	foundHeader := false
	for _, name := range pkg.Names() {
		if strings.HasPrefix(name, "word/header") && strings.HasSuffix(name, ".xml") {
			raw, _ := pkg.Get(name)
			if strings.Contains(string(raw), "某大学本科生毕业论文（设计）") {
				foundHeader = true
				if !strings.Contains(string(raw), `w:eastAsia="楷体" w:ascii="楷体" w:hAnsi="楷体"`) {
					t.Fatalf("header %s did not inherit template FontASCII=楷体:\n%s", name, string(raw))
				}
			}
		}
	}
	if !foundHeader {
		t.Fatal("expected generated header part not found in package")
	}
}

func TestApplyMultiSectionHeaderFooterPersistsPageSetupWhenNoSpecs(t *testing.T) {
	doc := `<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1000" w:right="1000" w:bottom="1000" w:left="1000"/></w:sectPr>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			MarginTopTwips:    "1440",
			MarginRightTwips:  "1200",
			MarginBottomTwips: "1440",
			MarginLeftTwips:   "1200",
		},
	}

	changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, nil)
	if err != nil {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering() err = %v", err)
	}
	if changed <= 0 {
		t.Fatalf("expected changed > 0 when PageSetup updated even with len(specs)==0, got %d", changed)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{`w:top="1440"`, `w:right="1200"`, `w:bottom="1440"`, `w:left="1200"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expected persisted pgMar %s in document.xml, got: %s", want, got)
		}
	}
}

func TestApplyMultiSectionHeaderFooter_MessyMultiSectionSplitsFrontWithoutDroppingExisting(t *testing.T) {
	// 2 节混乱原稿：第 1 节混装封面 + 摘要 + 正文，仅第 2 节末尾放附录
	doc := `<w:p w14:paraId="C001"><w:r><w:t>本科毕业论文 学号 2026001</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A001"><w:r><w:t>摘要：本文研究文档排版。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="X001"><w:r><w:t>致谢</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "某大学本科毕业论文",
			FontEastAsia:   "宋体",
			FontSizeHalfPt: "18",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:       true,
			HasPageField: true,
		},
		RulePack: templateprofile.RulePack{
			StaticHeaderText: "某大学本科毕业论文",
			PageNumbering:    "front_roman_body_arabic_center",
			FrontPageFormat:  "upperRoman",
			BodyPageFormat:   "decimal",
			BodyPageStart:    1,
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:A001", Role: "abstract_body", Confidence: 0.99, Trusted: true, Index: 1},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 2},
		{NodeID: "p:X001", Role: "acknowledgements_title", Confidence: 0.99, Trusted: true, Index: 3},
	}

	changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments)
	if err != nil || changed == 0 {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering = %d, %v", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	sections := docSectPrPattern.FindAllString(got, -1)
	if len(sections) != 4 {
		t.Fatalf("expected 4 sections (cover, front, body, tail), got %d: %s", len(sections), got)
	}
	// 封面节无页眉页脚页码
	if strings.Contains(sections[0], "<w:headerReference") || strings.Contains(sections[0], "<w:footerReference") || strings.Contains(sections[0], "<w:pgNumType") {
		t.Errorf("cover section should be clean: %s", sections[0])
	}
	// 摘要前置节使用罗马数字从 1 开始
	if !strings.Contains(sections[1], `w:fmt="upperRoman" w:start="1"`) {
		t.Errorf("front section expected upperRoman start=1: %s", sections[1])
	}
	// 正文首节阿拉伯数字从 1 开始，后续致谢节不重复重置 start
	if !strings.Contains(sections[2], `w:fmt="decimal" w:start="1"`) {
		t.Errorf("first body section expected decimal start=1: %s", sections[2])
	}
	if strings.Contains(sections[3], `w:start="1"`) {
		t.Errorf("second body section must NOT reset page number start: %s", sections[3])
	}
}

func TestApplyMultiSectionHeaderFooter_NoSpuriousSectionOnInnerTitleOrEmptyPlaceholder(t *testing.T) {
	// 复现 4 节标准原稿：封面(sectPr) -> 内封题目(title)+摘要+Key words -> 空 sectPr 占位段 -> 目录 -> 正文
	doc := `<w:p w14:paraId="C001"><w:r><w:t>本科毕业论文 学号 2026001</w:t></w:r></w:p>` +
		`<w:p w14:paraId="C002"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>2026年 3 月</w:t></w:r></w:p>` +
		`<w:p w14:paraId="T000"><w:r><w:t>社区2型糖尿病患者疾病知识认知现状分析</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A001"><w:r><w:t>摘要：本文研究疾病知识认知现状。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="K001"><w:r><w:t>Key words: diabetes</w:t></w:r></w:p>` +
		`<w:p w14:paraId="S001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p w14:paraId="M001"><w:r><w:t>目      录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M002"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "某学院本科毕业论文",
			FontEastAsia:   "宋体",
			FontSizeHalfPt: "18",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:       true,
			HasPageField: true,
		},
		RulePack: templateprofile.RulePack{
			StaticHeaderText:       "某学院本科毕业论文",
			PageNumbering:          "front_roman_body_arabic_center",
			FrontPageFormat:        "upperRoman",
			BodyPageFormat:         "decimal",
			BodyPageStart:          1,
			HeaderStartsAtAbstract: true,
			TOCNoFooter:            true,
			BodyPageWrapper:        "chinese_total",
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:C002", Role: "cover_date", Confidence: 0.99, Trusted: true, Index: 1},
		{NodeID: "p:T000", Role: "title", Confidence: 0.99, Trusted: true, Index: 2},
		{NodeID: "p:A001", Role: "abstract_body", Confidence: 0.99, Trusted: true, Index: 3},
		{NodeID: "p:K001", Role: "keywords_en", Confidence: 0.99, Trusted: true, Index: 4},
		{NodeID: "p:M001", Role: "toc_title", Confidence: 0.99, Trusted: true, Index: 6},
		{NodeID: "p:M002", Role: "toc_entry", Confidence: 0.99, Trusted: true, Index: 7},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 8},
	}

	if _, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering() err = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	sections := docSectPrPattern.FindAllString(got, -1)
	if len(sections) != 4 {
		t.Fatalf("expected exactly 4 sections (no spurious inner-title or blank section), got %d:\n%s", len(sections), got)
	}
}

func TestCollapseTrailingBodySectionsPreservesPageBreakForEveryDroppedBreakAndSkipsBlankParas(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>封面</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>目录</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>正文末段</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>[1] 示例文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t></w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>   </w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>致谢</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
		`</w:body></w:document>`

	kinds := []sectionRoleKind{
		sectionKindCover,
		sectionKindFrontmatter,
		sectionKindTOC,
		sectionKindBody,
		sectionKindBody,
		sectionKindBody,
	}

	got, changed := collapseTrailingBodySectionsWithPageBreak(docXML, kinds)
	if !changed {
		t.Fatal("expected trailing body sections to be collapsed")
	}
	remaining := docSectPrPattern.FindAllString(got, -1)
	if len(remaining) != 4 {
		t.Fatalf("expected 4 remaining sections after collapsing 2 trailing body breaks, got %d:\n%s", len(remaining), got)
	}
	for _, title := range []string{"参考文献", "致谢"} {
		idx := strings.Index(got, title)
		if idx < 0 {
			t.Fatalf("missing title %q in output:\n%s", title, got)
		}
		pStart := strings.LastIndex(got[:idx], "<w:p")
		pEnd := strings.Index(got[idx:], "</w:p>")
		if pStart < 0 || pEnd < 0 {
			t.Fatalf("failed to isolate paragraph for %q", title)
		}
		para := got[pStart : idx+pEnd+len("</w:p>")]
		if !strings.Contains(para, "<w:pageBreakBefore") {
			t.Errorf("title %q lost <w:pageBreakBefore/> after section collapse: %s", title, para)
		}
	}
}

func TestApplyMultiSectionSplitsTOCWhenAbstractContainsBodyListItems(t *testing.T) {
	// 复现 SONG_2024：封面(sectPr) -> 摘要+编号条目(1）...标为body_list)+关键词+目录(无分节符) -> 1 绪论
	doc := `<w:p w14:paraId="C001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>本科毕业论文 学号 2026001</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A001"><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A002"><w:r><w:t>本文研究柔性直流输电控制。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A003"><w:r><w:t>1）对三相 MMC 的拓扑结构进行了学习和分析。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="K001"><w:r><w:t>关键词：柔性直流输电；下垂控制</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M001"><w:r><w:t>目      录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M002"><w:r><w:t>1 绪论……1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B002"><w:r><w:t>正文第一段。</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "某学院本科毕业论文",
			FontEastAsia:   "宋体",
			FontSizeHalfPt: "18",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:       true,
			HasPageField: true,
		},
		RulePack: templateprofile.RulePack{
			StaticHeaderText:       "某学院本科毕业论文",
			PageNumbering:          "front_roman_body_arabic_center",
			FrontPageFormat:        "upperRoman",
			BodyPageFormat:         "decimal",
			BodyPageStart:          1,
			HeaderStartsAtAbstract: true,
			TOCNoFooter:            true,
			BodyPageWrapper:        "chinese_total",
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:A001", Role: "abstract_title", Confidence: 0.99, Trusted: true, Index: 1},
		{NodeID: "p:A002", Role: "abstract_body", Confidence: 0.99, Trusted: true, Index: 2},
		{NodeID: "p:A003", Role: "body_list", Confidence: 0.90, Trusted: true, Index: 3},
		{NodeID: "p:K001", Role: "keywords_cn", Confidence: 0.99, Trusted: true, Index: 4},
		{NodeID: "p:M001", Role: "toc_title", Confidence: 0.99, Trusted: true, Index: 5},
		{NodeID: "p:M002", Role: "toc_entry", Confidence: 0.99, Trusted: true, Index: 6},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 7},
		{NodeID: "p:B002", Role: "body", Confidence: 0.99, Trusted: true, Index: 8},
	}

	if _, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering() err = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	sections := docSectPrPattern.FindAllString(got, -1)
	if len(sections) != 4 {
		t.Fatalf("expected 4 sections (cover, abstract, toc, body), got %d:\n%s", len(sections), got)
	}
	if !strings.Contains(sections[1], `w:fmt="upperRoman" w:start="1"`) {
		t.Errorf("abstract section should use upperRoman start=1: %s", sections[1])
	}
	if strings.Contains(sections[2], "<w:pgNumType") {
		t.Errorf("TOC section must clear pgNumType: %s", sections[2])
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatalf("open docx: %v", err)
	}
	relsBytes, _ := pkg.Get("word/_rels/document.xml.rels")
	rels := string(relsBytes)
	refRe := regexp.MustCompile(`<w:footerReference\b[^>]*r:id="([^"]+)"`)
	for _, m := range refRe.FindAllStringSubmatch(sections[2], -1) {
		relPat := regexp.MustCompile(`Id="` + regexp.QuoteMeta(m[1]) + `"[^>]*Target="([^"]+)"|Target="([^"]+)"[^>]*Id="` + regexp.QuoteMeta(m[1]) + `"`)
		if rm := relPat.FindStringSubmatch(rels); rm != nil {
			target := rm[1]
			if target == "" {
				target = rm[2]
			}
			part := strings.TrimPrefix(target, "/")
			if !strings.HasPrefix(part, "word/") {
				part = "word/" + part
			}
			if raw, ok := pkg.Get(part); ok && strings.Contains(string(raw), " PAGE ") {
				t.Errorf("TOC section footer %s must NOT contain PAGE field: %s", part, string(raw))
			}
		}
	}
	if !strings.Contains(sections[3], `w:fmt="decimal" w:start="1"`) {
		t.Errorf("body section should use decimal start=1: %s", sections[3])
	}
}

func TestApplyMultiSectionPreservesDeclarationAbstractAndTOCSectionsWhenDeclarationHasBodyParas(t *testing.T) {
	// 精确复现 SONG_2024：封面(sectPr) -> 原创性声明+评阅书(标为body)+摘要(含body_list)+目录(无分节符) -> 1 绪论(sectPr) -> 参考文献
	doc := `<w:p w14:paraId="C001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>本科生毕业设计（论文） 学号 10203212</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D001"><w:r><w:t>毕业设计（论文）原创性声明</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D002"><w:r><w:t>评阅教师评阅书</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A001"><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A002"><w:r><w:t>1）研究三相 MMC 拓扑。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="K001"><w:r><w:t>关键词：柔性直流输电；下垂控制</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M001"><w:r><w:t>目录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M002"><w:r><w:t>1 绪论……1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="R001"><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "某学院本科毕业论文",
			FontEastAsia:   "宋体",
			FontSizeHalfPt: "18",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:       true,
			HasPageField: true,
		},
		RulePack: templateprofile.RulePack{
			StaticHeaderText:       "某学院本科毕业论文",
			PageNumbering:          "front_roman_body_arabic_center",
			FrontPageFormat:        "upperRoman",
			BodyPageFormat:         "decimal",
			BodyPageStart:          1,
			HeaderStartsAtAbstract: true,
			TOCNoFooter:            true,
			BodyPageWrapper:        "chinese_total",
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:D001", Role: "declaration", Confidence: 0.99, Trusted: true, Index: 1},
		{NodeID: "p:D002", Role: "body", Confidence: 0.90, Trusted: true, Index: 2},
		{NodeID: "p:A001", Role: "abstract_title", Confidence: 0.99, Trusted: true, Index: 3},
		{NodeID: "p:A002", Role: "body_list", Confidence: 0.90, Trusted: true, Index: 4},
		{NodeID: "p:K001", Role: "keywords_cn", Confidence: 0.99, Trusted: true, Index: 5},
		{NodeID: "p:M001", Role: "toc_title", Confidence: 0.99, Trusted: true, Index: 6},
		{NodeID: "p:M002", Role: "toc_entry", Confidence: 0.99, Trusted: true, Index: 7},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 8},
		{NodeID: "p:R001", Role: "references_title", Confidence: 0.99, Trusted: true, Index: 9},
	}

	// 验证分类逻辑：即便声明节独立成节且含 body 段落，只要后方仍有摘要/目录，绝不能误判为正文节。
	// 若原文声明+摘要+目录原本在同一节，会拆成 [cover, frontmatter(含声明), toc, body] = 4 节；
	// 这里先验证拆出的节数 >= 4 且声明已先独立分节的 5 节样本分类结果为 [cover, cover, frontmatter, toc, body]。
	fiveSecXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p w14:paraId="C001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>封面 学号 1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D001"><w:r><w:t>原创性声明</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D002"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>评阅教师评阅书</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>目录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`
	fiveAssigns := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Index: 0},
		{NodeID: "p:D001", Role: "declaration", Index: 1},
		{NodeID: "p:D002", Role: "body", Index: 2},
		{NodeID: "p:A001", Role: "abstract_title", Index: 3},
		{NodeID: "p:M001", Role: "toc_title", Index: 4},
		{NodeID: "p:B001", Role: "heading_1", Index: 5},
	}
	gotKinds := classifyDocumentSections(fiveSecXML, 5, fiveAssigns)
	wantKinds := []sectionRoleKind{sectionKindCover, sectionKindCover, sectionKindFrontmatter, sectionKindTOC, sectionKindBody}
	for i := range wantKinds {
		if i >= len(gotKinds) || gotKinds[i] != wantKinds[i] {
			t.Fatalf("classifyDocumentSections got %v, want %v", gotKinds, wantKinds)
		}
	}

	if _, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering() err = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	sections := docSectPrPattern.FindAllString(got, -1)
	if len(sections) < 4 {
		t.Fatalf("expected >=4 sections (no collapse to 2), got %d:\n%s", len(sections), got)
	}
	tocSec := sections[len(sections)-2]
	bodySec := sections[len(sections)-1]
	frontSec := sections[len(sections)-3]
	if !strings.Contains(frontSec, `w:fmt="upperRoman" w:start="1"`) {
		t.Errorf("frontmatter section should use upperRoman start=1: %s", frontSec)
	}
	if strings.Contains(tocSec, "<w:pgNumType") {
		t.Errorf("TOC section must clear pgNumType: %s", tocSec)
	}
	if !strings.Contains(bodySec, `w:fmt="decimal" w:start="1"`) {
		t.Errorf("body section should use decimal start=1: %s", bodySec)
	}
}

func TestApplyMultiSectionHandlesPreAbstractOutline0SchoolHeaderAndFrontAcknowledgements(t *testing.T) {
	// 复现 SONG_2024 真实 split 后 5 节：封面 -> 声明+校名(heading_1)+前置致谢(acknowledgements_title)+任务书 -> 摘要 -> 目录 -> 1 绪论
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p w14:paraId="C001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>本科生毕业设计（论文）</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D001"><w:r><w:t>毕业设计（论文）原创性声明</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D002"><w:r><w:t>中国矿业大学</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D003"><w:r><w:t>致谢</w:t></w:r></w:p>` +
		`<w:p w14:paraId="D004"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>中国矿业大学本科毕业设计（论文）任务书</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="M001"><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>目录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="T001"><w:r><w:t>Abstract</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Index: 0},
		{NodeID: "p:D001", Role: "body", Index: 1},
		{NodeID: "p:D002", Role: "heading_1", Index: 2},
		{NodeID: "p:D003", Role: "acknowledgements_title", Index: 3},
		{NodeID: "p:D004", Role: "body", Index: 4},
		{NodeID: "p:A001", Role: "abstract_title", Index: 5},
		{NodeID: "p:M001", Role: "toc_title", Index: 6},
		{NodeID: "p:B001", Role: "heading_1", Index: 7},
		{NodeID: "p:T001", Role: "abstract_en_title", Index: 8},
	}
	gotKinds := classifyDocumentSections(doc, 5, assigns)
	wantKinds := []sectionRoleKind{sectionKindCover, sectionKindCover, sectionKindFrontmatter, sectionKindTOC, sectionKindBody}
	for i := range wantKinds {
		if i >= len(gotKinds) || gotKinds[i] != wantKinds[i] {
			t.Fatalf("classifyDocumentSections got %v, want %v", gotKinds, wantKinds)
		}
	}
}

func TestExtractQuickCoverSlotsNestedTableFourColsAndMultilineTitle(t *testing.T) {
	// 1. SONG_2024 风格：外框嵌套 4 列两对键值 + 独立标题段 + 中文年份
	songDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>本科生毕业设计（论文）</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>MMC-MTDC输电系统建模与控制策略研究</w:t></w:r></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>中国矿业大学本科生毕业设计（论文）</w:t></w:r></w:p>` +
		`<w:tbl>` +
		`<w:tr><w:tc><w:p><w:r><w:t>作    者</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>宋 飞 扬</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>学    号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>10203212</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>学    院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>电气工程学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>专    业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>电气工程及其自动化</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>` +
		`<w:p><w:r><w:t>二零二四年 五月</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`</w:body></w:document>`
	gotSong := extractQuickCoverSlotsFromDocXML(songDoc)
	if gotSong.College != "电气工程学院" || gotSong.Major != "电气工程及其自动化" {
		t.Fatalf("SONG cover slots mismatch: %+v", gotSong)
	}
	if gotSong.FullTitle != "MMC-MTDC输电系统建模与控制策略研究" {
		t.Fatalf("SONG FullTitle = %q", gotSong.FullTitle)
	}
	if !strings.Contains(gotSong.DateText, "2024") {
		t.Fatalf("SONG DateText = %q, want 2024", gotSong.DateText)
	}

	// 2. LU_THESIS 风格：课题名称两行续接
	luDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl>` +
		`<w:tr><w:tc><w:p><w:r><w:t>课题名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>基于Think PHP的校园SNS</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t></w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>系统设计与实现</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>专    业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>软件工程</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`
	gotLu := extractQuickCoverSlotsFromDocXML(luDoc)
	if gotLu.FullTitle != "基于Think PHP的校园SNS系统设计与实现" || gotLu.Major != "软件工程" {
		t.Fatalf("LU cover slots mismatch: %+v", gotLu)
	}

	// 3. USER_DOCX 风格：题目两行续接
	userDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl>` +
		`<w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>社区2型糖尿病患者疾病知识</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t></w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>认知现状及影响因素分析</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`
	gotUser := extractQuickCoverSlotsFromDocXML(userDoc)
	if gotUser.FullTitle != "社区2型糖尿病患者疾病知识认知现状及影响因素分析" {
		t.Fatalf("USER cover slots mismatch: %+v", gotUser)
	}
}

func TestResolveStaticTemplateHeaderTextCoversZJUAndPlaceholders(t *testing.T) {
	cover := roleclassify.CoverMetadata{
		FullTitle: "基于Think PHP的校园SNS系统设计与实现",
		Major:     "电气工程及其自动化",
		DateText:  "2026年 3 月",
	}
	if got := resolveStaticTemplateHeaderText("毕业论文（设计）题目", cover); got != "基于Think PHP的校园SNS系统设计与实现" {
		t.Fatalf("ZJU header = %q", got)
	}
	if got := resolveStaticTemplateHeaderText("重庆人文科技学院2026届XXX专业本科毕业论文/设计", cover); got != "重庆人文科技学院2026届电气工程及其自动化专业本科毕业论文" {
		t.Fatalf("CQRWST header = %q", got)
	}
	if got := resolveStaticTemplateHeaderText("常州大学本科生毕业论文（设计）（居中 宋体 小四号）", cover); got != "常州大学本科生毕业论文（设计）" {
		t.Fatalf("CCZU header = %q", got)
	}
}

func TestBuildSectionHeaderFooterSpecsPrefersOddTextOverStaticInOddEvenMode(t *testing.T) {
	prof := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:       true,
			Text:         "毕业论文（设计）题目",
			HasUnderline: true,
		},
		HeaderEven: templateprofile.HeaderFooterRule{
			Exists: true,
			Text:   "浙江大学本科生毕业论文（设计）",
		},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:     "odd_even",
			OddHeaderText:    "毕业论文（设计）题目",
			EvenHeaderText:   "浙江大学本科生毕业论文（设计）",
			StaticHeaderText: "浙江大学本科生毕业论文（设计）",
		},
	}
	cover := roleclassify.CoverMetadata{FullTitle: "基于Think PHP的校园SNS系统设计与实现"}
	specs := buildSectionHeaderFooterSpecsWithStyleRef(prof, []sectionRoleKind{sectionKindCover, sectionKindBody}, cover, "")
	if len(specs) != 2 {
		t.Fatalf("expected 2 specs, got %d", len(specs))
	}
	body := specs[1]
	if !strings.Contains(body.DefaultHeaderXML, "基于Think PHP的校园SNS系统设计与实现") {
		t.Fatalf("expected odd/default header resolved to student title, got %s", body.DefaultHeaderXML)
	}
	if !strings.Contains(body.EvenHeaderXML, "浙江大学本科生毕业论文（设计）") {
		t.Fatalf("expected even header to stay school name, got %s", body.EvenHeaderXML)
	}
}

func TestCollapseTrailingBodySectionsPreservesMultiColumnAndContinuous(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/><w:cols w:space="425"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/><w:cols w:space="425"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="continuous"/><w:cols w:num="2" w:space="425"/></w:sectPr></w:pPr></w:p>` +
		`<w:sectPr><w:cols w:num="2" w:space="425"/></w:sectPr></w:body></w:document>`
	kinds := []sectionRoleKind{
		sectionKindCover, sectionKindFrontmatter, sectionKindTOC,
		sectionKindBody, sectionKindBody, sectionKindBody, sectionKindBody,
	}
	got, changed := collapseTrailingBodySectionsWithPageBreak(docXML, kinds)
	if !changed {
		t.Fatalf("expected adjacent single-column body sections (3->4) to merge")
	}
	sects := docSectPrPattern.FindAllString(got, -1)
	if len(sects) != 6 {
		t.Fatalf("expected 6 sections preserved (double-column and continuous untouched), got %d", len(sects))
	}
	if !strings.Contains(got, `w:num="2"`) || !strings.Contains(got, `w:val="continuous"`) {
		t.Fatalf("lost multi-column or continuous section properties: %s", got)
	}
}

func TestBuildSectionHeaderFooterSpecsBindsEvenFooterWhenOddEvenHeaderActive(t *testing.T) {
	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{Exists: true, Text: "奇页标题"},
		Footer: templateprofile.HeaderFooterRule{Exists: true, HasPageField: true},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:    "odd_even",
			OddHeaderText:   "奇页标题",
			EvenHeaderText:  "偶页校名",
			FrontPageFormat: "upperRoman",
			BodyPageFormat:  "decimal",
			BodyPageStart:   1,
			TOCNoFooter:     true,
		},
	}
	kinds := []sectionRoleKind{sectionKindCover, sectionKindFrontmatter, sectionKindTOC, sectionKindBody}
	specs := buildSectionHeaderFooterSpecs(profile, kinds, roleclassify.CoverMetadata{})
	var foundFront, foundTOC, foundBody bool
	for _, s := range specs {
		switch s.SectionIndex {
		case 1:
			foundFront = true
			if s.EvenFooterXML == "" || s.ClearEvenFooter {
				t.Errorf("frontmatter must bind EvenFooterXML when odd_even header active: %+v", s)
			}
		case 2:
			foundTOC = true
			if s.EvenFooterXML == "" || s.ClearEvenFooter || strings.Contains(s.EvenFooterXML, "PAGE") {
				t.Errorf("TOCNoFooter must bind empty EvenFooterXML when odd_even header active: %+v", s)
			}
		case 3:
			foundBody = true
			if s.EvenFooterXML == "" || s.ClearEvenFooter || !strings.Contains(s.EvenFooterXML, "PAGE") {
				t.Errorf("body must bind EvenFooterXML with PAGE when odd_even header active: %+v", s)
			}
		}
	}
	if !foundFront || !foundTOC || !foundBody {
		t.Fatalf("missing expected specs: front=%v toc=%v body=%v", foundFront, foundTOC, foundBody)
	}
}

func TestResolveStaticTemplateHeaderTextCleansCAUHebtuAndDetectsUSTCSampleChapter(t *testing.T) {
	// 1. CAU：去除双学位斜杠写法及“第二章 双击页眉修改此处章节名称”交互提示语
	gotCAU := resolveStaticTemplateHeaderText("中国农业大学博士/硕士学位论文第二章 双击页眉修改此处章节名称", roleclassify.CoverMetadata{})
	if gotCAU != "中国农业大学学位论文" {
		t.Fatalf("CAU header = %q, want %q", gotCAU, "中国农业大学学位论文")
	}
	// 2. HEBTU：剥离开头前置字体字号提示“楷体小5”
	gotHEBTU := resolveStaticTemplateHeaderText("楷体小5河北师范大学本科生毕业论文（设计）", roleclassify.CoverMetadata{})
	if gotHEBTU != "河北师范大学本科生毕业论文（设计）" {
		t.Fatalf("HEBTU header = %q, want %q", gotHEBTU, "河北师范大学本科生毕业论文（设计）")
	}
	// 3. CCZU_HUM：保留末尾括号格式提示剥离
	gotCCZU := resolveStaticTemplateHeaderText("常州大学本科生毕业论文（设计）（居中 宋体 小四号）", roleclassify.CoverMetadata{})
	if gotCCZU != "常州大学本科生毕业论文（设计）" {
		t.Fatalf("CCZU_HUM header = %q, want %q", gotCCZU, "常州大学本科生毕业论文（设计）")
	}
	// 4. USTC：静态示例章名与前置栏目标签识别为动态 STYLEREF 候选，正常校名不误判
	for _, sample := range []string{"符号和缩略语说明", "第1章  引言", "第2章内容要素", "第3章撰写要求", "主要符号对照表"} {
		if !isTemplateSampleChapterHeaderText(sample) {
			t.Errorf("expected sample chapter header detected: %q", sample)
		}
	}
	for _, keep := range []string{"河北师范大学本科生毕业论文（设计）", "中国农业大学学位论文", "浙江大学本科生毕业论文（设计）", "第1章 某大学论文"} {
		if isTemplateSampleChapterHeaderText(keep) {
			t.Errorf("expected normal school header NOT flagged as sample chapter: %q", keep)
		}
	}
	// 5. Spec 构建联动：USTC 静态示例章名转为 STYLEREF，CAU 交互提示语清洗干净
	profileUSTC := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{Exists: true, Text: "第1章  引言"},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:   "odd_even",
			OddHeaderText:  "第1章  引言",
			EvenHeaderText: "符号和缩略语说明",
		},
	}
	specs := buildSectionHeaderFooterSpecs(profileUSTC, []sectionRoleKind{sectionKindCover, sectionKindFrontmatter, sectionKindTOC, sectionKindBody}, roleclassify.CoverMetadata{})
	bodySpec := specs[len(specs)-1]
	if !strings.Contains(bodySpec.DefaultHeaderXML, "STYLEREF") || strings.Contains(bodySpec.DefaultHeaderXML, "引言") {
		t.Fatalf("expected USTC odd header converted to STYLEREF, got %s", bodySpec.DefaultHeaderXML)
	}
	if !strings.Contains(bodySpec.EvenHeaderXML, "STYLEREF") || strings.Contains(bodySpec.EvenHeaderXML, "符号和缩略语说明") {
		t.Fatalf("expected USTC even header converted to STYLEREF, got %s", bodySpec.EvenHeaderXML)
	}
}

func TestDetectHeading1StyleRefTargetPrefersActiveDocStyleAndCleansAbstractHeaders(t *testing.T) {
	// 1. 静态栏目标签大小写不敏感识别
	for _, sample := range []string{"Abstract", "ABSTRACT", "摘要", "目录", "Contents", "在读期间取得的科研成果", "致谢", "参考文献"} {
		if !isTemplateSampleChapterHeaderText(sample) {
			t.Errorf("expected standalone template header detected: %q", sample)
		}
	}

	// 2. styles.xml 同时含未使用的 Heading1 和文档实际 heading_1 使用的 0bt1 → 必须返回 0bt1（而非 "1"）
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="0bt1"><w:name w:val="0bt1"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style>` +
		`</w:styles>`
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="H1"><w:pPr><w:pStyle w:val="0bt1"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H2"><w:pPr><w:pStyle w:val="0bt1"/></w:pPr><w:r><w:t>2 总体设计</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	path := writeCQRWSTDocxWithEntries(t,
		`<w:p w14:paraId="H1"><w:pPr><w:pStyle w:val="0bt1"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p w14:paraId="H2"><w:pPr><w:pStyle w:val="0bt1"/></w:pPr><w:r><w:t>2 总体设计</w:t></w:r></w:p>`,
		map[string]string{"word/styles.xml": stylesXML},
	)
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	assigns := []roleclassify.Assignment{
		{NodeID: "P:H1", Index: 0, Role: "heading_1", Trusted: true},
		{NodeID: "P:H2", Index: 1, Role: "heading_1", Trusted: true},
	}
	if got := detectHeading1StyleRefTargetForDoc(pkg, docXML, assigns); got != "0bt1" {
		t.Fatalf("detectHeading1StyleRefTargetForDoc() = %q, want %q", got, "0bt1")
	}

	// 3. 若文档 heading_1 均未挂载 pStyle → 返回 noSafeHeading1StyleRef，且 Spec 构建不发出悬空 STYLEREF
	docBare := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="H1"><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`
	if got := detectHeading1StyleRefTargetForDoc(pkg, docBare, assigns[:1]); got != noSafeHeading1StyleRef {
		t.Fatalf("expected noSafeHeading1StyleRef when heading_1 has no pStyle, got %q", got)
	}
	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{Exists: true, Text: "在读期间取得的科研成果"},
	}
	specs := buildSectionHeaderFooterSpecsWithStyleRef(profile, []sectionRoleKind{sectionKindCover, sectionKindBody}, roleclassify.CoverMetadata{}, noSafeHeading1StyleRef)
	for _, s := range specs {
		if strings.Contains(s.DefaultHeaderXML, "STYLEREF") || strings.Contains(s.DefaultHeaderXML, "科研成果") {
			t.Fatalf("must not emit dangling STYLEREF or sample header: %+v", s)
		}
	}
}

func TestResolveStaticTemplateHeaderTextStripsTrailingCQIESectionTag(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"重庆工程学院本科生毕业设计（论文）                                           ABSTRACT", "重庆工程学院本科生毕业设计（论文）"},
		{"重庆工程学院本科生毕业设计（论文）                                              1 绪论", "重庆工程学院本科生毕业设计（论文）"},
		{"重庆工程学院本科生毕业设计（论文）\u3000                        一 员工绩效考核基本理论综述", "重庆工程学院本科生毕业设计（论文）"},
		{"重庆工程学院本科生毕业设计（论文）                                             参考文献", "重庆工程学院本科生毕业设计（论文）"},
		{"浙江大学本科生毕业论文（设计）", "浙江大学本科生毕业论文（设计）"},
		{"某某学院 2026届 软件工程专业本科毕业论文 - 论文题目", "某某学院 2026届软件工程专业本科毕业论文 - 论文题目"},
	}
	for _, tc := range cases {
		if got := resolveStaticTemplateHeaderText(tc.in, roleclassify.CoverMetadata{}); got != tc.want {
			t.Errorf("resolveStaticTemplateHeaderText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEnsureTOCTitlePageBreakBefore(t *testing.T) {
	// 1. Keywords 末尾紧接目录且无分节符 → 自动注入 <w:pageBreakBefore/>
	docNoBreak := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>Keywords: flexible DC transmission</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>目  录</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	got, changed := ensureTOCTitlePageBreakBefore(docNoBreak, nil)
	if !changed || !strings.Contains(paragraphContaining(got, "目  录"), `<w:pageBreakBefore/>`) {
		t.Fatalf("expected pageBreakBefore injected on TOC title, changed=%v got=%s", changed, got)
	}
	if _, again := ensureTOCTitlePageBreakBefore(got, nil); again {
		t.Fatalf("expected idempotent false on second run")
	}

	// 2. 前段已带 <w:sectPr> 分节 → 不重复添加
	docWithSect := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>Keywords: test</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>目录</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	if _, changed2 := ensureTOCTitlePageBreakBefore(docWithSect, nil); changed2 {
		t.Fatalf("must not inject pageBreakBefore when previous paragraph carries sectPr")
	}
}

func TestEnsureBackmatterTitlesKeepNext(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>总结段落。</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[1] Author. Title.</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>致  谢</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>感谢导师。</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	got, changed := ensureBackmatterTitlesKeepNext(doc, nil)
	if !changed {
		t.Fatalf("expected backmatter titles to receive keepNext")
	}
	for _, title := range []string{"参考文献", "致  谢"} {
		if !strings.Contains(paragraphContaining(got, title), `<w:keepNext/>`) {
			t.Errorf("expected keepNext on %q: %s", title, paragraphContaining(got, title))
		}
	}
	if strings.Contains(paragraphContaining(got, "总结段落。"), `<w:keepNext`) {
		t.Errorf("ordinary prose must not receive keepNext")
	}
	if _, again := ensureBackmatterTitlesKeepNext(got, nil); again {
		t.Fatalf("expected idempotent false on second run")
	}
}
