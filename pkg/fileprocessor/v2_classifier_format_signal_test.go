package fileprocessor

import (
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/measurement"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestV2ClassifierUsesTemplateFormatForAmbiguousHeading(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	addSignalTestParagraph(doc, "1 绪论", 16, true)
	addSignalTestParagraph(doc, "研究背景", 15, true)
	addSignalTestParagraph(doc, "研究目的", 15, true)

	processor := NewEnhancedProcessor()
	processor.templateProfile = &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"heading_2": {FontSizeHalfPt: "30", Bold: true, BoldSet: true},
			"body":      {FontSizeHalfPt: "24", BoldSet: true},
		},
		SectionFormats: templateprofile.SectionFormatMap{
			"section_title": {FontSizeHalfPt: "30", Bold: true, BoldSet: true},
			"body_text":     {FontSizeHalfPt: "24", BoldSet: true},
		},
	}

	got := NewV2DeterministicClassifier(processor).Classify(doc.Paragraphs())
	if got[1].Type != V2Heading2 {
		t.Fatalf("ambiguous formatted heading classified as %q", got[1].Type)
	}
	if got[2].Type != V2Body {
		t.Fatalf("adjacent same-level heading should be rejected, got %q", got[2].Type)
	}
}

func TestV2ClassifierDoesNotEnterReferencesOnInlineCitation(t *testing.T) {
	doc := document.New()
	defer doc.Close()
	addSignalTestParagraph(doc, "1 绪论", 16, true)
	addSignalTestParagraph(doc, "根据参考文献[5]可知，该方法仍有改进空间。", 12, false)

	got := NewV2DeterministicClassifier(NewEnhancedProcessor()).Classify(doc.Paragraphs())
	if got[1].Type != V2Body {
		t.Fatalf("inline citation classified as %q", got[1].Type)
	}
}

func TestClassifyBodyParagraphRejectsNarrativeChapterSummary(t *testing.T) {
	for _, text := range []string{
		"第一章 绪论，阐述了交通道路的现状、国内外发展的历程和本课题的研究意义。",
		"第二章 系统的需求分析和关键技术，需求分析又包括有功能型分析。",
	} {
		if got := classifyBodyParagraph(text); got != V2Body {
			t.Fatalf("classifyBodyParagraph(%q) = %s, want body", text, got)
		}
	}
	if got := classifyBodyParagraph("第一章 绪论"); got != V2Heading1 {
		t.Fatalf("classifyBodyParagraph(chapter title) = %s, want heading_1", got)
	}
}

func TestClassifyBodyParagraphRecognizesContinuationTableCaption(t *testing.T) {
	for _, text := range []string{"\u7eed\u8868", "\u7eed\u88681.2", "Table 2 (continued)"} {
		if got := classifyBodyParagraph(text); got != V2TableCaption {
			t.Fatalf("classifyBodyParagraph(%q) = %s, want table_caption", text, got)
		}
	}
}

func TestClassifyBodyParagraphRecognizesCompactNumberedHeading(t *testing.T) {
	for _, text := range []string{"1.编写要求", "1.1研究目的", "2、研究方法"} {
		if got := classifyBodyParagraph(text); got == V2Body {
			t.Fatalf("classifyBodyParagraph(%q) = body, want a heading", text)
		}
	}
	if got := classifyBodyParagraph("1.毕业设计（论文）必须由学生本人独立完成，不得弄虚作假，不得抄袭他人成果。\n"); got != V2Body {
		t.Fatalf("long numbered sentence classified as %s, want body", got)
	}
}

func addSignalTestParagraph(doc *document.Document, text string, size float64, bold bool) {
	paragraph := doc.AddParagraph()
	paragraph.Properties().SetAlignment(wml.ST_JcLeft)
	run := paragraph.AddRun()
	run.AddText(text)
	run.Properties().SetSize(measurement.Distance(size))
	run.Properties().SetBold(bold)
}

func TestStructuralSignalResolvesStyleDefinitions(t *testing.T) {
	for _, tc := range []struct {
		name, id, styleName, text, want string
		outline                         int64
		inherit                         bool
	}{
		{"level_two", "Heading2", "heading 2", "研究方法", V2Heading2, -1, false},
		{"numeric_id", "2", "heading 2", "研究方法", V2Heading2, -1, false},
		{"inherited_outline", "Custom", "Custom", "研究方法", V2Heading3, 2, true},
		{"explicit_body", "Heading2", "heading 2", "这里是正文。", "", 9, false},
		{"unknown_heading_name", "HeadingNotes", "HeadingNotes", "正文", "", -1, false},
		{"abstract_section", "Heading1", "heading 1", "摘要", "", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := document.New()
			defer doc.Close()
			style := doc.Styles.AddStyle(tc.id, wml.ST_StyleTypeParagraph, false)
			style.SetName(tc.styleName)
			para := doc.AddParagraph()
			para.SetStyle(tc.id)
			para.AddRun().AddText(tc.text)
			if tc.outline >= 0 {
				if tc.inherit {
					base := doc.Styles.AddStyle("Base", wml.ST_StyleTypeParagraph, false)
					base.X().PPr = wml.NewCT_PPrGeneral()
					base.X().PPr.OutlineLvl = &wml.CT_DecimalNumber{ValAttr: tc.outline}
					style.SetBasedOn("Base")
				} else {
					para.X().PPr.OutlineLvl = &wml.CT_DecimalNumber{ValAttr: tc.outline}
				}
			}
			if got := structuralSignalType(para); got != tc.want {
				t.Errorf("structuralSignalType(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}
