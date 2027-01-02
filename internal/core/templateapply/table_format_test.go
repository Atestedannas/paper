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

func TestApplyTableFormattingCompositeMultiRowHeaderThreeLineAndIdempotence(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="3000"/><w:gridCol w:w="3000"/></w:tblGrid>` +
		// Row 0: col0 纵向合并 restart, col1-2 横向分组 gridSpan=2
		`<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>指标</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>实验结果</w:t></w:r></w:p></w:tc></w:tr>` +
		// Row 1: col0 续接纵向合并, col1/col2 为子列名
		`<w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc>` +
		`<w:tc><w:p><w:r><w:t>准确率</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>召回率</w:t></w:r></w:p></w:tc></w:tr>` +
		// Row 2: 数据行
		`<w:tr><w:tc><w:p><w:r><w:t>方案A</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>0.95</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>0.92</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`

	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			TableStyle:                "three-line",
			TableTopBorderEighthPt:    12,
			TableHeaderBorderEighthPt: 8,
			TableBottomBorderEighthPt: 12,
		},
		Styles: map[string]templateprofile.StyleRule{
			"table_header": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: true, BoldSet: true},
			"table_body":   {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Bold: false, BoldSet: true},
		},
	}

	got, changed := ApplyTableFormattingToDocumentXML(doc, profile)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	rows := tblRowPattern.FindAllString(got, -1)
	if len(rows) != 3 {
		t.Fatalf("rows len = %d, want 3", len(rows))
	}
	// row0 与 row1 都应有 <w:tblHeader/> 实现多行表头跨页重复
	if !strings.Contains(rows[0], "<w:tblHeader/>") || !strings.Contains(rows[1], "<w:tblHeader/>") {
		t.Fatalf("expected both header rows to have tblHeader:\nrow0=%s\nrow1=%s", rows[0], rows[1])
	}
	if strings.Contains(rows[2], "<w:tblHeader/>") {
		t.Fatalf("data row must not have tblHeader: %s", rows[2])
	}
	row0Cells := tblCellPattern.FindAllString(rows[0], -1)
	if len(row0Cells) != 2 {
		t.Fatalf("row0Cells len = %d, want 2", len(row0Cells))
	}
	// row0 纵跨格：应有顶粗线(12)，绝不能有拦腰底线
	if !strings.Contains(row0Cells[0], `w:sz="12"`) || strings.Contains(row0Cells[0], `<w:bottom `) {
		t.Errorf("row0 vMerge cell border mismatch: %s", row0Cells[0])
	}
	// row0 分组父格：应有顶粗线(12)与细分组底线(4)
	if !strings.Contains(row0Cells[1], `w:sz="12"`) || !strings.Contains(row0Cells[1], `<w:bottom w:val="single" w:sz="4"`) {
		t.Errorf("row0 grouped span cell border mismatch: %s", row0Cells[1])
	}
	// row1 末表头行：不应再画顶线，应画栏目中线(8)，并继承表头加粗样式
	if strings.Contains(rows[1], `<w:top `) || !strings.Contains(rows[1], `<w:bottom w:val="single" w:sz="8"`) || !strings.Contains(rows[1], `<w:b/>`) {
		t.Errorf("row1 composite header formatting mismatch: %s", rows[1])
	}
	// row2 数据行：不应加粗、不应误判为用例表而改成 left
	if strings.Contains(rows[2], `<w:b/>`) || strings.Contains(rows[2], `w:jc w:val="left"`) {
		t.Errorf("row2 data row formatting mismatch: %s", rows[2])
	}
	if _, again := ApplyTableFormattingToDocumentXML(got, profile); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestDetectTableHeaderRowCountBoundary(t *testing.T) {
	restart := `<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>H1</w:t></w:r></w:p></w:tc></w:tr>`
	cont := `<w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p><w:r><w:t>H</w:t></w:r></w:p></w:tc></w:tr>`
	data := `<w:tr><w:tc><w:p><w:r><w:t>D</w:t></w:r></w:p></w:tc></w:tr>`

	// 5 行表含 4 行 vMerge 表头 + 1 行数据行 -> 必须识别为 4 行
	if got := detectTableHeaderRowCount([]string{restart, cont, cont, cont, data}); got != 4 {
		t.Fatalf("5-row table with 4 vMerge header rows: got %d, want 4", got)
	}
	// 4 行全 vMerge 无数据行 -> 安全兜底返回 1
	if got := detectTableHeaderRowCount([]string{restart, cont, cont, cont}); got != 1 {
		t.Fatalf("4-row all-header table: got %d, want 1", got)
	}
	// 3 行表含 2 行表头 + 1 行数据行 -> 识别为 2 行
	if got := detectTableHeaderRowCount([]string{restart, cont, data}); got != 2 {
		t.Fatalf("3-row table with 2 vMerge header rows: got %d, want 2", got)
	}
}

func TestApplyTableFormattingDoesNotMisclassifyBodyDataTableAsCover(t *testing.T) {
	coverTbl := `<w:tbl><w:tblPr><w:tblW w:w="9000" w:type="dxa"/></w:tblPr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>计算机学院</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>张三</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2022001</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`
	bodyHeading := `<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>`
	// 正文表 1：调研对象表（含“姓名/专业/学号”）
	bodyTblCN := `<w:tbl><w:tblPr><w:tblW w:w="12000" w:type="dxa"/><w:tblBorders><w:left w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>专业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>李四</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>软件工程</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2022002</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`
	// 正文表 2：英文文献表（含“Author/Title/Year”）
	bodyTblEN := `<w:tbl><w:tblPr><w:tblW w:w="12000" w:type="dxa"/><w:tblBorders><w:left w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="5000"/><w:gridCol w:w="3000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>Author</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Title</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Year</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>Smith</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Survey</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2025</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`

	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		coverTbl + bodyHeading + bodyTblCN + bodyTblEN + `</w:body></w:document>`

	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1800",
			MarginRightTwips: "1800", // printable = 8306
		},
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "21",
				Alignment:      "center",
			},
		},
	}

	got, changed := ApplyTableFormattingToDocumentXML(doc, profile)
	if changed < 2 {
		t.Fatalf("expected both body tables formatted, changed=%d\n%s", changed, got)
	}
	tbls := tblElementPattern.FindAllString(got, -1)
	if len(tbls) != 3 {
		t.Fatalf("expected 3 tables, got %d", len(tbls))
	}
	// 封面表保持原样不被改动
	if !strings.Contains(tbls[0], `<w:tblW w:w="9000" w:type="dxa"/>`) || strings.Contains(tbls[0], `<w:tblHeader/>`) {
		t.Errorf("cover table should stay protected: %s", tbls[0])
	}
	// 正文中文表与英文表均已格式化为三线表并缩放版心宽度
	for idx, label := range []string{"body CN table", "body EN table"} {
		tbl := tbls[idx+1]
		if !strings.Contains(tbl, `<w:tblW w:w="8306" w:type="dxa"/>`) || !strings.Contains(tbl, `<w:left w:val="nil"/>`) || !strings.Contains(tbl, `<w:tblHeader/>`) {
			t.Errorf("%s was mistakenly skipped as cover table: %s", label, tbl)
		}
	}
}

func TestBindCaptionAndFigureKeepNextRespectsDeclaredTemplateCaptionOnly(t *testing.T) {
	tbl := `<w:tbl><w:tblPr><w:tblW w:w="6000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="6000"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>数据</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	capPara := `<w:p><w:pPr><w:spacing w:beforeLines="50" w:afterLines="50"/></w:pPr><w:r><w:t>表1.1 实验参数</w:t></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		capPara + tbl + `</w:body></w:document>`

	t.Run("declared font and alignment only preserves original spacing", func(t *testing.T) {
		profile := &templateprofile.Profile{
			Styles: map[string]templateprofile.StyleRule{
				"table_caption": {
					FontEastAsia: "黑体",
					Alignment:    "center",
				},
			},
		}
		got, changed := bindCaptionAndFigureKeepNext(doc, profile)
		if changed == 0 {
			t.Fatalf("expected keepNext and declared style applied")
		}
		p := paragraphContaining(got, "表1.1 实验参数")
		for _, want := range []string{`<w:keepNext/>`, `w:eastAsia="黑体"`, `w:jc w:val="center"`, `w:beforeLines="50"`, `w:afterLines="50"`} {
			if !strings.Contains(p, want) {
				t.Errorf("caption missing %s: %s", want, p)
			}
		}
		if strings.Contains(p, `w:beforeLines="100"`) || strings.Contains(p, `w:sz w:val="21"`) {
			t.Errorf("undeclared hardcoded defaults should not overwrite caption: %s", p)
		}
	})

	t.Run("missing table_caption rule only injects keepNext", func(t *testing.T) {
		got, changed := bindCaptionAndFigureKeepNext(doc, &templateprofile.Profile{})
		if changed == 0 {
			t.Fatalf("expected keepNext injected")
		}
		p := paragraphContaining(got, "表1.1 实验参数")
		if !strings.Contains(p, `<w:keepNext/>`) || !strings.Contains(p, `w:beforeLines="50"`) || !strings.Contains(p, `w:afterLines="50"`) {
			t.Errorf("caption should preserve original spacing and get keepNext: %s", p)
		}
		if strings.Contains(p, `宋体`) || strings.Contains(p, `w:sz w:val="21"`) || strings.Contains(p, `w:beforeLines="100"`) {
			t.Errorf("missing table_caption rule must not inject hardcoded font/size/spacing: %s", p)
		}
	})
}

func TestApplyTableFormattingFormatsDataTableWithInlineOMathAndProtectsFormulaLayoutTable(t *testing.T) {
	// 1x2 纯公式无边框布局表：必须继续保护
	formulaLayoutTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="6500"/><w:gridCol w:w="1500"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><m:oMath><m:r><m:t>E=mc^2</m:t></m:r></m:oMath></w:p></w:tc><w:tc><w:p><w:r><w:t>(2-1)</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`

	// 多行普通数据表（单元格夹杂行内公式 α）：必须正常刷三线表且保护 OMML 原文
	omathDataTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblBorders><w:left w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>参数符号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>物理含义与说明</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><m:oMath><m:r><m:t>α</m:t></m:r></m:oMath></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>正则化学习率衰减系数</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`

	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body>` +
		formulaLayoutTbl + omathDataTbl + `</w:body></w:document>`

	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			TableStyle:                 "three-line",
			TableCellMarginSet:         true,
			TableCellMarginTopTwips:    60,
			TableCellMarginBottomTwips: 60,
			TableCellMarginLeftTwips:   100,
			TableCellMarginRightTwips:  100,
		},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center"},
		},
	}

	got, changed := ApplyTableFormattingToDocumentXML(doc, profile)
	if changed != 1 {
		t.Fatalf("expected only data table formatted, changed=%d", changed)
	}
	tbls := tblElementPattern.FindAllString(got, -1)
	if len(tbls) != 2 {
		t.Fatalf("expected 2 tables, got %d", len(tbls))
	}
	// 公式布局表未加 tblHeader/三线表边框
	if strings.Contains(tbls[0], `<w:tblHeader/>`) || strings.Contains(tbls[0], `<w:left w:val="nil"/>`) {
		t.Errorf("pure formula layout table should remain protected: %s", tbls[0])
	}
	// 数据表已刷三线表、应用模板 tblCellMar、保留 <m:oMath>
	for _, want := range []string{`<w:tblHeader/>`, `<w:left w:val="nil"/>`, `<w:top w:w="60" w:type="dxa"/>`, `<w:start w:w="100" w:type="dxa"/>`, `<m:oMath><m:r><m:t>α</m:t></m:r></m:oMath>`} {
		if !strings.Contains(tbls[1], want) {
			t.Errorf("data table with inline oMath missing %s: %s", want, tbls[1])
		}
	}
}

func TestApplyTableFormattingRebalancesImbalancedColumnsAndLinksTableNote(t *testing.T) {
	// 第一列仅“序号/1”却占了 5000 twips，第二列是长文本描述却只占 1500 twips（明显失衡）
	tbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="6000"/><w:gridCol w:w="2000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>序号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>实验场景与核心性能指标详细描述说明</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>高并发场景下系统端到端响应延迟明显下降</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>`
	note := `<w:p><w:pPr><w:ind w:firstLine="480"/></w:pPr><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>注：表中数据为十次实验平均值。</w:t></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tbl + note + `</w:body></w:document>`

	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{PageWidthTwips: "11906", MarginLeftTwips: "1800", MarginRightTwips: "1800"},
		RulePack:  templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center"},
		},
	}

	got, changed := ApplyTableFormattingToDocumentXML(doc, profile)
	if changed < 2 {
		t.Fatalf("expected table and note updated, changed=%d", changed)
	}
	widths := parseGridWidths(got)
	if len(widths) != 2 || widths[1] <= widths[0] {
		t.Fatalf("expected content-aware column rebalance to widen column 2 > column 1, got %v", widths)
	}
	// 表注紧贴表格（不加 beforeLines=100）、左对齐、字号与表体一致（21）、清零首行缩进
	noteP := paragraphContaining(got, "注：表中数据为十次实验平均值。")
	for _, want := range []string{`<w:jc w:val="left"/>`, `<w:sz w:val="21"/>`, `w:firstLineChars="0"`} {
		if !strings.Contains(noteP, want) {
			t.Errorf("table note missing %s: %s", want, noteP)
		}
	}
	if strings.Contains(noteP, `w:beforeLines="100"`) {
		t.Errorf("table note should stay close to table bottom without beforeLines=100: %s", noteP)
	}
	// 表格最后一行应补齐 keepNext 防表注孤立到下一页
	rows := tblRowPattern.FindAllString(got, -1)
	if len(rows) != 2 || !strings.Contains(rows[1], `<w:keepNext/>`) {
		t.Errorf("last table row should have keepNext to bind table note: %v", rows)
	}
}

func TestBindCaptionAndFigureKeepNextSupportsContinuedTableCaption(t *testing.T) {
	tbl := `<w:tbl><w:tblPr><w:tblW w:w="6000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="6000"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>数据</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	contCap := `<w:p><w:r><w:t>续表3-1 社区2型糖尿病患者基本特征分布（n=190）</w:t></w:r></w:p>`
	enCap := `<w:p><w:r><w:t>Continued Table 3-1 Summary of baseline characteristics across all participating community cohorts</w:t></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		contCap + tbl + enCap + tbl + `</w:body></w:document>`

	got, changed := bindCaptionAndFigureKeepNext(doc, &templateprofile.Profile{})
	if changed < 2 {
		t.Fatalf("expected both continued Chinese and English table captions bound with keepNext, changed=%d", changed)
	}
	for _, title := range []string{"续表3-1 社区2型糖尿病患者基本特征分布（n=190）", "Continued Table 3-1 Summary of baseline characteristics"} {
		p := paragraphContaining(got, title)
		if !strings.Contains(p, `<w:keepNext/>`) {
			t.Errorf("caption %q missing <w:keepNext/>: %s", title, p)
		}
	}
}

func TestIsCodeBoxTableProtectsMultiRowSingleColumnHTMLSnippet(t *testing.T) {
	htmlCodeTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:left w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="single" w:sz="4"/></w:tblBorders></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="8000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>&lt;input type="text" class="form-control" id="pd"&gt;</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>&lt;/div&gt;</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	if !isCodeBoxTable(htmlCodeTbl) {
		t.Fatalf("expected multi-row single-column HTML snippet table to be recognized as code box")
	}
	mergedMultiColTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="2600"/><w:gridCol w:w="2600"/><w:gridCol w:w="2800"/></w:tblGrid>` +
		`<w:tr><w:tc><w:tcPr><w:gridSpan w:val="3"/></w:tcPr><w:p><w:r><w:t>function overview</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>C</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	if isCodeBoxTable(mergedMultiColTbl) {
		t.Fatalf("merged-header 3-column data table must NOT be treated as code box")
	}
}

func TestThreeLineTableVisualPolishRemovesShadingWidensNarrowTableAndSetsSnapToGridOff(t *testing.T) {
	narrowTbl := `<w:tbl><w:tblPr><w:tblStyle w:val="ad"/><w:tblLook w:val="04A0" w:firstRow="1"/><w:shd w:fill="F2F2F2"/><w:tblW w:w="6000" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="1500"/><w:gridCol w:w="1500"/><w:gridCol w:w="1500"/><w:gridCol w:w="1500"/></w:tblGrid>` +
		`<w:tr><w:tc><w:tcPr><w:shd w:fill="F2F2F2"/></w:tcPr><w:p><w:r><w:rPr><w:color w:val="0563C1"/><w:spacing w:val="-4"/><w:highlight w:val="yellow"/></w:rPr><w:t>列1</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>列2</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>列3</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>列4</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:tcPr><w:shd w:fill="EFEFEF"/></w:tcPr><w:p><w:r><w:t>a</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>b</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>c</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>d</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{PageWidthTwips: "11906", MarginLeftTwips: "1800", MarginRightTwips: "1800"},
		RulePack:  templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {FontEastAsia: "宋体", FontSizeHalfPt: "21", Alignment: "center"},
		},
	}
	got, changed := ApplyTableFormattingToDocumentXML(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+narrowTbl+`</w:body></w:document>`, profile)
	if changed == 0 {
		t.Fatal("expected table formatted")
	}
	for _, removed := range []string{`w:tblStyle`, `w:tblLook`, `F2F2F2`, `EFEFEF`, `0563C1`, `w:spacing w:val="-4"`, `w:highlight w:val="yellow"`} {
		if strings.Contains(got, removed) {
			t.Errorf("expected three-line table artifact %q removed: %s", removed, got)
		}
	}
	for _, want := range []string{`<w:tblW w:w="8306" w:type="dxa"/>`, `<w:snapToGrid w:val="0"/>`, `<w:color w:val="000000"/>`} {
		if !strings.Contains(got, want) {
			t.Errorf("expected three-line table polish %q present: %s", want, got)
		}
	}
	// 幂等性校验
	got2, changed2 := ApplyTableFormattingToDocumentXML(got, profile)
	if changed2 != 0 || got2 != got {
		t.Errorf("expected idempotent 0 changes on second pass, got changed=%d", changed2)
	}
}

func TestLongTableHeaderRowAlwaysHasKeepNext(t *testing.T) {
	var rows strings.Builder
	rows.WriteString(`<w:tr><w:tc><w:p><w:r><w:t>列A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>列B</w:t></w:r></w:p></w:tc></w:tr>`)
	for i := 1; i <= 19; i++ {
		rows.WriteString(`<w:tr><w:tc><w:p><w:r><w:t>数据</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>值</w:t></w:r></w:p></w:tc></w:tr>`)
	}
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		rows.String() + `</w:tbl></w:body></w:document>`
	got, changed := ApplyTableFormattingToDocumentXML(doc, &templateprofile.Profile{})
	if changed == 0 {
		t.Fatal("expected long table formatted")
	}
	gotRows := tblRowPattern.FindAllString(got, -1)
	if len(gotRows) != 20 {
		t.Fatalf("got %d rows, want 20", len(gotRows))
	}
	if !strings.Contains(gotRows[0], `<w:keepNext/>`) {
		t.Errorf("header row must have <w:keepNext/> to avoid orphan header: %s", gotRows[0])
	}
	if strings.Contains(gotRows[5], `<w:keepNext/>`) {
		t.Errorf("body data row in 20-row table must not force keepNext: %s", gotRows[5])
	}
}

func TestBilingualTableCaptionChainHasKeepNext(t *testing.T) {
	cnCap := `<w:p><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>表 2.1 MMC 子模块的 3 种工作状态</w:t></w:r></w:p>`
	enCap := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="20"/></w:rPr><w:t>Table 2-1 Three working states of MMC submodules</w:t></w:r></w:p>`
	tbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>状态</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>说明</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>投入</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>正常</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + cnCap + enCap + tbl + `</w:body></w:document>`
	prof := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"table_caption": {FontEastAsia: "宋体", FontSizeHalfPt: "21", Alignment: "center"},
		},
	}
	got, changed := bindCaptionAndFigureKeepNext(doc, prof)
	if changed < 2 {
		t.Fatalf("expected bilingual table captions linked with keepNext, changed=%d", changed)
	}
	pCN := paragraphContaining(got, "表 2.1 MMC 子模块的 3 种工作状态")
	pEN := paragraphContaining(got, "Table 2-1 Three working states of MMC submodules")
	if !strings.Contains(pCN, `<w:keepNext/>`) {
		t.Errorf("CN caption missing keepNext: %s", pCN)
	}
	if !strings.Contains(pEN, `<w:keepNext/>`) {
		t.Errorf("EN caption missing keepNext: %s", pEN)
	}
	if !strings.Contains(pEN, `Times New Roman`) || !strings.Contains(pEN, `<w:sz w:val="20"/>`) {
		t.Errorf("EN caption typography must stay untouched: %s", pEN)
	}
	if _, again := bindCaptionAndFigureKeepNext(got, prof); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestBilingualCaptionAboveImageTableAndOverridesKeepNextFalse(t *testing.T) {
	cnCap1 := `<w:p><w:pPr><w:keepNext w:val="0"/></w:pPr><w:r><w:t>表 2.1 MMC 子模块的 3 种工作状态</w:t></w:r></w:p>`
	enCap1 := `<w:p><w:r><w:t>Table 2-1 Three working states of MMC submodules</w:t></w:r></w:p>`
	imgTbl := `<w:p><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>`
	cnCap2 := `<w:p><w:r><w:t>表 2.2 MMC 子模块的 6 个工作模式</w:t></w:r></w:p>`
	realTbl := `<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>状态</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>模式</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + cnCap1 + enCap1 + imgTbl + cnCap2 + realTbl + `</w:body></w:document>`
	got, changed := bindCaptionAndFigureKeepNext(doc, &templateprofile.Profile{})
	if changed < 3 {
		t.Fatalf("expected cnCap1/enCap1/cnCap2 bound with keepNext, changed=%d", changed)
	}
	for _, title := range []string{"表 2.1 MMC 子模块的 3 种工作状态", "Table 2-1 Three working states of MMC submodules", "表 2.2 MMC 子模块的 6 个工作模式"} {
		p := paragraphContaining(got, title)
		if !strings.Contains(p, `<w:keepNext/>`) || strings.Contains(p, `w:val="0"`) {
			t.Errorf("caption %q missing enabled keepNext: %s", title, p)
		}
	}
	pImg := paragraphContaining(got, "<w:drawing>")
	if strings.Contains(pImg, `<w:keepNext/>`) {
		t.Errorf("image table paragraph must not be forced keepNext onto next caption: %s", pImg)
	}
}

func TestBilingualCaptionAboveVisioObjectTableAndSkipsMathType(t *testing.T) {
	cnCap := `<w:p><w:r><w:t>表 2.1 MMC 子模块的 3 种工作状态</w:t></w:r></w:p>`
	enCap := `<w:p><w:r><w:t>Table 2-1 Three working states of MMC submodules</w:t></w:r></w:p>`
	visioObj := `<w:p><w:r><w:object><v:shape><v:imagedata r:id="rId34"/></v:shape><o:OLEObject Type="Embed" ProgID="Visio.Drawing.15"/></w:object></w:r></w:p>`
	mathCap := `<w:p><w:r><w:t>表 2.2 公式对象测试</w:t></w:r></w:p>`
	mathObj := `<w:p><w:r><w:object><v:shape><v:imagedata r:id="rId35"/></v:shape><o:OLEObject Type="Embed" ProgID="Equation.DSMT4"/></w:object></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
		cnCap + enCap + visioObj + mathCap + mathObj + `</w:body></w:document>`

	got, changed := bindCaptionAndFigureKeepNext(doc, &templateprofile.Profile{})
	if changed != 2 {
		t.Fatalf("expected exactly 2 captions (cnCap+enCap) bound to Visio object, got changed=%d", changed)
	}
	for _, title := range []string{"表 2.1 MMC 子模块的 3 种工作状态", "Table 2-1 Three working states of MMC submodules"} {
		p := paragraphContaining(got, title)
		if !strings.Contains(p, `<w:keepNext/>`) {
			t.Errorf("caption %q missing keepNext: %s", title, p)
		}
	}
	pVisio := paragraphContaining(got, "Visio.Drawing.15")
	if strings.Contains(pVisio, `<w:keepNext/>`) {
		t.Errorf("Visio object paragraph itself must not get keepNext: %s", pVisio)
	}
	pMathCap := paragraphContaining(got, "表 2.2 公式对象测试")
	if strings.Contains(pMathCap, `<w:keepNext/>`) {
		t.Errorf("caption above MathType Equation object must not be treated as image table: %s", pMathCap)
	}
	if _, again := bindCaptionAndFigureKeepNext(got, &templateprofile.Profile{}); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second run, got %d", again)
	}
}

func TestEnsureDocXMLStandardNamespacesAddsOAndW10(t *testing.T) {
	raw := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml">` +
		`<w:body><w:p><w:r><w:pict><v:shapetype id="_x0000_t75" o:spt="75" o:preferrelative="t"/></w:pict></w:r></w:p></w:body></w:document>`
	fixed := ensureDocXMLStandardNamespaces(raw)
	if !strings.Contains(fixed, `xmlns:o="urn:schemas-microsoft-com:office:office"`) {
		t.Errorf("missing xmlns:o in %s", fixed)
	}
	if !strings.Contains(fixed, `xmlns:w10="urn:schemas-microsoft-com:office:word"`) {
		t.Errorf("missing xmlns:w10 in %s", fixed)
	}
	if !strings.Contains(fixed, `o:spt="75"`) {
		t.Errorf("o:spt attribute lost in %s", fixed)
	}
	// 第二次调用应幂等
	if again := ensureDocXMLStandardNamespaces(fixed); again != fixed {
		t.Errorf("expected idempotent namespace injection")
	}
}

func TestShortSubitemAboveFigureGetsKeepNext(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:keepNext/></w:pPr><w:r><w:t>4.1.4 会员发布消息</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>① 实现界面</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>这是一段紧接在图片上方的常规长正文描述内容，包含完整句号结束。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := bindCaptionAndFigureKeepNext(doc, &templateprofile.Profile{})
	if changed != 1 {
		t.Fatalf("expected exactly 1 keepNext added to ① 实现界面, got changed=%d", changed)
	}
	pSub := paragraphContaining(got, "① 实现界面")
	if !strings.Contains(pSub, `<w:keepNext/>`) {
		t.Errorf("expected keepNext on short subitem guide paragraph: %s", pSub)
	}
	pProse := paragraphContaining(got, "这是一段紧接在图片上方的常规长正文描述内容")
	if strings.Contains(pProse, `<w:keepNext/>`) {
		t.Errorf("ordinary prose paragraph above figure must not get keepNext: %s", pProse)
	}
	if _, again := bindCaptionAndFigureKeepNext(got, &templateprofile.Profile{}); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestFitCodeBoxTableForcesLeftAlignmentPreservingIndentAndBorders(t *testing.T) {
	input := `<w:tbl>` +
		`<w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblBorders>` +
		`<w:top w:val="dotted" w:sz="4" w:space="0" w:color="000000"/>` +
		`<w:left w:val="dotted" w:sz="4" w:space="0" w:color="000000"/>` +
		`<w:bottom w:val="dotted" w:sz="4" w:space="0" w:color="000000"/>` +
		`<w:right w:val="dotted" w:sz="4" w:space="0" w:color="000000"/>` +
		`</w:tblBorders></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="8000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:tcPr><w:tcW w:w="8000" w:type="dxa"/></w:tcPr>` +
		`<w:p><w:pPr><w:ind w:left="981"/><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr></w:pPr><w:r><w:t>&lt;input type="text" name="author" required lay-</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="both"/><w:ind w:left="480"/></w:pPr><w:r><w:t>&lt;div class="layui-form-item"&gt;</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>代码片段标题</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>&lt;/div&gt;</w:t></w:r></w:p>` +
		`</w:tc></w:tr></w:tbl>`

	if !isCodeBoxTable(input) {
		t.Fatal("expected sample table to be recognized as code box")
	}
	got := fitCodeBoxTableWidthOnly(input, 9000)

	pInput := paragraphContaining(got, `name="author"`)
	if !strings.Contains(pInput, `<w:jc w:val="left"/>`) {
		t.Errorf("expected left alignment on paragraph without jc: %s", pInput)
	}
	if !strings.Contains(pInput, `<w:ind w:left="981"/>`) {
		t.Errorf("expected original left indent 981 preserved: %s", pInput)
	}
	if strings.Index(pInput, `<w:jc w:val="left"/>`) > strings.Index(pInput, `<w:rPr>`) {
		t.Errorf("expected w:jc inserted before w:rPr: %s", pInput)
	}

	pDiv := paragraphContaining(got, `layui-form-item`)
	if !strings.Contains(pDiv, `<w:jc w:val="left"/>`) || strings.Contains(pDiv, `w:val="both"`) {
		t.Errorf("expected both alignment rewritten to left: %s", pDiv)
	}
	if !strings.Contains(pDiv, `<w:ind w:left="480"/>`) {
		t.Errorf("expected original left indent 480 preserved: %s", pDiv)
	}

	pTitle := paragraphContaining(got, `代码片段标题`)
	if !strings.Contains(pTitle, `<w:jc w:val="center"/>`) {
		t.Errorf("expected explicit center alignment preserved: %s", pTitle)
	}

	pClose := paragraphContaining(got, `&lt;/div&gt;`)
	if !strings.Contains(pClose, `<w:pPr><w:jc w:val="left"/></w:pPr>`) {
		t.Errorf("expected pPr with left jc inserted on bare paragraph: %s", pClose)
	}

	if !strings.Contains(got, `w:val="dotted"`) {
		t.Errorf("expected dotted borders preserved: %s", got)
	}
	if !strings.Contains(got, `&lt;input type="text" name="author" required lay-`) {
		t.Errorf("expected source text bytes untouched: %s", got)
	}

	if again := fitCodeBoxTableWidthOnly(got, 9000); again != got {
		t.Errorf("expected idempotent fitCodeBoxTableWidthOnly")
	}
}

func TestBindCaptionAndFigureKeepNextBindsAcrossContinuousSectionFigureCaption(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>(d)</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="center"/><w:sectPr><w:type w:val="continuous"/></w:sectPr></w:pPr><w:r><w:t>Figure 10: CIGRE modelling approaches: (a) physics-based model for IGBT</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		`<w:p><w:pPr><w:jc w:val="center"/><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>Figure 11: Should not bind across nextPage sectPr</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := bindCaptionAndFigureKeepNext(docXML, &templateprofile.Profile{})
	if changed != 2 {
		t.Fatalf("changed = %d, want 2 (image + (d) before continuous sectPr Figure 10); got=%s", changed, got)
	}
	pSub := paragraphContaining(got, "(d)")
	if !strings.Contains(pSub, `<w:keepNext/>`) {
		t.Errorf("expected keepNext on subfigure label (d): %s", pSub)
	}
	pFig10 := paragraphContaining(got, "Figure 10:")
	if strings.Contains(pFig10, `<w:keepNext`) {
		t.Errorf("must not inject keepNext into sectPr caption paragraph itself: %s", pFig10)
	}
	if !strings.Contains(pFig10, `w:val="continuous"`) {
		t.Errorf("must preserve continuous sectPr on Figure 10: %s", pFig10)
	}
	pFig11 := paragraphContaining(got, "Figure 11:")
	if strings.Contains(pFig11, `<w:keepNext`) {
		t.Errorf("must not bind across nextPage sectPr: %s", pFig11)
	}
	if _, again := bindCaptionAndFigureKeepNext(got, &templateprofile.Profile{}); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestApplyTableFormattingClearsCellFirstLineIndentWhenTemplateLacksTableBodyStyle(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="4000"/><w:gridCol w:w="4000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:pPr><w:ind w:firstLine="480"/></w:pPr><w:r><w:t>频数</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:ind w:firstLine="480" w:hanging="240"/></w:pPr><w:r><w:t>103</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>无业及退休</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>125</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`

	got, _ := ApplyTableFormattingToDocumentXML(docXML, &templateprofile.Profile{})
	for _, want := range []string{`w:firstLine="0"`, `w:firstLineChars="0"`} {
		if strings.Count(got, want) < 4 {
			t.Errorf("expected %s on all 4 table cell paragraphs, got=%s", want, got)
		}
	}
	if strings.Contains(got, `w:firstLine="480"`) || strings.Contains(got, `w:hanging="240"`) {
		t.Fatalf("expected residual non-zero cell indent cleared: %s", got)
	}
}

func TestBindCaptionAndFigureKeepLinesForSameParagraphObjectAndCaption(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml"><w:body>` +
		`<w:p><w:r><w:object><v:shape><v:imagedata/></v:shape></w:object></w:r><w:r><w:br/><w:t>图3-19 直流电压下垂控制原理图</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Figure 3-19 Control schematic of DC voltage droop</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>下一节正文段落。</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := bindCaptionAndFigureKeepNext(docXML, &templateprofile.Profile{})
	if changed != 1 {
		t.Fatalf("changed = %d, want 1; got=%s", changed, got)
	}
	pFig := paragraphContaining(got, "图3-19 直流电压下垂控制原理图")
	if !strings.Contains(pFig, `<w:keepLines/>`) {
		t.Errorf("expected keepLines on same-paragraph object+caption: %s", pFig)
	}
	if !strings.Contains(pFig, `<w:keepNext/>`) {
		t.Errorf("expected keepNext chaining to English caption Figure 3-19: %s", pFig)
	}
	if _, again := bindCaptionAndFigureKeepNext(got, &templateprofile.Profile{}); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}

func TestApplyTableFormattingCleansDirtyColumnBoldAndLooseSpacingWithoutTableBodyRule(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>名称</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>选项</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>频数</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>百分比</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>性别</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>男</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr><w:r><w:t>88</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:jc w:val="both"/><w:rPr><w:b/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:bCs/></w:rPr><w:t>46.3</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`

	got, _ := ApplyTableFormattingToDocumentXML(docXML, &templateprofile.Profile{})
	if strings.Contains(got, `<w:b/>`) || strings.Contains(got, `<w:bCs/>`) {
		t.Fatalf("expected minority dirty bold on 46.3 stripped: %s", got)
	}
	if strings.Contains(got, `w:line="360"`) {
		t.Fatalf("expected loose 1.5x spacing compacted to single spacing: %s", got)
	}
	if strings.Contains(got, `w:jc w:val="both"`) {
		t.Fatalf("expected short table cell both alignment normalized: %s", got)
	}
	if !strings.Contains(paragraphContaining(got, "46.3"), `<w:jc w:val="center"/>`) {
		t.Errorf("expected numeric 46.3 centered: %s", paragraphContaining(got, "46.3"))
	}
}

func TestApplyTableFormattingRebalancesWideGridSpanTableAndClampsFontSizeWithoutTableBody(t *testing.T) {
	// 与 user.docx 表 4-1 同构：8 列、表头含 gridSpan=2、原总宽 10757、sz=24，在 A4 版心 8306 下无 table_body 规则
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="10757" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="1795"/><w:gridCol w:w="1398"/><w:gridCol w:w="847"/><w:gridCol w:w="1450"/><w:gridCol w:w="1450"/><w:gridCol w:w="1519"/><w:gridCol w:w="1231"/><w:gridCol w:w="1067"/></w:tblGrid>` +
		`<w:tr>` +
		`<w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>因素</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>n</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>认知差组(n=122)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>认知一般组(n=53)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>认知良好组(n=15)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>χ²/Z</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>P</w:t></w:r></w:p></w:tc>` +
		`</w:tr>` +
		`<w:tr>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>家庭月收入</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>&lt;3000元</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>73</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>57(46.72)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>21(39.62)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>10(66.67)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>86.137</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>&lt;0.001</w:t></w:r><w:r><w:rPr><w:sz w:val="16"/></w:rPr><w:t>*</w:t></w:r></w:p></w:tc>` +
		`</w:tr>` +
		`<w:tr>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>性别</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>男</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>121</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><m:oMath><m:r><m:t>α</m:t></m:r></m:oMath></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>32(60.38)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>5(33.33)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>3.461</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>0.177</w:t></w:r></w:p></w:tc>` +
		`</w:tr>` +
		`</w:tbl></w:body></w:document>`

	prof := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1800",
			MarginRightTwips: "1800",
		},
	}
	got, _ := ApplyTableFormattingToDocumentXML(docXML, prof)
	cols := parseGridWidths(got)
	if len(cols) != 8 {
		t.Fatalf("expected 8 gridCols, got %v", cols)
	}
	total := 0
	for _, w := range cols {
		total += w
	}
	if total != 8306 {
		t.Errorf("expected gridCol sum 8306, got %d (%v)", total, cols)
	}
	// 短数字列 n（col[2]）必须明显小于原 847（或 <= 650），为数据列留出空间
	if cols[2] >= 750 {
		t.Errorf("expected short numeric col[2] ('n') narrowed below 750, got %d (cols=%v)", cols[2], cols)
	}
	if !strings.Contains(got, `<w:start w:w="40" w:type="dxa"/>`) || !strings.Contains(got, `<w:end w:w="40" w:type="dxa"/>`) {
		t.Errorf("expected compact wide-table horizontal margins 40, got %s", got)
	}
	if strings.Contains(got, `<w:sz w:val="24"/>`) {
		t.Errorf("expected wide-table sz=24 clamped down to 18: %s", got)
	}
	if !strings.Contains(got, `<w:sz w:val="18"/>`) {
		t.Errorf("expected wide-table sz=18 applied: %s", got)
	}
	if !strings.Contains(got, `<w:sz w:val="16"/>`) {
		t.Errorf("expected smaller sz=16 preserved without upscaling: %s", got)
	}
	if !strings.Contains(got, `<m:oMath><m:r><m:t>α</m:t></m:r></m:oMath>`) {
		t.Errorf("expected oMath untouched: %s", got)
	}
	for _, txt := range []string{"家庭月收入", "57(46.72)", "21(39.62)", "10(66.67)", "&lt;0.001", "32(60.38)"} {
		if !strings.Contains(got, txt) {
			t.Errorf("missing preserved text %q", txt)
		}
	}
	got2, _ := ApplyTableFormattingToDocumentXML(got, prof)
	if got2 != got {
		t.Errorf("expected idempotent wide-table formatting")
	}
}

func TestApplyTableFormattingPhysicsFormulaXJAUAndRegular4ColUnchanged(t *testing.T) {
	// 1. XJAU 场景：hasCellStyle=true, sz=24，8 列宽表在版心 8958 下物理溢出 → 自动降档至 21，且各列满足不可拆最小宽
	doc8 := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="10757" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="1795"/><w:gridCol w:w="1398"/><w:gridCol w:w="847"/><w:gridCol w:w="1450"/><w:gridCol w:w="1450"/><w:gridCol w:w="1519"/><w:gridCol w:w="1231"/><w:gridCol w:w="1067"/></w:tblGrid>` +
		`<w:tr>` +
		`<w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>因素</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>n</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>认知差组(n=122)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>认知一般组(n=53)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>认知良好组(n=15)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>χ²/Z</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>P</w:t></w:r></w:p></w:tc>` +
		`</w:tr>` +
		`<w:tr>` +
		`<w:tc><w:p><w:r><w:t>特殊饮食习惯</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>&lt;3000元</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>127</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>57(46.72)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>21(39.62)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>15(100.00)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>11.133</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>&lt;0.001</w:t></w:r></w:p></w:tc>` +
		`</w:tr>` +
		`<w:tr>` +
		`<w:tc><w:p><w:r><w:t>性别</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>男</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>109</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>65(53.28)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>32(60.38)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>5(33.33)</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>3.379</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>0.185</w:t></w:r></w:p></w:tc>` +
		`</w:tr>` +
		`</w:tbl></w:body></w:document>`

	profXJAU := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1474",
			MarginRightTwips: "1474",
		},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Alignment: "center"},
		},
	}
	gotXJAU, _ := ApplyTableFormattingToDocumentXML(doc8, profXJAU)
	cols := parseGridWidths(gotXJAU)
	if len(cols) != 8 {
		t.Fatalf("expected 8 cols, got %v", cols)
	}
	sum := 0
	for _, w := range cols {
		sum += w
	}
	if sum != 8958 {
		t.Errorf("expected sum=8958, got %d (%v)", sum, cols)
	}
	if cols[2] < 480 || cols[6] < 780 || cols[7] < 780 {
		t.Errorf("expected atomic min widths honored for n/χ²Z/P cols, got %v", cols)
	}
	if strings.Contains(gotXJAU, `<w:sz w:val="24"/>`) {
		t.Errorf("expected XJAU overflowing 8-col sz=24 clamped down: %s", gotXJAU[:600])
	}
	if !strings.Contains(gotXJAU, `<w:sz w:val="21"/>`) && !strings.Contains(gotXJAU, `<w:sz w:val="18"/>`) {
		t.Errorf("expected XJAU wide table clamped to 21 or 18")
	}
	if again, _ := ApplyTableFormattingToDocumentXML(gotXJAU, profXJAU); again != gotXJAU {
		t.Errorf("expected idempotent XJAU wide table formatting")
	}

	// 2. 常规 4 列表（hasCellStyle=true, sz=24）：物理上放得下，绝不降档
	doc4 := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8958" w:type="dxa"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol w:w="2240"/><w:gridCol w:w="2240"/><w:gridCol w:w="2240"/><w:gridCol w:w="2238"/></w:tblGrid>` +
		`<w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>选项</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>频数</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>百分比</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>性别</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>男</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>88</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>46.3</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`
	got4, _ := ApplyTableFormattingToDocumentXML(doc4, profXJAU)
	if !strings.Contains(got4, `<w:sz w:val="24"/>`) {
		t.Errorf("regular 4-col table must keep sz=24: %s", got4)
	}
}

func TestMergeMainAndContinuationTablesStripsInnerBottomBorder(t *testing.T) {
	mainTbl := `<w:tbl><w:tblPr/><w:tr><w:tc><w:tcPr><w:tcBorders><w:top w:val="single" w:sz="12"/><w:bottom w:val="single" w:sz="8"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:tcPr><w:tcBorders><w:bottom w:val="single" w:sz="12"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>职业</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	subTbl := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:tcPr><w:tcBorders><w:top w:val="single" w:sz="8"/><w:bottom w:val="single" w:sz="12"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>体力劳动</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	merged := mergeMainAndContinuationTables(mainTbl, subTbl)
	rows := tblRowPattern.FindAllString(merged, -1)
	if len(rows) != 3 {
		t.Fatalf("expected 3 merged rows, got %d", len(rows))
	}
	if !strings.Contains(rows[0], `<w:top`) {
		t.Errorf("expected header row top border preserved: %s", rows[0])
	}
	if strings.Contains(rows[1], `<w:bottom`) {
		t.Errorf("expected old main table bottom border stripped from now-interior row: %s", rows[1])
	}
	if strings.Contains(rows[2], `<w:top`) {
		t.Errorf("expected continuation first data row top border stripped: %s", rows[2])
	}
	if !strings.Contains(rows[2], `<w:bottom`) {
		t.Errorf("expected final row bottom border preserved: %s", rows[2])
	}
}

func TestContainsProtectedNonTextMarkupProtectsVertAlignAndReferences(t *testing.T) {
	protected := []string{
		`<w:p><w:r><w:rPr><w:vertAlign w:val="subscript"/></w:rPr></w:r></w:p>`,
		`<w:p><w:r><w:footnoteReference w:id="1"/></w:r></w:p>`,
		`<w:p><w:r><w:endnoteReference w:id="2"/></w:r></w:p>`,
		`<w:p><w:r><w:commentReference w:id="3"/></w:r></w:p>`,
		`<w:p><w:hyperlink r:id="rId1"/></w:p>`,
	}
	for _, raw := range protected {
		if !containsProtectedNonTextMarkup(raw) {
			t.Errorf("expected protected markup detected: %s", raw)
		}
	}
	if containsProtectedNonTextMarkup(`<w:p><w:pPr/><w:r><w:t> </w:t></w:r></w:p>`) {
		t.Error("plain blank paragraph should not be treated as protected markup")
	}
}
