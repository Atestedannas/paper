package templateprofile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitInlineInstructionNoteIgnoresEditorialOmissionNotes(t *testing.T) {
	role, host, note := splitInlineInstructionNote("（此后略去第三和第四章的标题）")
	if role != "" || host != "" || note != "" {
		t.Fatalf("omission note must not be classified as heading exemplar: role=%q host=%q note=%q", role, host, note)
	}
	role2, _, _ := splitInlineInstructionNote("（章的标题----三号仿宋加黑）")
	if role2 != "heading_1" {
		t.Fatalf("real heading style note expected heading_1, got %q", role2)
	}
}

func TestExemplarClusterMajorityResolvesOutlierAndRespectsFourTierPrecedence(t *testing.T) {
	tplPath := filepath.Join(t.TempDir(), "exemplar_majority.docx")
	// 构造 9 段小四宋体(sz=24) + 1 段手误五号楷体(sz=21) 的纯实例无样式论文，同时用户确认覆盖行距为 360
	var bodyParas strings.Builder
	for i := 0; i < 9; i++ {
		bodyParas.WriteString(`<w:p><w:pPr><w:jc w:val="both"/><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>这是一段用于测试无样式范例论文多样本统计聚类的标准学术正文段落样本内容，长度超过二十个汉字。</w:t></w:r></w:p>`)
	}
	bodyParas.WriteString(`<w:p><w:pPr><w:jc w:val="left"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="21"/></w:rPr><w:t>这是一段学长手误没有设置好字号和行距的个别异常正文段落，占比仅十分之一应当被多数派过滤。</w:t></w:r></w:p>`)

	writeDocxEntries(t, tplPath, map[string]string{
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:b/><w:sz w:val="32"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p>` +
			bodyParas.String() +
			`<w:p><w:r><w:t>表1.1 实验参数对比</w:t></w:r></w:p>` +
			`<w:tbl><w:tblPr><w:tblBorders><w:top w:val="single" w:sz="12"/><w:left w:val="nil"/><w:bottom w:val="single" w:sz="12"/><w:right w:val="nil"/><w:insideV w:val="nil"/></w:tblBorders></w:tblPr><w:tr><w:tc><w:tcPr><w:tcBorders><w:bottom w:val="single" w:sz="6"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>项目</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>数值</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`</w:body></w:document>`,
	})

	prof, err := Build(context.Background(), tplPath, Options{})
	if err != nil {
		t.Fatalf("Build(%s) error = %v", tplPath, err)
	}
	bodyRule, ok := prof.Styles["body"]
	if !ok {
		t.Fatal("Build() missing body style")
	}
	if bodyRule.FontEastAsia != "宋体" || bodyRule.FontSizeHalfPt != "24" || bodyRule.Line != "400" || bodyRule.LineRule != "exact" || bodyRule.Alignment != "both" {
		t.Errorf("majority body style = %+v, want 宋体/24/400(exact)/both", bodyRule)
	}
	if bodyRule.ReviewRequired {
		t.Errorf("bodyRule.ReviewRequired = true, want false after 9/10 majority resolution")
	}
	if prof.RulePack.TableStyle != "three-line" || prof.RulePack.TableTopBorderEighthPt != 12 || prof.RulePack.TableHeaderBorderEighthPt != 6 || prof.RulePack.TableBottomBorderEighthPt != 12 {
		t.Errorf("extracted table borders = %+v, want three-line 12/6/12", prof.RulePack)
	}
	if prof.RulePack.CaptionSeparator != "." || prof.RulePack.Heading1StylePattern != "decimal_space" {
		t.Errorf("extracted numbering rules = %+v, want sep='.' and h1='decimal_space'", prof.RulePack)
	}

	// 验证第 1 优先级（user_reviewed_requirement）高于多数派
	bodyRule.Line = "360"
	bodyRule.LineRule = "auto"
	bodyRule.PropertyEvidence["Line"] = PropertyEvidence{Value: "360", State: "resolved", Source: "user_reviewed_requirement:line"}
	bodyRule.PropertyEvidence["LineRule"] = PropertyEvidence{Value: "auto", State: "resolved", Source: "user_reviewed_requirement:line_rule"}
	prof.Styles["body"] = bodyRule
	ApplyExemplarClusterAndPrecedence(prof, tplPath, SampleScience)
	if got := prof.Styles["body"]; got.Line != "360" || got.LineRule != "auto" {
		t.Errorf("user override overwritten by majority: got %s(%s), want 360(auto)", got.Line, got.LineRule)
	}
}

func TestExemplarClusterRealCQAndLuTemplates(t *testing.T) {
	cqPath := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	luPath := filepath.Join("..", "..", "..", "uploads", "cq", "19软工9半卢堰鑫.docx")
	if _, err := os.Stat(cqPath); err != nil {
		t.Skipf("real CQ template unavailable: %v", err)
	}

	// 1. 测试 CQ 理工模式与文科自动切换
	cqSci, err := Build(context.Background(), cqPath, Options{PreferredSample: SampleScience})
	if err != nil {
		t.Fatalf("Build(cq, science) error = %v", err)
	}
	if !cqSci.RulePack.TwoCharTitleSpaced {
		t.Errorf("cqSci.RulePack.TwoCharTitleSpaced = false, want true (摘  要 / 目  录 / 致  谢)")
	}
	if cqSci.RulePack.CaptionSeparator != "." {
		t.Errorf("cqSci.RulePack.CaptionSeparator = %q, want \".\"", cqSci.RulePack.CaptionSeparator)
	}
	if cqSci.Styles["body"].ReviewRequired {
		t.Errorf("cqSci body still ReviewRequired=true: %+v", cqSci.Styles["body"])
	}

	artsSample := DetectStudentPreferredSample([]string{"一、员工绩效考核基本理论综述", "（一）绩效考核概念"})
	if artsSample != SampleArts {
		t.Fatalf("DetectStudentPreferredSample(arts) = %q, want %q", artsSample, SampleArts)
	}
	cqArts, err := Build(context.Background(), cqPath, Options{PreferredSample: artsSample})
	if err != nil {
		t.Fatalf("Build(cq, arts) error = %v", err)
	}
	if cqArts.Scope == nil || cqArts.Scope.SelectedSample != SampleArts {
		t.Errorf("cqArts.Scope = %+v, want SelectedSample=arts", cqArts.Scope)
	}

	// 2. 测试纯往届优秀成稿范例论文（卢堰鑫.docx）无样式提取
	if _, err := os.Stat(luPath); err == nil {
		luProf, err := Build(context.Background(), luPath, Options{})
		if err != nil {
			t.Fatalf("Build(lu exemplar) error = %v", err)
		}
		if body := luProf.Styles["body"]; body.FontEastAsia == "" || body.FontSizeHalfPt == "" {
			t.Errorf("pure exemplar body extraction incomplete: %+v", body)
		}
		if luProf.RulePack.TableStyle != "three-line" {
			t.Errorf("pure exemplar TableStyle = %q, want three-line", luProf.RulePack.TableStyle)
		}
	}
}

func TestDetectDynamicChapterHeader_StyleRefAndExtendedSentences(t *testing.T) {
	t.Run("single header with STYLEREF 1 sets dynamic chapter header and prefix", func(t *testing.T) {
		prof := &Profile{}
		headers := []templatePart{
			{
				Name: "word/header1.xml",
				XML: `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
					`<w:p><w:r><w:t>某某理工大学毕业设计</w:t></w:r><w:r><w:tab/></w:r>` +
					`<w:r><w:fldChar w:fldCharType="begin"/></w:r>` +
					`<w:r><w:instrText xml:space="preserve"> STYLEREF 1 \n </w:instrText></w:r>` +
					`<w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
					`<w:r><w:t>1 绪论</w:t></w:r>` +
					`<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:hdr>`,
			},
		}
		detectDynamicChapterHeaderFromParts(prof, headers)
		if !prof.RulePack.DynamicChapterHeader {
			t.Fatalf("expected DynamicChapterHeader=true for single STYLEREF 1 header")
		}
		if prof.RulePack.HeaderLeftText != "某某理工大学毕业设计" {
			t.Fatalf("HeaderLeftText = %q, want 某某理工大学毕业设计", prof.RulePack.HeaderLeftText)
		}
	})

	t.Run("chinese requirement sentences set dynamic header and even header text", func(t *testing.T) {
		tplPath := filepath.Join(t.TempDir(), "header_req.docx")
		writeDocxEntries(t, tplPath, map[string]string{
			"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
			"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>奇数页页眉为本章标题，偶数页页眉为“示例大学本科毕业论文”。</w:t></w:r></w:p>` +
				`</w:body></w:document>`,
		})
		prof, err := Build(context.Background(), tplPath, Options{})
		if err != nil {
			t.Fatalf("Build error = %v", err)
		}
		if !prof.RulePack.DynamicChapterHeader {
			t.Fatalf("expected DynamicChapterHeader=true from sentence requirement")
		}
		if prof.RulePack.HeaderLeftText != "示例大学本科毕业论文" {
			t.Fatalf("HeaderLeftText = %q, want 示例大学本科毕业论文", prof.RulePack.HeaderLeftText)
		}
		if !prof.HeaderEven.Exists || prof.HeaderEven.Text != "示例大学本科毕业论文" {
			t.Fatalf("HeaderEven = %+v, want Exists=true Text=示例大学本科毕业论文", prof.HeaderEven)
		}
	})
}

func TestExemplarClusterMultiSchoolCoreRoles(t *testing.T) {
	cases := []struct {
		code string
		rel  string
		want []string
	}{
		{"CAU", filepath.Join("..", "..", "..", "output", "official-schools-20261007", "cau-template.docx"), []string{"heading_1", "heading_2", "heading_3", "body", "table_caption", "figure_caption", "references"}},
		{"SDU_EX", filepath.Join("..", "..", "..", "output", "accuracy-20261004", "sdu-windpower-example-2.docx"), []string{"heading_1", "heading_2", "heading_3", "body", "figure_caption", "references"}},
		{"SEU", filepath.Join("..", "..", "..", "output", "university-review-20261012", "东南大学", "作者公开原件", "（含AI说明表）东南大学本科毕业设计（论文）参考模板（2025年3月修订）.docx"), []string{"heading_1", "heading_2", "heading_3", "body", "table_caption", "figure_caption", "references"}},
		{"JXUFE", filepath.Join("..", "..", "..", "output", "university-review-20261012", "江西财经大学", "转换副本", "硕士学位论文写作规范.docx"), []string{"heading_1", "heading_2", "heading_3", "body", "references"}},
	}
	for _, tc := range cases {
		if _, err := os.Stat(tc.rel); err != nil {
			continue
		}
		prof, err := Build(context.Background(), tc.rel, Options{})
		if err != nil {
			t.Fatalf("%s Build() error = %v", tc.code, err)
		}
		t.Logf("%s body = %+v", tc.code, prof.Styles["body"])
		for _, r := range tc.want {
			sr, ok := prof.Styles[r]
			if !ok || (sr.FontEastAsia == "" && sr.FontASCII == "" && sr.FontSizeHalfPt == "" && sr.Line == "") {
				t.Errorf("%s missing %s: got %+v", tc.code, r, sr)
			}
		}
	}
}

func TestExemplarClusterTOCFullWidthLeaderAndArtsHierarchy(t *testing.T) {
	t.Run("full-width leader TOC propagates generic TOC callout without clobbering level indent", func(t *testing.T) {
		tplPath := filepath.Join(t.TempDir(), "toc_fullwidth.docx")
		writeDocxEntries(t, tplPath, map[string]string{
			"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
			"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>目录</w:t></w:r><w:r><w:drawing><wp:anchor><a:graphic><a:graphicData><wps:wsp><wps:txbx><w:txbxContent><w:p><w:r><w:t>目录内容：目录要求自动生成，两端对齐，写到二级标题或三级标题为止。宋体五号字体，1.5倍行距。</w:t></w:r></w:p></w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>` +
				`<w:p><w:pPr><w:ind w:leftChars="0"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="24"/></w:rPr><w:t>1 绪论．．．．．．．．．．1</w:t></w:r></w:p>` +
				`<w:p><w:pPr><w:ind w:leftChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="24"/></w:rPr><w:t>2.1 研究背景．．．．．．．．．．4</w:t></w:r></w:p>` +
				`<w:p><w:pPr><w:ind w:leftChars="400"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="24"/></w:rPr><w:t>2.1.1 问题定义．．．．．．．．．．6</w:t></w:r></w:p>` +
				`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
				`<w:p><w:r><w:t>这是一段用于结束目录区的正文范例内容，确保目录项与正文段被准确切分出来。</w:t></w:r></w:p>` +
				`</w:body></w:document>`,
		})

		prof, err := Build(context.Background(), tplPath, Options{})
		if err != nil {
			t.Fatalf("Build() error = %v", err)
		}
		for _, tc := range []struct{ key, indent string }{
			{"toc_entry", "0"},
			{"toc_entry_2", "200"},
			{"toc_entry_3", "400"},
		} {
			rule, ok := prof.Styles[tc.key]
			if !ok {
				t.Fatalf("missing %s in profile.Styles", tc.key)
			}
			if rule.FontEastAsia != "宋体" || rule.FontSizeHalfPt != "21" || rule.Line != "360" || rule.LineRule != "auto" {
				t.Errorf("%s = %+v, want 宋体/21/360(auto)", tc.key, rule)
			}
			if rule.LeftChars != tc.indent {
				t.Errorf("%s LeftChars = %q, want %q preserved", tc.key, rule.LeftChars, tc.indent)
			}
		}
	})

	t.Run("arts TOC hierarchy resolves 1. XXX to toc_entry_3 even when body has 1.1", func(t *testing.T) {
		tplPath := filepath.Join(t.TempDir(), "toc_arts_with_decimal_body.docx")
		writeDocxEntries(t, tplPath, map[string]string{
			"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
			"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>目  录</w:t></w:r></w:p>` +
				`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>一、引言……1</w:t></w:r></w:p>` +
				`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>（一）背景……2</w:t></w:r></w:p>` +
				`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="21"/></w:rPr><w:t>1. 研究意义……5</w:t></w:r></w:p>` +
				`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
				`<w:p><w:r><w:t>1.1 正文规范示例</w:t></w:r></w:p>` +
				`</w:body></w:document>`,
		})

		prof, err := Build(context.Background(), tplPath, Options{})
		if err != nil {
			t.Fatalf("Build() error = %v", err)
		}
		t3, ok := prof.Styles["toc_entry_3"]
		if !ok {
			t.Fatalf("expected toc_entry_3 extracted from arts TOC '1. 研究意义……5', got styles keys: %+v", prof.Styles)
		}
		if t3.FontEastAsia != "楷体" || t3.FontSizeHalfPt != "21" {
			t.Errorf("toc_entry_3 = %+v, want 楷体/21", t3)
		}
	})
}

func TestInferExemplarHeadingLevelDecimalSubheadingsNotSwallowedBySingleDot(t *testing.T) {
	cases := []struct {
		text string
		want int
	}{
		{"1. 绪论", 1},
		{"1、引言", 1},
		{"2.1 xxx", 2},
		{"2.1.1 xxxx", 3},
		{"2.1.1.1 四级", 4},
		{"2.1 xxx．．．．．．．．4", 2},
		{"2.1.1 xxxx．．．．．6", 3},
	}
	for _, tc := range cases {
		if got := inferExemplarHeadingLevelWithContext(tc.text, "", nil, true); got != tc.want {
			t.Errorf("inferExemplarHeadingLevelWithContext(%q, hasDecimalH2=true) = %d, want %d", tc.text, got, tc.want)
		}
	}
}

func TestBuildExemplarStyleRoleMapExtractsCaptionTableAndReferenceStyles(t *testing.T) {
	styleSet := styleDefinitionSet{
		NameToID: map[string]string{
			"TextofReference": "57",
			"TableCaption":    "58",
			"表题样式":            "Style27",
			"图题样式":            "Style28",
			"表格内容":            "Style26",
			"中文摘要正文":          "Style19",
			"英文摘要正文":          "Style18",
		},
	}
	got := buildExemplarStyleRoleMap(styleSet)
	wants := map[string]string{
		"57":      "references",
		"58":      "table_caption",
		"Style27": "table_caption",
		"Style28": "figure_caption",
		"Style26": "table_body",
		"Style19": "abstract_body",
		"Style18": "abstract_en_body",
	}
	for id, want := range wants {
		if got[id] != want {
			t.Errorf("styleMap[%s] = %q, want %q", id, got[id], want)
		}
	}
}

func TestCoverInfoTableAndDateExtractExplicitUnbolded(t *testing.T) {
	tplPath := filepath.Join(t.TempDir(), "cover_unbold.docx")
	writeDocxEntries(t, tplPath, map[string]string{
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:t>本科毕业论文</w:t></w:r></w:p>` +
			`<w:tbl>` +
			`<w:tr><w:tc><w:p><w:pPr><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/></w:rPr></w:pPr><w:r><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/></w:rPr><w:t>学    院</w:t></w:r></w:p></w:tc>` +
			`<w:tc><w:p><w:pPr><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/><w:u w:val="single"/></w:rPr></w:pPr></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:p><w:pPr><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/></w:rPr></w:pPr><w:r><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/></w:rPr><w:t>专    业</w:t></w:r></w:p></w:tc>` +
			`<w:tc><w:p><w:pPr><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/><w:u w:val="single"/></w:rPr></w:pPr></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:p><w:pPr><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/></w:rPr></w:pPr><w:r><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/></w:rPr><w:t>指导教师</w:t></w:r></w:p></w:tc>` +
			`<w:tc><w:p><w:pPr><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="32"/><w:u w:val="single"/></w:rPr></w:pPr></w:p></w:tc></w:tr>` +
			`</w:tbl>` +
			`<w:p><w:pPr><w:jc w:val="center"/><w:rPr><w:sz w:val="28"/></w:rPr></w:pPr><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>2022年 X 月 X 日</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`</w:body></w:document>`,
	})
	prof, err := Build(context.Background(), tplPath, Options{})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	for _, role := range []string{"cover_field_label", "cover_field", "cover_date"} {
		rule, ok := prof.Styles[role]
		if !ok {
			t.Fatalf("missing %s in profile.Styles", role)
		}
		if !rule.BoldSet || rule.Bold {
			t.Errorf("%s expected BoldSet=true Bold=false, got BoldSet=%v Bold=%v (%+v)", role, rule.BoldSet, rule.Bold, rule)
		}
	}

	cqTpl := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	if _, err := os.Stat(cqTpl); err == nil {
		cqProf, err := Build(context.Background(), cqTpl, Options{})
		if err != nil {
			t.Fatalf("CQIE Build() error = %v", err)
		}
		for _, role := range []string{"cover_field_label", "cover_field", "cover_date"} {
			rule := cqProf.Styles[role]
			if !rule.BoldSet || rule.Bold {
				t.Errorf("CQIE %s expected BoldSet=true Bold=false, got BoldSet=%v Bold=%v", role, rule.BoldSet, rule.Bold)
			}
		}
	}
}
