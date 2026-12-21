package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestApplyTableFormattingFormatsThreeLineWidthHeaderAndCells(t *testing.T) {
	// 构造含越界宽度、浮动属性、全框线与两行的表格，外加一张受保护的封面信息表
	coverTbl := `<w:tbl><w:tblPr><w:tblW w:w="9000" w:type="dxa"/></w:tblPr><w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>基于深度学习的论文系统</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>计算机学院</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	dataTbl := `<w:tbl><w:tblPr><w:tblpPr w:leftFromText="180"/><w:tblW w:w="14000" w:type="dxa"/><w:tblBorders><w:left w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="7000"/><w:gridCol w:w="7000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:tcW w:w="7000" w:type="dxa"/></w:tcPr><w:p><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>指标</w:t></w:r></w:p></w:tc><w:tc><w:tcPr><w:tcW w:w="7000" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>数值</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:tcPr><w:tcW w:w="7000" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>F1</w:t></w:r></w:p></w:tc><w:tc><w:tcPr><w:tcW w:w="7000" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>0.98</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	path := writeCQRWSTDocx(t, coverTbl+dataTbl)

	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1800",
			MarginRightTwips: "1800", // printable = 8306
		},
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontHAnsi:      "Times New Roman",
				FontSizeHalfPt: "21",
				Alignment:      "center",
				Line:           "240",
				LineRule:       "auto",
			},
		},
	}

	count, err := ApplyTableFormatting(context.Background(), path, profile)
	if err != nil || count != 1 {
		t.Fatalf("ApplyTableFormatting = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{
		`<w:tblW w:w="8306" w:type="dxa"/>`,
		`<w:jc w:val="center"/>`,
		`<w:tblHeader/>`,
		`<w:cantSplit/>`,
		`w:eastAsia="宋体"`,
		`<w:sz w:val="21"`,
		`<w:b/>`, // 保留表头局部加粗
	} {
		if !strings.Contains(got, want) {
			t.Errorf("formatted table missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, `<w:tblpPr`) {
		t.Errorf("floating tblpPr should be removed: %s", got)
	}
	// 封面表宽度应保留 9000 不被改写
	if !strings.Contains(got, `<w:tblW w:w="9000" w:type="dxa"/>`) {
		t.Errorf("cover layout table was unexpectedly altered: %s", got)
	}

	// 校验三线表边框语义
	for _, bdr := range []string{`<w:top `, `<w:bottom `, `<w:insideH `, `<w:left w:val="nil"`, `<w:insideV w:val="nil"`} {
		if !strings.Contains(got, bdr) {
			t.Errorf("expected three-line border marker %s in %s", bdr, got)
		}
	}
	// 幂等校验
	again, err := ApplyTableFormatting(context.Background(), path, profile)
	if err != nil || again != 0 {
		t.Errorf("second ApplyTableFormatting = %d, %v, want 0/nil", again, err)
	}
}

func TestApplyTableFormattingCrossPageBordersCodeBoxUseCaseAndKeepNext(t *testing.T) {
	// 1. 1x1 代码框表（含四周单线与灰色底纹）
	codeBox := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:left w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="8000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:shd w:fill="F2F2F2"/></w:tcPr><w:p><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>func main() {}</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`

	// 2. 表题 + 跨页多行用例三线表（模板自定义线宽 16/8/16）
	tableCap := `<w:p><w:r><w:t>表3.1 用户登录模块详细测试用例说明</w:t></w:r></w:p>`
	useCaseTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="6000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>用例项</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>操作步骤说明</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>登录校验</w:t></w:r></w:p></w:tc><w:tc><w:tcPr><w:tcBorders><w:bottom w:val="single" w:sz="4"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>第一步打开系统登录首页，输入合法的用户名与密码后点击提交按钮并观察跳转结果是否符合预期。</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>异常锁定</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>连续五次输入错误口令后验证账号是否进入十五分钟安全锁定状态并记录审计日志。</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`

	// 3. 单图段落 + 下方图题
	imgAndCap := `<w:p><w:r><w:drawing><w:inline/></w:drawing></w:r></w:p><w:p><w:r><w:t>图3.1 登录时序图</w:t></w:r></w:p>`

	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1418",
			MarginRightTwips: "1418",
		},
		RulePack: templateprofile.RulePack{
			TableStyle:                "three-line",
			TableTopBorderEighthPt:    16,
			TableHeaderBorderEighthPt: 8,
			TableBottomBorderEighthPt: 16,
		},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "21",
				Alignment:      "center",
			},
		},
	}

	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		codeBox + tableCap + useCaseTbl + imgAndCap +
		`</w:body></w:document>`

	got, changes := ApplyTableFormattingToDocumentXML(docXML, profile)
	if changes < 3 {
		t.Fatalf("ApplyTableFormattingToDocumentXML() changes = %d, want >= 3", changes)
	}
	// 代码框四周边框与底纹必须原样保护
	if !strings.Contains(got, `<w:shd w:fill="F2F2F2"/>`) || !strings.Contains(got, `<w:left w:val="single" w:sz="4"/>`) {
		t.Errorf("1x1 code box borders/shading were unexpectedly destroyed:\n%s", got)
	}
	// 模板动态线宽 16/8/16 生效，且数据行不写 bottom=nil（保证跨页拆分处上一页底部自动封底线）
	if !strings.Contains(got, `<w:top w:val="single" w:sz="16"`) || !strings.Contains(got, `<w:bottom w:val="single" w:sz="8"`) {
		t.Errorf("dynamic template border widths 16/8/16 not applied:\n%s", got)
	}
	if strings.Contains(got, `<w:bottom w:val="nil"/>`) {
		t.Errorf("data cells contain <w:bottom w:val=\"nil\"/> which breaks cross-page bottom border closure:\n%s", got)
	}
	// 用例表长文本单元格应保护为 left 左对齐，而表头保持 center 居中
	if !strings.Contains(got, `<w:jc w:val="left"/>`) {
		t.Errorf("long-text use-case cell alignment was not protected as left:\n%s", got)
	}
	// 表题与图片段均已绑定 keepNext
	if strings.Count(got, `<w:keepNext/>`) < 2 {
		t.Errorf("expected keepNext on both table caption and image paragraph:\n%s", got)
	}

	// 测试跨页物理续表拆分
	splitXML, splitOK := SplitCrossPageTableWithContinuedCaption(got, 1, 2, "续表3.1 用户登录模块详细测试用例说明", "center", "宋体", "Times New Roman", "21")
	if !splitOK || !strings.Contains(splitXML, "续表3.1 用户登录模块详细测试用例说明") {
		t.Errorf("SplitCrossPageTableWithContinuedCaption() = %v, want true with continued caption:\n%s", splitOK, splitXML)
	}
}

func TestApplyTableFormattingAppliesHeaderBoldFromProfile(t *testing.T) {
	tableXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl><w:tblGrid><w:gridCol w:w="2500"/><w:gridCol w:w="2500"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>列一</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>列二</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>数据1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>数据2</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`

	profileBoldHeader := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_header": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: true, BoldSet: true},
			"table_body":   {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: false, BoldSet: true},
		},
	}
	gotBold, _ := ApplyTableFormattingToDocumentXML(tableXML, profileBoldHeader)
	rowsBold := tblRowPattern.FindAllString(gotBold, -1)
	if len(rowsBold) != 2 || !strings.Contains(rowsBold[0], `<w:b/>`) || strings.Contains(rowsBold[1], `<w:b/>`) {
		t.Fatalf("expected bold header row and non-bold data row, got row0=%s\nrow1=%s", rowsBold[0], rowsBold[1])
	}

	profilePlainHeader := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_header": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: false, BoldSet: true},
			"table_body":   {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: false, BoldSet: true},
		},
	}
	gotPlain, _ := ApplyTableFormattingToDocumentXML(tableXML, profilePlainHeader)
	rowsPlain := tblRowPattern.FindAllString(gotPlain, -1)
	if len(rowsPlain) != 2 || strings.Contains(rowsPlain[0], `<w:b/>`) || strings.Contains(rowsPlain[1], `<w:b/>`) {
		t.Fatalf("expected non-bold header & data rows when table_header Bold=false, got row0=%s\nrow1=%s", rowsPlain[0], rowsPlain[1])
	}
}

func TestApplyTableFormattingRespectsTemplateLineSpacingAndIdempotence(t *testing.T) {
	dataTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>项目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>说明</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>A1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>测试值</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`
	path := writeCQRWSTDocx(t, dataTbl)

	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "21",
				Alignment:      "center",
				Line:           "400",
				LineRule:       "exact",
			},
			"table_header": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "21",
				Alignment:      "center",
				Bold:           true,
				BoldSet:        true,
			},
		},
	}

	changes, err := ApplyTableFormatting(context.Background(), path, profile)
	if err != nil || changes == 0 {
		t.Fatalf("ApplyTableFormatting = %d, %v, want >0/nil", changes, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, `w:line="400"`) || !strings.Contains(got, `w:lineRule="exact"`) {
		t.Fatalf("expected template line=400 and lineRule=exact in table cells, got:\n%s", got)
	}
	if strings.Contains(got, `w:line="240"`) {
		t.Fatalf("hardcoded line=240 should not override template line=400, got:\n%s", got)
	}
	again, err := ApplyTableFormatting(context.Background(), path, profile)
	if err != nil || again != 0 {
		t.Fatalf("second ApplyTableFormatting = %d, %v, want 0/nil", again, err)
	}
}

func TestBindCaptionAndFigureKeepNextAcrossBlankGapsEnglishAndAboveCaption(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		// 情况 1：图片与中文图题之间隔了 1 个纯空段
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="100" cy="100"/></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p/>` +
		`<w:p><w:r><w:t>图2.1Node.js运行流程</w:t></w:r></w:p>` +
		// 情况 2：英文图题 Figure 1:
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="100" cy="100"/></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>Figure 1: Three-phase MMC topology</w:t></w:r></w:p>` +
		// 情况 3：上方图题紧接图片
		`<w:p><w:r><w:t>图4.4 用户表</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="100" cy="100"/></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>后续正文段落。</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := ApplyTableFormattingToDocumentXML(doc, &templateprofile.Profile{})
	if changed != 4 {
		t.Fatalf("expected 4 keepNext bindings (image + gap + english image + above caption), got changed=%d\n%s", changed, got)
	}
	if !strings.Contains(got, `<w:pPr><w:keepNext/></w:pPr><w:r><w:t>图4.4 用户表</w:t>`) {
		t.Fatalf("above figure caption missing keepNext:\n%s", got)
	}
	if strings.Contains(got, `<w:keepNext/></w:pPr><w:r><w:t>图2.1Node.js`) {
		t.Fatalf("below figure caption should not have keepNext injected onto caption itself:\n%s", got)
	}
}

func TestBindCaptionAndFigureKeepNextSupportsSubfigureChain(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="100" cy="100"/></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>(a) 子模块1</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="100" cy="100"/></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>主站退出运行</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>图3-11 主站整流时的电压裕度控制</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := ApplyTableFormattingToDocumentXML(doc, &templateprofile.Profile{})
	if changed != 4 {
		t.Fatalf("expected 4 keepNext injections across subfigure chain (img1 + labelA + img2 + shortLabel), got changed=%d\n%s", changed, got)
	}
	if strings.Contains(got, `<w:keepNext/></w:pPr><w:r><w:t>图3-11`) {
		t.Fatalf("final group figure caption must not receive keepNext:\n%s", got)
	}
}
