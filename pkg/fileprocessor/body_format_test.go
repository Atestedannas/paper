package fileprocessor

import (
	"strings"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
)

func TestDefaultBodyTextSpec(t *testing.T) {
	spec := DefaultBodyTextSpec()

	if spec.FontEastAsia != "宋体" {
		t.Fatalf("FontEastAsia = %q, want %q", spec.FontEastAsia, "宋体")
	}
	if spec.FontAscii != "Times New Roman" {
		t.Fatalf("FontAscii = %q, want %q", spec.FontAscii, "Times New Roman")
	}
	if spec.FontSizePt != 12.0 {
		t.Fatalf("FontSizePt = %v, want 12.0", spec.FontSizePt)
	}
	if spec.LineSpacingPt != 20.0 {
		t.Fatalf("LineSpacingPt = %v, want 20.0", spec.LineSpacingPt)
	}
	if spec.FirstLineChars != 2.0 {
		t.Fatalf("FirstLineChars = %v, want 2.0", spec.FirstLineChars)
	}
	if spec.Alignment != "justify" {
		t.Fatalf("Alignment = %q, want %q", spec.Alignment, "justify")
	}
}

func TestFormatBodyParagraphAppliesFontAndSize(t *testing.T) {
	doc := document.New()
	para := doc.AddParagraph()
	run := para.AddRun()
	run.AddText("测试正文段落")

	spec := BodyTextSpec{
		FontEastAsia:   "宋体",
		FontAscii:      "Times New Roman",
		FontSizePt:     12.0,
		LineSpacingPt:  20.0,
		FirstLineChars: 2.0,
		Alignment:      "justify",
	}

	FormatBodyParagraph(para, spec)

	// 验证段落属性
	pPr := para.X().PPr
	if pPr == nil {
		t.Fatal("PPr should not be nil after formatting")
	}

	// 验证对齐
	if pPr.Jc == nil || pPr.Jc.ValAttr != wml.ST_JcBoth {
		t.Fatal("alignment should be justify (both)")
	}

	// 验证行距
	if pPr.Spacing == nil {
		t.Fatal("spacing should not be nil")
	}
	if pPr.Spacing.LineAttr == nil || pPr.Spacing.LineAttr.Int64 == nil {
		t.Fatal("line spacing value should be set")
	}
	if *pPr.Spacing.LineAttr.Int64 != 400 {
		t.Fatalf("line spacing = %d twips, want 400 (20pt)", *pPr.Spacing.LineAttr.Int64)
	}
	if pPr.Spacing.LineRuleAttr != wml.ST_LineSpacingRuleExact {
		t.Fatal("line spacing rule should be exact")
	}

	// 验证首行缩进
	if pPr.Ind == nil || pPr.Ind.FirstLineAttr == nil {
		t.Fatal("first line indent should be set")
	}
	if pPr.Ind.FirstLineAttr.ST_UnsignedDecimalNumber == nil {
		t.Fatal("first line indent value should be set")
	}
	expectedIndent := uint64(2.0 * 12.0 * 20) // 2 chars × 12pt × 20 = 480 twips
	if *pPr.Ind.FirstLineAttr.ST_UnsignedDecimalNumber != expectedIndent {
		t.Fatalf("first line indent = %d twips, want %d", *pPr.Ind.FirstLineAttr.ST_UnsignedDecimalNumber, expectedIndent)
	}

	// 验证 Run 属性
	runs := para.Runs()
	if len(runs) == 0 {
		t.Fatal("paragraph should have runs")
	}
	rPr := runs[0].X().RPr
	if rPr == nil {
		t.Fatal("run properties should not be nil")
	}
	if rPr.RFonts == nil || rPr.RFonts.EastAsiaAttr == nil || *rPr.RFonts.EastAsiaAttr != "宋体" {
		t.Fatal("east asia font should be 宋体")
	}
	if rPr.RFonts.AsciiAttr == nil || *rPr.RFonts.AsciiAttr != "Times New Roman" {
		t.Fatal("ascii font should be Times New Roman")
	}
	if rPr.Sz == nil || rPr.Sz.ValAttr.ST_UnsignedDecimalNumber == nil {
		t.Fatal("font size should be set")
	}
	expectedHalfPt := uint64(24) // 12pt × 2
	if *rPr.Sz.ValAttr.ST_UnsignedDecimalNumber != expectedHalfPt {
		t.Fatalf("font size = %d half-pt, want %d", *rPr.Sz.ValAttr.ST_UnsignedDecimalNumber, expectedHalfPt)
	}
	if rPr.B != nil {
		t.Fatal("body text should not be bold")
	}
}

func TestFormatBodyParagraphsAppliesToAll(t *testing.T) {
	doc := document.New()
	for i := 0; i < 5; i++ {
		para := doc.AddParagraph()
		para.AddRun().AddText("段落")
	}

	spec := DefaultBodyTextSpec()
	FormatBodyParagraphs(doc.Paragraphs(), spec)

	for i, para := range doc.Paragraphs() {
		if para.X().PPr == nil {
			t.Fatalf("paragraph[%d] PPr should not be nil", i)
		}
	}
}

func TestFormatBodyParagraphClearsBold(t *testing.T) {
	doc := document.New()
	para := doc.AddParagraph()
	run := para.AddRun()
	run.AddText("加粗的正文")

	// 先设置加粗
	rPr := run.X().RPr
	if rPr == nil {
		rPr = wml.NewCT_RPr()
		run.X().RPr = rPr
	}
	rPr.B = wml.NewCT_OnOff()

	// 格式化后加粗应该被清除
	FormatBodyParagraph(para, DefaultBodyTextSpec())

	runs := para.Runs()
	if len(runs) == 0 {
		t.Fatal("paragraph should have runs")
	}
	if runs[0].X().RPr.B != nil {
		t.Fatal("body text bold should be cleared after formatting")
	}
}

func TestExtractBodyTextSpecFromRules(t *testing.T) {
	rules := map[string]interface{}{
		"body": map[string]interface{}{
			"font_name":         "宋体",
			"font_size":         "小四",
			"line_space":        20.0,
			"first_line_indent": "2字符",
			"alignment":         "justify",
		},
		"title": map[string]interface{}{
			"font_name": "黑体",
		},
	}

	spec, err := ExtractBodyTextSpec(rules)
	if err != nil {
		t.Fatalf("ExtractBodyTextSpec() error = %v", err)
	}
	if spec.FontEastAsia != "宋体" {
		t.Fatalf("FontEastAsia = %q, want %q", spec.FontEastAsia, "宋体")
	}
	if spec.FontSizePt != 12.0 {
		t.Fatalf("FontSizePt = %v, want 12.0 (小四)", spec.FontSizePt)
	}
	if spec.LineSpacingPt != 20.0 {
		t.Fatalf("LineSpacingPt = %v, want 20.0", spec.LineSpacingPt)
	}
	if spec.FirstLineChars != 2.0 {
		t.Fatalf("FirstLineChars = %v, want 2.0", spec.FirstLineChars)
	}
}

func TestExtractBodyTextSpecMissingBodyKey(t *testing.T) {
	rules := map[string]interface{}{
		"title": map[string]interface{}{},
	}

	_, err := ExtractBodyTextSpec(rules)
	if err == nil {
		t.Fatal("expected error when body key is missing")
	}
}

func TestBodyTextSpecString(t *testing.T) {
	spec := DefaultBodyTextSpec()
	s := spec.String()
	if !strings.Contains(s, "宋体") {
		t.Fatalf("String() should contain font name: %s", s)
	}
	if !strings.Contains(s, "12.0pt") {
		t.Fatalf("String() should contain font size: %s", s)
	}
}

func TestBodyTextSpecFontSizeString(t *testing.T) {
	tests := []struct {
		pt   float64
		want string
	}{
		{16.0, "小三"},
		{14.0, "四号"},
		{12.0, "小四"},
		{10.5, "五号"},
		{9.0, "9.0pt"},
	}
	for _, tt := range tests {
		spec := BodyTextSpec{FontSizePt: tt.pt}
		if got := spec.FontSizeString(); got != tt.want {
			t.Fatalf("FontSizeString() for %.1fpt = %q, want %q", tt.pt, got, tt.want)
		}
	}
}

// TestFormatBodyTextRegression 回归测试：确保正文格式化行为不变。
// 如果此测试失败，说明正文格式被意外修改，需要检查 FormatBodyParagraph 的变更。
func TestFormatBodyTextRegression(t *testing.T) {
	doc := document.New()
	para := doc.AddParagraph()
	run := para.AddRun()
	run.AddText("这是一段正文内容，用于验证格式化的回归测试。")

	spec := DefaultBodyTextSpec()
	FormatBodyParagraph(para, spec)

	// 验证关键属性（golden values）
	pPr := para.X().PPr
	if pPr == nil {
		t.Fatal("PPr should not be nil")
	}

	// Golden: 对齐方式 = justify
	if pPr.Jc == nil || pPr.Jc.ValAttr != wml.ST_JcBoth {
		t.Fatal("REGRESSION: body text alignment changed from justify")
	}

	// Golden: 行距 = 400 twips (20pt)
	if pPr.Spacing == nil || pPr.Spacing.LineAttr == nil || pPr.Spacing.LineAttr.Int64 == nil {
		t.Fatal("REGRESSION: body text line spacing is nil")
	}
	if *pPr.Spacing.LineAttr.Int64 != 400 {
		t.Fatalf("REGRESSION: body text line spacing = %d, want 400 (20pt)", *pPr.Spacing.LineAttr.Int64)
	}

	// Golden: 首行缩进 = 480 twips (2字符 × 12pt)
	if pPr.Ind == nil || pPr.Ind.FirstLineAttr == nil || pPr.Ind.FirstLineAttr.ST_UnsignedDecimalNumber == nil {
		t.Fatal("REGRESSION: body text first line indent is nil")
	}
	if *pPr.Ind.FirstLineAttr.ST_UnsignedDecimalNumber != 480 {
		t.Fatalf("REGRESSION: body text first line indent = %d, want 480", *pPr.Ind.FirstLineAttr.ST_UnsignedDecimalNumber)
	}

	// Golden: 字体 = 宋体
	runs := para.Runs()
	if len(runs) == 0 {
		t.Fatal("paragraph should have runs")
	}
	rPr := runs[0].X().RPr
	if rPr == nil || rPr.RFonts == nil || rPr.RFonts.EastAsiaAttr == nil {
		t.Fatal("REGRESSION: body text font is nil")
	}
	if *rPr.RFonts.EastAsiaAttr != "宋体" {
		t.Fatalf("REGRESSION: body text font = %q, want 宋体", *rPr.RFonts.EastAsiaAttr)
	}

	// Golden: 字号 = 24 half-pt (12pt)
	if rPr.Sz == nil || rPr.Sz.ValAttr.ST_UnsignedDecimalNumber == nil {
		t.Fatal("REGRESSION: body text font size is nil")
	}
	if *rPr.Sz.ValAttr.ST_UnsignedDecimalNumber != 24 {
		t.Fatalf("REGRESSION: body text font size = %d half-pt, want 24 (12pt)", *rPr.Sz.ValAttr.ST_UnsignedDecimalNumber)
	}

	// Golden: 不加粗
	if rPr.B != nil {
		t.Fatal("REGRESSION: body text should not be bold")
	}
}

// TestFormatBodyTextWithCustomSpec 测试自定义规格
func TestFormatBodyTextWithCustomSpec(t *testing.T) {
	doc := document.New()
	para := doc.AddParagraph()
	para.AddRun().AddText("自定义格式正文")

	spec := BodyTextSpec{
		FontEastAsia:   "仿宋",
		FontAscii:      "Arial",
		FontSizePt:     14.0,
		LineSpacingPt:  28.0,
		FirstLineChars: 0, // 无缩进
		Alignment:      "left",
	}

	FormatBodyParagraph(para, spec)

	pPr := para.X().PPr
	if pPr.Jc == nil || pPr.Jc.ValAttr != wml.ST_JcLeft {
		t.Fatal("alignment should be left")
	}

	// 无缩进时不应设置 Ind
	if pPr.Ind != nil && pPr.Ind.FirstLineAttr != nil {
		t.Fatal("first line indent should not be set when FirstLineChars=0")
	}

	runs := para.Runs()
	rPr := runs[0].X().RPr
	if *rPr.RFonts.EastAsiaAttr != "仿宋" {
		t.Fatalf("font = %q, want 仿宋", *rPr.RFonts.EastAsiaAttr)
	}
	if *rPr.Sz.ValAttr.ST_UnsignedDecimalNumber != 28 {
		t.Fatalf("font size = %d, want 28 (14pt)", *rPr.Sz.ValAttr.ST_UnsignedDecimalNumber)
	}
}