package templateapply

import (
	"strings"
	"testing"
)

func documentFixture() string {
	return `<w:document><w:body>
<w:p><w:pPr/><w:r><w:t>封面学校名</w:t></w:r></w:p>
<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>
<w:p><w:pPr><w:pStyle w:val="Normal"/></w:pPr></w:p>
<w:p><w:pPr/><w:r><w:t>社区2型糖尿病患者疾病知识认知现状及影响因素分析</w:t></w:r></w:p>
<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t>摘要：目的 探讨认知水平的影响因素</w:t></w:r></w:p>
<w:p><w:pPr><w:ind w:firstLine="602"/></w:pPr><w:r><w:t>关键词：社区二型糖尿病；影响因素</w:t></w:r></w:p>
<w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>Abstract: Objective To explore</w:t></w:r></w:p>
<w:p><w:pPr><w:ind w:firstLine="602"/></w:pPr><w:r><w:t>Key words: Community type 2 diabetes</w:t></w:r></w:p>
<w:p><w:pPr/><w:r><w:t> </w:t></w:r></w:p>
<w:p><w:pPr><w:pStyle w:val="Normal"/></w:pPr></w:p>
<w:p><w:pPr><w:pStyle w:val="Normal"/></w:pPr></w:p>
<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr></w:p>
<w:p><w:pPr/><w:r><w:t>目      录</w:t></w:r></w:p>
<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:r><w:tab/><w:t>1 绪论</w:t></w:r></w:p>
</w:body></w:document>`
}

func TestCleanAbstractSectionBlankParagraphs(t *testing.T) {
	in := documentFixture()
	out := CleanAbstractSectionBlankParagraphs(in)
	if out == in {
		t.Fatalf("expected blanks to be removed")
	}
	// both section breaks and all content anchors survive
	for _, want := range []string{"摘要：目的", "关键词：社区二型糖尿病", "Abstract: Objective", "Key words: Community", "目      录", "封面学校名"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing content %q after cleanup", want)
		}
	}
	if got := strings.Count(out, "<w:sectPr"); got != 2 {
		t.Errorf("sectPr count=%d, want 2", got)
	}
	// remaining blank paragraphs after the abstract section break (TOC lead-in)
	blanks := countBlankParagraphs(out)
	if blanks != 0 {
		t.Errorf("still %d blank paragraph(s) in abstract section", blanks)
	}
	// idempotent
	once := CleanAbstractSectionBlankParagraphs(out)
	if once != out {
		t.Errorf("second pass changed the document: not idempotent")
	}
}

func TestCleanAbstractSectionBlankParagraphsPreservesTabRuns(t *testing.T) {
	in := strings.Replace(documentFixture(),
		"<w:p><w:pPr><w:pStyle w:val=\"Normal\"/></w:pPr></w:p>\n<w:p><w:pPr><w:pStyle w:val=\"Normal\"/></w:pPr></w:p>\n",
		"<w:p><w:pPr><w:pStyle w:val=\"Normal\"/></w:pPr></w:p>\n<w:p><w:pPr><w:pStyle w:val=\"Normal\"/></w:pPr><w:r><w:tab/></w:r></w:p>\n",
		1)
	out := CleanAbstractSectionBlankParagraphs(in)
	if !strings.Contains(out, "<w:tab/>") {
		t.Errorf("paragraph carrying a tab run must not be treated as a blank filler")
	}
}

func TestCleanAbstractSectionBlankParagraphsNotApplicable(t *testing.T) {
	// no Chinese abstract anchor -> unchanged
	noAnchor := strings.Replace(documentFixture(), "摘要：目的", "目的", 1)
	if out := CleanAbstractSectionBlankParagraphs(noAnchor); out != noAnchor {
		t.Errorf("document without abstract anchor must be returned unchanged")
	}
	// already clean -> unchanged (idempotence ceiling)
	out := CleanAbstractSectionBlankParagraphs(documentFixture())
	if once := CleanAbstractSectionBlankParagraphs(out); once != out {
		t.Errorf("clean document must be returned unchanged on further passes")
	}
}

func countBlankParagraphs(xml string) int {
	indexes := templateProfileDocElementPattern.FindAllStringIndex(xml, -1)
	if indexes == nil {
		return 0
	}
	n := 0
	for _, m := range indexes {
		seg := xml[m[0]:m[1]]
		if strings.HasPrefix(seg, "<w:tbl") {
			continue
		}
		// section-break paragraphs carry structural content, not blank filler
		if strings.Contains(seg, "<w:sectPr") {
			continue
		}
		if isBlankParagraphText(paragraphPlainText(seg)) {
			n++
		}
	}
	return n
}
