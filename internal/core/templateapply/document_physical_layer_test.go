package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestEnsureSectionsHaveTemplatePageSetup(t *testing.T) {
	pageSetup := templateprofile.PageSetupRule{
		PageWidthTwips:    "11906",
		PageHeightTwips:   "16838",
		MarginTopTwips:    "1418",
		MarginBottomTwips: "1134",
		MarginLeftTwips:   "1418",
		MarginRightTwips:  "1134",
		HeaderMarginTwips: "851",
		FooterMarginTwips: "992",
	}
	docXML := `<w:document><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:t>正文</w:t></w:r></w:p>` +
		`<w:sectPr/>` +
		`</w:body></w:document>`

	got, changed := ensureSectionsHaveTemplatePageSetup(docXML, pageSetup)
	if changed != 2 {
		t.Fatalf("changed = %d, want 2", changed)
	}
	if strings.Count(got, `w:top="1418"`) != 2 || strings.Count(got, `w:header="851"`) != 2 || strings.Count(got, `w:footer="992"`) != 2 {
		t.Fatalf("expected all sections synced with template pgMar: %s", got)
	}
	if _, again := ensureSectionsHaveTemplatePageSetup(got, pageSetup); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestApplyBodySnapToGridOffOnlyWhenExactLineRule(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="B1"><w:r><w:t>正文段落</w:t></w:r></w:p>` +
		`<w:p w14:paraId="C1"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>func main() {}</w:t></w:r></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`</w:body></w:document>`
	roles := []roleclassify.Assignment{
		{NodeID: "p:B1", Role: "body", Index: 0, Trusted: true},
		{NodeID: "p:C1", Role: "body", Index: 1, Trusted: true},
	}

	autoProfile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {Line: "360", LineRule: "auto"}}}
	if _, changed := applyBodySnapToGridOffInDocumentXML(docXML, autoProfile, roles); changed != 0 {
		t.Fatalf("auto lineRule should not inject snapToGrid=0, got %d", changed)
	}

	exactProfile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {Line: "400", LineRule: "exact"}}}
	got, changed := applyBodySnapToGridOffInDocumentXML(docXML, exactProfile, roles)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only B1)", changed)
	}
	if !strings.Contains(got, `<w:snapToGrid w:val="0"/>`) || strings.Count(got, `<w:snapToGrid`) != 1 {
		t.Fatalf("expected snapToGrid=0 only on body B1: %s", got)
	}
	if _, again := applyBodySnapToGridOffInDocumentXML(got, exactProfile, roles); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestSyncSettingsXMLForTemplateOddEvenAndUpdateFields(t *testing.T) {
	base := `<?xml version="1.0" encoding="UTF-8"?><w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:evenAndOddHeaders/></w:settings>`

	uniform := &templateprofile.Profile{RulePack: templateprofile.RulePack{HeaderPolicy: "uniform"}}
	gotUniform, changed := syncSettingsXMLForTemplate(base, uniform)
	if !changed || strings.Contains(gotUniform, "evenAndOddHeaders") || !strings.Contains(gotUniform, `<w:updateFields w:val="true"/>`) {
		t.Fatalf("uniform sync failed: changed=%v xml=%s", changed, gotUniform)
	}
	if _, again := syncSettingsXMLForTemplate(gotUniform, uniform); again {
		t.Fatalf("expected uniform settings sync idempotent")
	}

	oddEven := &templateprofile.Profile{RulePack: templateprofile.RulePack{HeaderPolicy: "odd_even"}}
	gotOddEven, changed2 := syncSettingsXMLForTemplate(gotUniform, oddEven)
	if !changed2 || !strings.Contains(gotOddEven, `<w:evenAndOddHeaders/>`) || !strings.Contains(gotOddEven, `<w:updateFields w:val="true"/>`) {
		t.Fatalf("odd_even sync failed: changed=%v xml=%s", changed2, gotOddEven)
	}
}

func TestSanitizeDocDefaultsFontsInStylesXMLPreservesPPrDefault(t *testing.T) {
	pPrDefault := `<w:pPrDefault><w:pPr><w:spacing w:after="160" w:line="259" w:lineRule="auto"/></w:pPr></w:pPrDefault>`
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:asciiTheme="minorHAnsi" w:eastAsia="等线" w:eastAsiaTheme="minorEastAsia" w:hAnsi="Calibri" w:hAnsiTheme="minorHAnsi"/></w:rPr></w:rPrDefault>` + pPrDefault + `</w:docDefaults>` +
		`</w:styles>`
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman"},
		},
	}

	got, changed := sanitizeDocDefaultsFontsInStylesXML(stylesXML, profile)
	if !changed {
		t.Fatalf("expected docDefaults fonts cleaned")
	}
	for _, want := range []string{`w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:hAnsi="Times New Roman"`, pPrDefault} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, gone := range []string{`Calibri`, `等线`, `asciiTheme`, `eastAsiaTheme`, `hAnsiTheme`} {
		if strings.Contains(got, gone) {
			t.Errorf("placeholder %q still present in %s", gone, got)
		}
	}
	if _, again := sanitizeDocDefaultsFontsInStylesXML(got, profile); again {
		t.Fatalf("expected docDefaults sanitization idempotent")
	}
}

func TestSyncSettingsXMLForDocumentAndTemplateAvoidsBareEvenPages(t *testing.T) {
	base := `<?xml version="1.0" encoding="UTF-8"?><w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:evenAndOddHeaders/></w:settings>`
	oddEven := &templateprofile.Profile{RulePack: templateprofile.RulePack{HeaderPolicy: "odd_even"}}

	// 单面模式：document.xml 只有 default 页眉/页脚时必须移除 evenAndOddHeaders
	defaultOnlyDoc := `<w:document><w:body><w:sectPr><w:headerReference w:type="default" r:id="rId1"/><w:footerReference w:type="default" r:id="rId2"/></w:sectPr></w:body></w:document>`
	gotSingle, changed := syncSettingsXMLForDocumentAndTemplate(base, defaultOnlyDoc, oddEven)
	if !changed || strings.Contains(gotSingle, "evenAndOddHeaders") || !strings.Contains(gotSingle, `<w:updateFields w:val="true"/>`) {
		t.Fatalf("expected evenAndOddHeaders cleared when doc has only default refs: changed=%v xml=%s", changed, gotSingle)
	}

	// 双面模式：document.xml 确实包含 w:type="even" 时保留/写入 evenAndOddHeaders
	withEvenDoc := `<w:document><w:body><w:sectPr><w:headerReference w:type="default" r:id="rId1"/><w:headerReference w:type="even" r:id="rId2"/><w:footerReference w:type="even" r:id="rId3"/></w:sectPr></w:body></w:document>`
	gotDuplex, changed2 := syncSettingsXMLForDocumentAndTemplate(gotSingle, withEvenDoc, oddEven)
	if !changed2 || !strings.Contains(gotDuplex, `<w:evenAndOddHeaders/>`) {
		t.Fatalf("expected evenAndOddHeaders enabled when doc has even refs: changed=%v xml=%s", changed2, gotDuplex)
	}
}

func TestNormalizeCompoundFontNamesInXML(t *testing.T) {
	raw := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:rPr><w:rFonts w:ascii="time;Times New Roman" w:hAnsi="time;Times New Roman" w:eastAsia="宋体;SimSun" w:cs="黑体;SimHei"/></w:rPr><w:t>正文</w:t></w:r></w:p>` +
		`<w:p><w:r><w:txbxContent><w:p><w:r><w:rPr><w:rFonts w:ascii="time" w:hAnsi="Consolas" w:eastAsia="华文仿宋" w:cs="宋体;SimSun"/></w:rPr><w:t>流程图节点</w:t></w:r></w:p></w:txbxContent></w:r></w:p>` +
		`</w:body></w:document>`

	got, changes := normalizeCompoundFontNamesInXML(raw)
	if changes != 6 {
		t.Fatalf("expected 6 normalized font attrs, got %d in %s", changes, got)
	}
	for _, want := range []string{
		`w:ascii="Times New Roman"`,
		`w:hAnsi="Times New Roman"`,
		`w:eastAsia="宋体"`,
		`w:cs="黑体"`,
		`w:hAnsi="Consolas"`,
		`w:eastAsia="华文仿宋"`,
		`w:cs="宋体"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, ";SimSun") || strings.Contains(got, ";SimHei") || strings.Contains(got, `w:ascii="time"`) {
		t.Errorf("compound or truncated font name remained in %s", got)
	}
	// 二次调用必须幂等
	if _, again := normalizeCompoundFontNamesInXML(got); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestNormalizeFlowchartTextboxesPreventsClippingAndPreservesTextAndCoords(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml"><w:body>` +
		// Box 1: 查阅文献，确定课题 (105.4x21.2pt, sz=24=12pt -> 必然溢出，需缩小字号并紧缩行距)
		`<wps:wsp><wps:spPr><a:xfrm><a:off x="1779840" y="65520"/><a:ext cx="1338480" cy="269280"/></a:xfrm></wps:spPr>` +
		`<wps:txbx><w:txbxContent><w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>查阅文献，确定课题</w:t></w:r></w:p></w:txbxContent></wps:txbx>` +
		`<wps:bodyPr wrap="square" anchor="t"><a:noAutofit/></wps:bodyPr></wps:wsp>` +
		// Box 2: 确定研究对象 (105.5x21.2pt, sz=21=10.5pt -> 单行宽裕，保持 sz=21 不缩小且水平居中)
		`<wps:wsp><wps:spPr><a:xfrm><a:off x="1905120" y="1043280"/><a:ext cx="1339920" cy="269280"/></a:xfrm></wps:spPr>` +
		`<wps:txbx><w:txbxContent><w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="21"/><w:szCs w:val="24"/></w:rPr><w:t>确定研究对象</w:t></w:r></w:p></w:txbxContent></wps:txbx>` +
		`<wps:bodyPr wrap="square" anchor="t"><a:noAutofit/></wps:bodyPr></wps:wsp>` +
		// Box 3: 质量控制含尾部空段 (113x73.6pt -> 保留空 <w:p> 节点，压紧至 line=20)
		`<wps:wsp><wps:spPr><a:xfrm><a:off x="100" y="200"/><a:ext cx="1435100" cy="934720"/></a:xfrm></wps:spPr>` +
		`<wps:txbx><w:txbxContent>` +
		`<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="21"/><w:szCs w:val="24"/></w:rPr><w:t>质量控制：选取信效度良好的问卷进行调查；采用标准化流程收集问卷，核查数据有效性，剔除无效样本</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:sz w:val="24"/></w:rPr></w:r></w:p>` +
		`</w:txbxContent></wps:txbx><wps:bodyPr wrap="square" anchor="t"><a:noAutofit/></wps:bodyPr></wps:wsp>` +
		`<v:textbox><w:txbxContent><w:p><w:r><w:t>fallback</w:t></w:r></w:p></w:txbxContent></v:textbox>` +
		`</w:body></w:document>`

	got, changes := normalizeFlowchartTextboxesInDocumentXML(doc)
	if changes < 3 {
		t.Fatalf("expected >=3 flowchart textbox changes, got %d", changes)
	}
	// 1. 坐标与全部可见文本必须零改动
	for _, keep := range []string{
		`<a:off x="1779840" y="65520"/><a:ext cx="1338480" cy="269280"/>`,
		`<a:off x="1905120" y="1043280"/><a:ext cx="1339920" cy="269280"/>`,
		`查阅文献，确定课题`, `确定研究对象`, `质量控制：选取信效度良好的问卷进行调查；采用标准化流程收集问卷，核查数据有效性，剔除无效样本`,
		`inset="2pt,1pt,2pt,1pt"`, `anchor="ctr"`, `<a:normAutofit/>`, `w:lineRule="exact"`,
	} {
		if !strings.Contains(got, keep) {
			t.Errorf("missing %q in normalized XML", keep)
		}
	}
	// 2. 溢出方框应缩小字号（<24），宽裕方框保持 21 不缩小且居中
	wsps := physWspBlockPattern.FindAllString(got, -1)
	if len(wsps) != 3 {
		t.Fatalf("expected 3 wsp blocks, got %d", len(wsps))
	}
	if strings.Contains(wsps[0], `<w:sz w:val="24"/>`) {
		t.Errorf("expected overflowing box 1 shrunk below sz=24, got %s", wsps[0])
	}
	if !strings.Contains(wsps[1], `<w:sz w:val="21"/>`) || !strings.Contains(wsps[1], `w:val="center"`) {
		t.Errorf("expected spacious box 2 to keep sz=21 and center-align, got %s", wsps[1])
	}
	// 3. box 3 必须仍保留 2 个 <w:p>、尾部空段压紧至 line="20"，且多行正文因避头尾折行余量自动下调字号至 <21
	if gotParas := len(physTxbxParaPattern.FindAllString(wsps[2], -1)); gotParas != 2 {
		t.Errorf("expected box 3 to preserve both <w:p> nodes, got %d", gotParas)
	}
	if !strings.Contains(wsps[2], `w:line="20"`) {
		t.Errorf("expected trailing empty paragraph in box 3 compacted to line=20, got %s", wsps[2])
	}
	if strings.Contains(wsps[2], `<w:sz w:val="21"/>`) {
		t.Errorf("expected multi-line Chinese box 3 shrunk below sz=21 to leave bottom margin, got %s", wsps[2])
	}
	// 4. 幂等校验
	if _, again := normalizeFlowchartTextboxesInDocumentXML(got); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second run, got %d", again)
	}
}

func TestClampUnsafeFooterMarginClearance(t *testing.T) {
	// 1. 重庆工程中间节脏边距 bottom=1418 footer=1191（净空仅 227 < 360）→ 安全下调至 998
	dirty := `<w:pgMar w:top="1418" w:right="1418" w:bottom="1418" w:left="1418" w:header="851" w:footer="1191" w:gutter="0"/>`
	got := clampUnsafeFooterMarginClearance(dirty)
	if !strings.Contains(got, `w:footer="998"`) {
		t.Fatalf("expected w:footer clamped to 998, got %s", got)
	}
	if again := clampUnsafeFooterMarginClearance(got); again != got {
		t.Fatalf("expected idempotent result, got %s", again)
	}

	// 2. 合规节 bottom=1418 footer=992（净空 426 >= 360）→ 零改动
	okTag := `<w:pgMar w:top="1418" w:right="1418" w:bottom="1418" w:left="1418" w:header="851" w:footer="992" w:gutter="0"/>`
	if gotOK := clampUnsafeFooterMarginClearance(okTag); gotOK != okTag {
		t.Fatalf("expected compliant footer untouched, got %s", gotOK)
	}

	// 3. 紧凑标准模板 bottom=1134 footer=992 → 尊重模板原值不误改
	compact := `<w:pgMar w:top="1418" w:right="1134" w:bottom="1134" w:left="1418" w:header="851" w:footer="992" w:gutter="0"/>`
	if gotCompact := clampUnsafeFooterMarginClearance(compact); gotCompact != compact {
		t.Fatalf("expected compact template footer untouched, got %s", gotCompact)
	}

	// 4. 其它过厚页脚脏节 bottom=1300 footer=1150 → 安全下调至 880
	tight := `<w:pgMar w:top="1000" w:right="1000" w:bottom="1300" w:left="1000" w:header="500" w:footer="1150" w:gutter="0"/>`
	gotTight := clampUnsafeFooterMarginClearance(tight)
	if !strings.Contains(gotTight, `w:footer="880"`) {
		t.Fatalf("expected w:footer clamped to 880, got %s", gotTight)
	}
}

func TestApplyLongTOCRightReserveIndentInDocumentXML(t *testing.T) {
	longTitle := "1.1 课题背景及研究意义（Background and Research Significance of the Subject）"
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC2"/><w:tabs><w:tab w:val="left" w:pos="720"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="21"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc1"><w:r><w:t>` + longTitle + `</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc1 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC1"/><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="24"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc2"><w:r><w:t>1 绪论</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc2 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`</w:body></w:document>`

	got, changed := applyLongTOCRightReserveIndentInDocumentXML(docXML, &templateprofile.Profile{})
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only long TOC 1.1)", changed)
	}
	pLong := paragraphContaining(got, "课题背景及研究意义")
	if !strings.Contains(pLong, `w:right="900"`) {
		t.Errorf("expected w:right=900 on long TOC entry: %s", pLong)
	}
	if !strings.Contains(pLong, `w:pos="8296"`) {
		t.Errorf("expected right tab stop preserved at 8296: %s", pLong)
	}
	pShort := paragraphContaining(got, "1 绪论")
	if strings.Contains(pShort, `w:right=`) {
		t.Errorf("short TOC entry must not be modified: %s", pShort)
	}
	if _, again := applyLongTOCRightReserveIndentInDocumentXML(got, &templateprofile.Profile{}); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}

	// 样例默认的 RightTwips="0"（无 explicit_requirement）应放行写入 480
	sampleZeroProfile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_2": {RightTwips: "0"},
		},
	}
	if _, applied := applyLongTOCRightReserveIndentInDocumentXML(docXML, sampleZeroProfile); applied != 1 {
		t.Fatalf("expected 1 change when template only has sampled RightTwips=0, got %d", applied)
	}

	// 模板显式正值 RightTwips 或 explicit_requirement 时必须跳过
	explicitProfile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_2": {RightTwips: "240"},
		},
	}
	if _, skipped := applyLongTOCRightReserveIndentInDocumentXML(docXML, explicitProfile); skipped != 0 {
		t.Fatalf("expected 0 changes when template explicitly declares positive RightTwips, got %d", skipped)
	}
	explicitZeroProfile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_2": {
				RightTwips: "0",
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"RightTwips": {State: "resolved", Value: "0", Source: "explicit_requirement: 目录右缩进严格为0"},
				},
			},
		},
	}
	if _, skipped := applyLongTOCRightReserveIndentInDocumentXML(docXML, explicitZeroProfile); skipped != 0 {
		t.Fatalf("expected 0 changes when template has explicit_requirement RightTwips=0, got %d", skipped)
	}
}

func TestLongTOCRightReserveAcrossFontSizesAndRebuildPath(t *testing.T) {
	longTitle := "1.1 课题背景及研究意义（Background and Research Significance of the Subject）"
	for _, sz := range []string{"21", "24", "28"} {
		docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:pPr><w:pStyle w:val="TOC2"/><w:tabs><w:tab w:val="left" w:pos="720"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:ind w:left="480"/><w:rPr><w:sz w:val="` + sz + `"/></w:rPr></w:pPr>` +
			`<w:hyperlink w:anchor="_Toc1"><w:r><w:t>` + longTitle + `</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc1 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
			`</w:body></w:document>`
		got, changed := applyLongTOCRightReserveIndentInDocumentXML(docXML, &templateprofile.Profile{})
		if changed != 1 || !strings.Contains(got, `w:right="900"`) {
			t.Errorf("sz=%s expected w:right=900 applied, changed=%d got=%s", sz, changed, got)
		}
		if !strings.Contains(got, `w:left="480"`) {
			t.Errorf("sz=%s expected original w:left=480 preserved: %s", sz, got)
		}
	}

	// 验证原生 TOC 重建路径同步保留 w:right="480"
	rebuiltDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="T0"><w:r><w:t>目  录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="T1"><w:r><w:t>1.1 课题背景及研究意义....1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H1"><w:r><w:t>` + longTitle + `</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H2"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "P:T0", Index: 0, Role: "toc_title", Trusted: true},
		{NodeID: "P:T1", Index: 1, Role: "toc_entry", Trusted: true},
		{NodeID: "P:H1", Index: 2, Role: "heading_2", Trusted: true},
		{NodeID: "P:H2", Index: 3, Role: "heading_1", Trusted: true},
	}
	outXML, n, _, ok := RebuildManualTOCToNativeFieldInXML(rebuiltDoc, &templateprofile.Profile{}, assigns)
	if !ok || n != 2 {
		t.Fatalf("RebuildManualTOCToNativeFieldInXML ok=%v n=%d", ok, n)
	}
	pLong := paragraphContaining(outXML, "课题背景及研究意义")
	if !strings.Contains(pLong, `w:right="900"`) {
		t.Errorf("expected rebuilt long TOC entry to carry w:right=900: %s", pLong)
	}
	pShort := paragraphContaining(outXML, "1 绪论")
	if strings.Contains(pShort, `w:right=`) {
		t.Errorf("expected rebuilt short TOC entry without w:right: %s", pShort)
	}
}

func TestApplyLongTOCRightReserveResolvesTargetBookmarkHeadingText(t *testing.T) {
	shortCached := "1.1 课题背景及研究意义"
	fullHeading := "1.1 课题背景及研究意义（Background and Research Significance of the Subject）"
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC2"/><w:tabs><w:tab w:val="left" w:pos="720"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="21"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc168528317"><w:r><w:t>` + shortCached + `</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc168528317 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC1"/><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="24"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc168528318"><w:r><w:t>1 绪论</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc168528318 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:bookmarkStart w:id="1" w:name="_Toc168528317"/><w:r><w:t>` + fullHeading + `</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p><w:bookmarkStart w:id="2" w:name="_Toc168528318"/><w:r><w:t>1 绪论</w:t></w:r><w:bookmarkEnd w:id="2"/></w:p>` +
		`</w:body></w:document>`

	got, changed := applyLongTOCRightReserveIndentInDocumentXML(docXML, &templateprofile.Profile{})
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (resolved via _Toc168528317 bookmark heading)", changed)
	}
	pLong := paragraphContaining(got, `w:anchor="_Toc168528317"`)
	if !strings.Contains(pLong, `w:right="900"`) {
		t.Fatalf("expected w:right=900 on short-cached bilingual TOC entry: %s", pLong)
	}
	pShort := paragraphContaining(got, `w:anchor="_Toc168528318"`)
	if strings.Contains(pShort, `w:right=`) {
		t.Fatalf("short TOC entry must not carry w:right: %s", pShort)
	}
}

func TestNormalizeDocumentPhysicalLayerCleansCompoundFontsInCommentsAndHeaders(t *testing.T) {
	origComments := `<w:comments xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:comment w:id="1"><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体;SimSun" w:ascii="time;Times New Roman"/></w:rPr><w:t>批注</w:t></w:r></w:p></w:comment></w:comments>`
	path := writeCQRWSTDocxWithEntries(t,
		`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体;SimSun"/></w:rPr><w:t>正文</w:t></w:r></w:p>`,
		map[string]string{
			"word/comments.xml": origComments,
			"word/header1.xml":  `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体;SimHei"/></w:rPr><w:t>页眉</w:t></w:r></w:p></w:hdr>`,
			"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="S1"><w:rPr><w:rFonts w:eastAsia="楷体;KaiTi"/></w:rPr></w:style></w:styles>`,
		},
	)
	if _, err := NormalizeDocumentPhysicalLayer(context.Background(), path, &templateprofile.Profile{}, nil); err != nil {
		t.Fatalf("NormalizeDocumentPhysicalLayer() error = %v", err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"word/document.xml", "word/header1.xml", "word/styles.xml"} {
		raw, ok := pkg.Get(part)
		if !ok {
			t.Fatalf("missing part %s", part)
		}
		if strings.Contains(string(raw), ";") {
			t.Errorf("part %s still contains compound font semicolon: %s", part, string(raw))
		}
	}
	// 受保护的批注部件必须逐字节原样保留，防止 repaircontract 关系 SHA256 校验失败
	commentsRaw, ok := pkg.Get("word/comments.xml")
	if !ok {
		t.Fatal("missing part word/comments.xml")
	}
	if string(commentsRaw) != origComments {
		t.Errorf("word/comments.xml was mutated:\nwant: %s\ngot:  %s", origComments, string(commentsRaw))
	}
	if _, err := NormalizeDocumentPhysicalLayer(context.Background(), path, &templateprofile.Profile{}, nil); err != nil {
		t.Fatalf("second pass error = %v", err)
	}
}

func TestNormalizeDocumentPhysicalLayerSyncsLongTOCRightReserveToStylesXML(t *testing.T) {
	fullHeading := "1.1 课题背景及研究意义（Background and Research Significance of the Subject）"
	docBody := `<w:p><w:pPr><w:pStyle w:val="TOC2"/><w:tabs><w:tab w:val="left" w:pos="720"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="28"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc168528317"><w:r><w:t>1.1 课题背景及研究意义</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc168528317 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC1"/><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="24"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc168528318"><w:r><w:t>1 绪论</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc168528318 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:bookmarkStart w:id="1" w:name="_Toc168528317"/><w:r><w:t>` + fullHeading + `</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p><w:bookmarkStart w:id="2" w:name="_Toc168528318"/><w:r><w:t>1 绪论</w:t></w:r><w:bookmarkEnd w:id="2"/></w:p>`
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/><w:pPr><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:pPr><w:ind w:firstLineChars="0" w:firstLine="0"/></w:pPr><w:rPr><w:szCs w:val="20"/></w:rPr></w:style>` +
		`</w:styles>`
	path := writeCQRWSTDocxWithEntries(t, docBody, map[string]string{"word/styles.xml": stylesXML})

	if _, err := NormalizeDocumentPhysicalLayer(context.Background(), path, &templateprofile.Profile{}, nil); err != nil {
		t.Fatalf("NormalizeDocumentPhysicalLayer() error = %v", err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	gotStylesRaw, _ := pkg.Get("word/styles.xml")
	gotStyles := string(gotStylesRaw)
	idx2 := strings.Index(gotStyles, `w:styleId="TOC2"`)
	if idx2 < 0 {
		t.Fatalf("missing TOC2 in styles.xml: %s", gotStyles)
	}
	toc2Block := gotStyles[idx2:]
	if !strings.Contains(toc2Block, `w:right="900"`) {
		t.Errorf("expected TOC2 style synced with w:right=900: %s", toc2Block)
	}
	if !strings.Contains(toc2Block, `w:val="right" w:leader="dot" w:pos="8296"`) {
		t.Errorf("expected TOC2 style synced with right dot tab stop: %s", toc2Block)
	}
	toc1Block := gotStyles[:idx2]
	if strings.Contains(toc1Block, `w:right=`) {
		t.Errorf("unaffected TOC1 style must not gain w:right: %s", toc1Block)
	}
	// 幂等验证
	if _, sc := syncLongTOCRightReserveToStylesXML(gotStyles, []string{"TOC2"}, longTOCRightReserveTwips, 8296, map[string]int{"TOC2": 8296}); sc != 0 {
		t.Fatalf("expected idempotent 0 style changes, got %d", sc)
	}
}

func TestNormalizeDocumentPhysicalLayerSyncsTOC2HierarchyLeftIndentToStylesXML(t *testing.T) {
	fullHeading := "1.1 课题背景及研究意义（Background and Research Significance of the Subject）"
	docBody := `<w:p><w:pPr><w:pStyle w:val="TOC2"/><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:rPr><w:sz w:val="28"/></w:rPr></w:pPr>` +
		`<w:hyperlink w:anchor="_Toc168528317"><w:r><w:t>1.1 课题背景及研究意义</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc168528317 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:bookmarkStart w:id="1" w:name="_Toc168528317"/><w:r><w:t>` + fullHeading + `</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/><w:pPr><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:pPr><w:ind w:firstLine="0"/></w:pPr></w:style>` +
		`</w:styles>`
	path := writeCQRWSTDocxWithEntries(t, docBody, map[string]string{"word/styles.xml": stylesXML})

	prof := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_2": {LeftTwips: "420", LeftChars: "200"},
		},
	}
	if _, err := NormalizeDocumentPhysicalLayer(context.Background(), path, prof, nil); err != nil {
		t.Fatalf("NormalizeDocumentPhysicalLayer() error = %v", err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := pkg.Get("word/styles.xml")
	got := string(raw)
	idx := strings.Index(got, `w:styleId="TOC2"`)
	if idx < 0 {
		t.Fatalf("missing TOC2: %s", got)
	}
	toc2 := got[idx:]
	for _, want := range []string{`w:left="420"`, `w:leftChars="200"`, `w:right="900"`, `w:val="right" w:leader="dot" w:pos="8296"`} {
		if !strings.Contains(toc2, want) {
			t.Errorf("TOC2 missing %s: %s", want, toc2)
		}
	}
	// 幂等校验
	if _, sc := syncTemplateTOCStylesToStylesXML(got, prof); sc != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", sc)
	}
}

func TestCollapseDuplicateTabsInNativeTOCParagraphs(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="_Toc1"><w:r><w:t>Abstract</w:t></w:r>` +
		`<w:r w:rsidR="0093436E"><w:tab/></w:r><w:r w:rsidR="0093436E"><w:tab/></w:r>` +
		`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGEREF _Toc1 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>IX</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:r><w:t>正文</w:t></w:r><w:r><w:tab/></w:r><w:r><w:tab/></w:r><w:r><w:t>缩进</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changes := collapseDuplicateTabsInNativeTOCParagraphs(docXML)
	if changes != 1 {
		t.Fatalf("changes = %d, want 1", changes)
	}
	pTOC := paragraphContaining(got, "Abstract")
	if strings.Count(pTOC, "<w:tab/>") != 1 {
		t.Errorf("expected single <w:tab/> in TOC paragraph, got %s", pTOC)
	}
	if !strings.Contains(pTOC, "Abstract") || !strings.Contains(pTOC, "IX") {
		t.Errorf("TOC text must remain untouched: %s", pTOC)
	}
	pBody := paragraphContaining(got, "正文")
	if strings.Count(pBody, "<w:tab/>") != 2 {
		t.Errorf("body paragraph tabs must not be touched: %s", pBody)
	}
	if _, again := collapseDuplicateTabsInNativeTOCParagraphs(got); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestSyncTemplateTOCStylesCleansLeftTabAndDirtyItalicAndAddsDotTab(t *testing.T) {
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/><w:pPr><w:tabs><w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs><w:ind w:firstLine="0"/></w:pPr><w:rPr><w:b/><w:bCs/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="TOC3"><w:name w:val="toc 3"/><w:pPr><w:ind w:left="480"/></w:pPr><w:rPr><w:i/><w:iCs/><w:sz w:val="20"/></w:rPr></w:style>` +
		`</w:styles>`

	got, sc := syncTemplateTOCStylesToStylesXML(stylesXML, &templateprofile.Profile{})
	if sc != 2 {
		t.Fatalf("changes = %d, want 2 (TOC1 + TOC3)", sc)
	}
	idx3 := strings.Index(got, `w:styleId="TOC3"`)
	if idx3 < 0 {
		t.Fatalf("missing TOC3 in %s", got)
	}
	toc1, toc3 := got[:idx3], got[idx3:]
	if strings.Contains(toc1, `w:val="left"`) {
		t.Errorf("expected TOC1 stray left tab removed: %s", toc1)
	}
	if !strings.Contains(toc1, `w:val="right" w:leader="dot" w:pos="8296"`) {
		t.Errorf("expected TOC1 right dot tab preserved: %s", toc1)
	}
	if !strings.Contains(toc3, `w:val="right" w:leader="dot"`) {
		t.Errorf("expected TOC3 right dot tab added: %s", toc3)
	}
	if strings.Contains(toc3, `<w:i/>`) || strings.Contains(toc3, `<w:iCs/>`) {
		t.Errorf("expected TOC3 dirty italic removed: %s", toc3)
	}
	if _, again := syncTemplateTOCStylesToStylesXML(got, &templateprofile.Profile{}); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}

	// 当模板明确要求 toc_3 斜体时，必须保留 <w:i/><w:iCs/>
	italicProf := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"toc_3": {Italic: true, ItalicSet: true},
		},
	}
	gotKeep, _ := syncTemplateTOCStylesToStylesXML(stylesXML, italicProf)
	if !strings.Contains(gotKeep[strings.Index(gotKeep, `w:styleId="TOC3"`):], `<w:i/>`) {
		t.Errorf("expected TOC3 italic preserved when template specifies Italic=true: %s", gotKeep)
	}
}
