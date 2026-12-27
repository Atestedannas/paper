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
