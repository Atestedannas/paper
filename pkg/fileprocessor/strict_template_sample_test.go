package fileprocessor

import (
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/measurement"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
)

func TestExtractStrictTemplateSpecsUsesFirstSampleNotTOC(t *testing.T) {
	doc := document.New()
	defer doc.Close()

	addTemplateSampleParagraph(doc, "7-1.理工类毕业设计（论文）范本", "宋体", 12, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "1 绪论……………………1", "错误目录字体", 10, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "1.1 研究背景……………………1", "错误二级目录字体", 10, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "2022年 X 月 X 日", "错误日期字体", 14, wml.ST_JcCenter)
	addTemplateSampleParagraph(doc, "1 绪论", "黑体", 18, wml.ST_JcCenter)
	addTemplateSampleParagraph(doc, "1.1 研究背景", "黑体", 15, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "1.1.1 研究方法", "宋体", 14, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "这是范本正文段落，用于提取真实的正文字体字号和对齐方式。", "宋体", 10.5, wml.ST_JcBoth)
	addTemplateSampleParagraph(doc, "7-2.文科类毕业设计（论文）范本", "宋体", 12, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "1 绪论", "第二套错误字体", 12, wml.ST_JcLeft)

	specs := extractStrictTemplateSpecs(doc, NewEnhancedProcessor())
	for key, expected := range map[string]struct {
		font      string
		size      uint64
		alignment wml.ST_Jc
	}{
		V2Heading1: {"黑体", 36, wml.ST_JcCenter},
		V2Heading2: {"黑体", 30, wml.ST_JcLeft},
		V2Heading3: {"宋体", 28, wml.ST_JcLeft},
		V2Body:     {"宋体", 21, wml.ST_JcBoth},
	} {
		spec, ok := specs[key]
		if !ok {
			t.Fatalf("missing %s rule", key)
		}
		if spec.FontEastAsia != expected.font || spec.FontSizeHalfPt != expected.size ||
			!spec.AlignmentSet || spec.Alignment != expected.alignment {
			t.Fatalf("%s picked wrong sample: %#v", key, spec)
		}
	}
}

func TestDetectHeadingLevelAcceptsNumberWithoutSpace(t *testing.T) {
	if got := NewEnhancedProcessor().detectHeadingLevel("3研究结果"); got != 1 {
		t.Fatalf("detectHeadingLevel() = %d, want 1", got)
	}
}

func TestInstructionRulesOverrideExampleRunFormatting(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	addTemplateSampleParagraph(doc, "(2)字体与间距：凡打印的毕业设计（论文）字体为小四号宋体，行间距设置为固定值20磅。", "说明字体", 14, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "5)目次页：字体用小四号宋体。", "说明字体", 14, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "参考文献用五号宋体编写。", "说明字体", 14, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "页眉字号为5号宋体。", "说明字体", 14, wml.ST_JcLeft)
	addTemplateSampleParagraph(doc, "7-1.理工类毕业设计（论文）范本", "宋体", 12, wml.ST_JcLeft)

	specs := extractInstructionTemplateSpecs(doc, NewEnhancedProcessor())
	if got := specs[V2Body]; got.FontEastAsia != "宋体" || got.FontSizeHalfPt != 24 ||
		got.LineSpacingVal != 400 || got.LineSpacingRule != wml.ST_LineSpacingRuleExact {
		t.Fatalf("unexpected body instruction: %#v", got)
	}
	if got := specs[V2References]; got.FontEastAsia != "宋体" || got.FontSizeHalfPt != 21 {
		t.Fatalf("unexpected references instruction: %#v", got)
	}
	if got := specs["toc_entry"]; got.FontSizeHalfPt != 24 {
		t.Fatalf("unexpected toc instruction: %#v", got)
	}
	if got := specs["header"]; got.FontSizeHalfPt != 21 {
		t.Fatalf("unexpected header instruction: %#v", got)
	}
	merged := overlayTemplateFormatSpec(
		ParagraphFormatSpec{FontEastAsia: "宋体", FontAscii: "Times New Roman", FontSizeHalfPt: 24, Italic: true},
		specs[V2References],
	)
	if merged.FontEastAsia != "宋体" || merged.FontAscii != "Times New Roman" ||
		merged.FontSizeHalfPt != 21 || merged.Italic {
		t.Fatalf("instruction did not preserve unspecified template properties: %#v", merged)
	}
}

func addTemplateSampleParagraph(doc *document.Document, text, font string, size float64, alignment wml.ST_Jc) {
	paragraph := doc.AddParagraph()
	paragraph.Properties().SetAlignment(alignment)
	run := paragraph.AddRun()
	run.AddText(text)
	run.Properties().SetFontFamily(font)
	run.Properties().SetSize(measurement.Distance(size))
}
