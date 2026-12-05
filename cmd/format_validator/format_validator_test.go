package main

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func captionNode(role, text, font, size, align string) paperast.Node {
	return paperast.Node{NodeType: "paragraph", SemanticRole: role, Text: text,
		EffectiveStyle: &templateprofile.StyleRule{FontEastAsia: font, FontSizeHalfPt: size, Alignment: align}}
}

func headingNode(text string) paperast.Node {
	return paperast.Node{NodeType: "paragraph", SemanticRole: "heading", LogicalLevel: 1, Text: text}
}

func TestCaptionCheckPassesChapterNumberedSongti5(t *testing.T) {
	nodes := []paperast.Node{
		headingNode("2 需求分析"),
		captionNode("figure_caption", "图2.1 流程图", "宋体", "21", "center"),
		captionNode("figure_caption", "图2.2 用例图", "宋体", "21", "center"),
		headingNode("3 系统设计"),
		captionNode("table_caption", "表3.1 功能列表", "宋体", "21", "center"),
		captionNode("figure_caption", "图3.1 结构图", "宋体", "21", "center"),
	}
	for _, kind := range []string{"figure_caption", "table_caption"} {
		got := checkCaptions(nodes, kind)
		if got.Status != pass {
			t.Fatalf("%s status=%s actual=%s", kind, got.Status, got.Actual)
		}
	}
}

func TestCaptionCheckFailsWrongFontSizeAlignmentAndSequence(t *testing.T) {
	cases := map[string][]paperast.Node{
		"font":      {headingNode("2 A"), captionNode("figure_caption", "图2.1 A", "黑体", "21", "center")},
		"size":      {headingNode("2 A"), captionNode("figure_caption", "图2.1 A", "宋体", "24", "center")},
		"align":     {headingNode("2 A"), captionNode("figure_caption", "图2.1 A", "宋体", "21", "left")},
		"gap":       {headingNode("2 A"), captionNode("figure_caption", "图2.1 A", "宋体", "21", "center"), captionNode("figure_caption", "图2.3 B", "宋体", "21", "center")},
		"chapter":   {headingNode("3 A"), captionNode("figure_caption", "图2.1 A", "宋体", "21", "center")},
		"unnumbered": {headingNode("2 A"), captionNode("figure_caption", "图1 A", "宋体", "21", "center")},
	}
	for name, nodes := range cases {
		got := checkCaptions(nodes, "figure_caption")
		if got.Status != fail {
			t.Fatalf("%s: status=%s actual=%s", name, got.Status, got.Actual)
		}
		if !strings.Contains(got.Actual, "examples=") {
			t.Fatalf("%s: actual should cite examples: %s", name, got.Actual)
		}
	}
}

func TestCaptionCheckContinuedTableDoesNotBreakSequence(t *testing.T) {
	nodes := []paperast.Node{
		headingNode("3 A"),
		captionNode("table_caption", "表3.1 A", "宋体", "21", "center"),
		captionNode("table_caption", "续表3.1 A", "宋体", "21", "center"),
		captionNode("table_caption", "表3.2 B", "宋体", "21", "center"),
	}
	if got := checkCaptions(nodes, "table_caption"); got.Status != pass {
		t.Fatalf("status=%s actual=%s", got.Status, got.Actual)
	}
}

func TestCaptionCheckWithoutCaptionsIsReview(t *testing.T) {
	if got := checkCaptions(nil, "figure_caption"); got.Status != review {
		t.Fatalf("status=%s", got.Status)
	}
}

func TestTOCStatusDecodesOOXMLNumericEntities(t *testing.T) {
	doc := &docInfo{Files: map[string]string{
		"word/document.xml": `<w:instrText> TOC \o &#34;1-3&#34; \h \z \u </w:instrText>`,
	}}
	if got := tocStatus(doc); got != pass {
		t.Fatalf("tocStatus = %q, want %q", got, pass)
	}
	if got := tocActual(doc); got != "TOC levels 1-3" {
		t.Fatalf("tocActual = %q", got)
	}
}

func TestCompareSectionsAcceptsTwipRoundingAndDifferentCounts(t *testing.T) {
	student := []section{{Width: 11906, Height: 16838, Top: 1418, Bottom: 1418, Left: 1418, Right: 1418, Header: 907, Footer: 1191}}
	template := []section{
		{Width: 11906, Height: 16838, Top: 1417, Bottom: 1417, Left: 1417, Right: 1417, Header: 907, Footer: 1191},
		{Width: 11906, Height: 16838, Top: 1417, Bottom: 1417, Left: 1417, Right: 1417, Header: 907, Footer: 1191},
	}
	if got := compareSections(student, template); got != pass {
		t.Fatalf("compareSections = %q, want %q", got, pass)
	}
}

func TestTemplatePageSetupConflictIsReviewNotFailure(t *testing.T) {
	student := &docInfo{Sections: []section{{Width: 11906, Height: 16838, Top: 1417, Bottom: 1417, Left: 1417, Right: 1417, Header: 907, Footer: 1191}}}
	template := &docInfo{Sections: []section{{Width: 11906, Height: 16838, Top: 1134, Bottom: 1134, Left: 1134, Right: 1134, Header: 851, Footer: 992}}}
	report := validate(student, template)
	for _, finding := range report.Findings {
		if finding.ID == "template.page_setup" {
			if finding.Status != review {
				t.Fatalf("template page setup status=%q, want %q", finding.Status, review)
			}
			return
		}
	}
	t.Fatal("template.page_setup finding missing")
}

func TestMissingOriginalityStatementRequiresReview(t *testing.T) {
	var status string
	checkFrontMatter(func(id, got, _ string, _ string, _ string) {
		if id == "originality_statement" {
			status = got
		}
	}, &docInfo{})
	if status != review {
		t.Fatalf("originality_statement=%q, want %q", status, review)
	}
}

func TestHeaderFormattingUsesRunLevelEffectiveStyle(t *testing.T) {
	header := `<w:hdr><w:p><w:pPr><w:rPr><w:rFonts w:eastAsia="Arial"/><w:sz w:val="24"/></w:rPr></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/><w:u w:val="single"/></w:rPr><w:t>重庆工程学院本科生毕业设计（论文）</w:t></w:r></w:p></w:hdr>`
	if !headerFormattingOK([]string{header}, &docInfo{Styles: map[string]style{}}) {
		t.Fatal("run-level Songti/5号/underline should satisfy header formatting")
	}
}
