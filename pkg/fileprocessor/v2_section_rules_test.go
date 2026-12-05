package fileprocessor

import (
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/schema/soo/ofc/sharedTypes"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
)

func TestNormalizePreservedContentTextIgnoresFormattingWhitespace(t *testing.T) {
	if got := normalizePreservedContentText("摘要\u3000内容\n"); got != "摘要内容" {
		t.Fatalf("normalized content = %q, want %q", got, "摘要内容")
	}
	if normalizePreservedContentText("正文甲") == normalizePreservedContentText("正文乙") {
		t.Fatal("different visible text must not compare equal")
	}
}

func TestV2SectionFormattingUsesDedicatedTemplateRule(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	paragraph := doc.AddParagraph()
	paragraph.AddRun().AddText("致谢")

	formatter := &V2SmartFormatter{
		processor: NewEnhancedProcessor(),
		headingSpecs: map[string]ParagraphFormatSpec{
			V2AcknowledgementsTitle: {
				FontEastAsia: "黑体", FontSizeHalfPt: 32, Bold: true,
				AlignmentSet: true, Alignment: wml.ST_JcCenter,
				LineSpacingVal: 400, LineSpacingRule: wml.ST_LineSpacingRuleExact,
			},
		},
	}
	formatter.formatAcknowledgementsTitle(paragraph)

	actual := NewFormatVerifier(formatter.processor, nil).extractActualFormat(paragraph)
	if actual.FontEastAsia != "黑体" || actual.FontSizeHalfPt != 32 || !actual.Bold ||
		actual.Alignment != "center" || actual.LineSpacing != 400 || actual.LineRule != "exact" {
		t.Fatalf("dedicated acknowledgement rule was not applied: %#v", actual)
	}
}

func TestNormalizeHeaderPreservesChapterSuffix(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	processor := NewEnhancedProcessor()
	header := doc.AddHeader()
	const canonical = "重庆工程学院2026届护理学专业本科毕业论文"
	processor.buildDoubleLineHeaderParagraphEx(header, canonical+"\t目录", "宋体", 10.5, true)

	normalizeAllHeaderTexts(doc, canonical, "宋体", 10.5, true, processor)

	if got := getHeaderPlainText(header); got != canonical+"\t目录" {
		t.Fatalf("chapter suffix was removed: %q", got)
	}
}

func TestSplitHeaderUsesTemplateTextWidthRightTab(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	width, left, right := uint64(11906), uint64(1418), uint64(1134)
	twips := func(value uint64) *sharedTypes.ST_TwipsMeasure {
		return &sharedTypes.ST_TwipsMeasure{ST_UnsignedDecimalNumber: &value}
	}
	sectPr := doc.BodySection().X()
	sectPr.PgSz = wml.NewCT_PageSz()
	sectPr.PgSz.WAttr = twips(width)
	sectPr.PgMar = wml.NewCT_PageMar()
	sectPr.PgMar.LeftAttr = *twips(left)
	sectPr.PgMar.RightAttr = *twips(right)

	header := doc.AddHeader()
	NewEnhancedProcessor().buildDoubleLineHeaderParagraphEx(
		header,
		"重庆工程学院2026届护理学专业本科毕业论文\t3 研究结果",
		"宋体",
		10.5,
		false,
	)

	paragraph := header.Paragraphs()[0]
	if paragraph.X().PPr == nil || paragraph.X().PPr.Jc == nil ||
		paragraph.X().PPr.Jc.ValAttr != wml.ST_JcLeft {
		t.Fatal("split header must be left aligned")
	}
	tabs := paragraph.X().PPr.Tabs
	if tabs == nil || len(tabs.Tab) != 1 {
		t.Fatalf("expected one right tab stop, got %#v", tabs)
	}
	tab := tabs.Tab[0]
	if tab.ValAttr != wml.ST_TabJcRight || tab.PosAttr.Int64 == nil ||
		*tab.PosAttr.Int64 != int64(width-left-right) {
		t.Fatalf("unexpected right tab stop: %#v", tab)
	}
	runs := paragraph.Runs()
	if len(runs) != 3 || runs[0].Text() == "" || runs[2].Text() != "3 研究结果" {
		t.Fatalf("unexpected split header runs: %#v", runs)
	}
}
