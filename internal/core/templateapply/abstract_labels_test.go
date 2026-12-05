package templateapply

import (
	"strings"
	"testing"
)

const abstractLabelFixture = `<w:document xmlns:w="w" xmlns:w14="w14"><w:body>` +
	`<w:p w14:paraId="AA0001"><w:r><w:t>封面</w:t></w:r></w:p>` +
	`<w:p w14:paraId="AA0002"><w:pPr><w:rPr><w:b/><w:bCs/></w:rPr></w:pPr><w:r><w:t xml:space="preserve">重庆工程学院</w:t></w:r>` +
	`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:p>` +
	// Chinese abstract: bold painted through the paragraph-level default run
	// properties; the runs themselves carry no <w:b/>.
	`<w:p w14:paraId="AA0003"><w:pPr><w:ind w:firstLine="602"/><w:jc w:val="both"/><w:rPr><w:rFonts w:eastAsia="宋体"/><w:b/><w:bCs/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:pPr>` +
	`<w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>摘要：目的 探讨社区二型糖尿病</w:t></w:r></w:p>` +
	// Chinese keywords: both the inherited layer and the runs are bold.
	`<w:p w14:paraId="AA0004"><w:pPr><w:rPr><w:rFonts w:eastAsia="黑体"/><w:b/><w:bCs/><w:sz w:val="24"/></w:rPr></w:pPr>` +
	`<w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:b/><w:bCs/><w:sz w:val="24"/></w:rPr><w:t>关键词：社区二型糖尿病；认知水平</w:t></w:r></w:p>` +
	// English abstract label keeps its 16pt bold label; body already 12pt
	// non-bold and must be left untouched by this normalisation.
	`<w:p w14:paraId="AA0005"><w:pPr><w:pageBreakBefore/><w:rPr><w:b w:val="false"/><w:bCs w:val="false"/><w:sz w:val="24"/><w:szCs w:val="32"/></w:rPr></w:pPr>` +
	`<w:r><w:rPr><w:b/><w:bCs/><w:sz w:val="32"/><w:szCs w:val="32"/></w:rPr><w:t xml:space="preserve">Abstract: </w:t></w:r>` +
	`<w:r><w:rPr><w:b w:val="false"/><w:bCs w:val="false"/><w:sz w:val="24"/><w:szCs w:val="32"/></w:rPr><w:t>Objective To explore</w:t></w:r></w:p>` +
	// English keywords: whole paragraph bold; body runs must lose bold while
	// the "Key words:" label keeps it.
	`<w:p w14:paraId="AA0006"><w:pPr><w:rPr><w:rFonts w:eastAsia="宋体"/><w:b/><w:bCs/><w:sz w:val="24"/></w:rPr></w:pPr>` +
	`<w:r><w:rPr><w:b/><w:bCs/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">Key words: </w:t></w:r>` +
	`<w:r><w:rPr><w:b/><w:bCs/><w:sz w:val="24"/></w:rPr><w:t>Community type 2 diabetes</w:t></w:r></w:p>` +
	`<w:p w14:paraId="AA0007"><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:p>` +
	`<w:p w14:paraId="AA0008"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
	`<w:p w14:paraId="AA0009"><w:r><w:t>关键词：正文中出现的普通词</w:t></w:r></w:p>` +
	`</w:body></w:document>`

func paragraphByParaID(t *testing.T, documentXML, paraID string) string {
	t.Helper()
	for _, seg := range templateProfileDocElementPattern.FindAllString(documentXML, -1) {
		if strings.Contains(seg, `paraId="`+paraID+`"`) {
			return seg
		}
	}
	t.Fatalf("paragraph %s not found", paraID)
	return ""
}

func TestNormalizeAbstractLabelBoldClearsInheritedAndRunBold(t *testing.T) {
	got := NormalizeAbstractLabelBold(abstractLabelFixture)

	cnAbstract := paragraphByParaID(t, got, "AA0003")
	if strings.Contains(cnAbstract, "<w:b/><w:bCs/>") || strings.Contains(cnAbstract, `<w:b w:val="true"`) {
		t.Fatalf("Chinese abstract still bold: %s", cnAbstract)
	}
	if !strings.Contains(cnAbstract, `<w:b w:val="false"/>`) {
		t.Fatalf("Chinese abstract inherited layer not pinned non-bold: %s", cnAbstract)
	}
	if !strings.Contains(cnAbstract, `<w:sz w:val="24"/>`) {
		t.Fatalf("Chinese abstract size changed away from 12pt: %s", cnAbstract)
	}
	// Chinese keywords: label and body both drop bold.
	cnKeywords := paragraphByParaID(t, got, "AA0004")
	if strings.Contains(cnKeywords, "<w:b/><w:bCs/>") {
		t.Fatalf("Chinese keywords still bold: %s", cnKeywords)
	}
	// English abstract must be untouched (label 16pt bold kept).
	enAbstract := paragraphByParaID(t, got, "AA0005")
	if !strings.Contains(enAbstract, `<w:sz w:val="32"/>`) || !strings.Contains(enAbstract, "<w:b/><w:bCs/>") {
		t.Fatalf("English abstract label emphasis was destroyed: %s", enAbstract)
	}
	// English keywords: label keeps bold, body loses it.
	enKeywords := paragraphByParaID(t, got, "AA0006")
	if !strings.Contains(enKeywords, "Key words:") {
		t.Fatalf("English keywords label missing: %s", enKeywords)
	}
	labelRun := enKeywords[:strings.Index(enKeywords, "</w:r>")+len("</w:r>")]
	if !strings.Contains(labelRun, "<w:b/><w:bCs/>") {
		t.Fatalf("English keywords label lost its bold: %s", labelRun)
	}
	bodyRun := enKeywords[strings.LastIndex(enKeywords, "<w:r>"):]
	if strings.Contains(bodyRun, "<w:b/><w:bCs/>") {
		t.Fatalf("English keywords body still bold: %s", bodyRun)
	}
	// Paragraphs outside the abstract section must not be touched.
	if outside := paragraphByParaID(t, got, "AA0009"); outside != paragraphByParaID(t, abstractLabelFixture, "AA0009") {
		t.Fatalf("body paragraph outside the abstract section was rewritten: %s", outside)
	}
}

func TestNormalizeAbstractLabelBoldIsIdempotent(t *testing.T) {
	first := NormalizeAbstractLabelBold(abstractLabelFixture)
	second := NormalizeAbstractLabelBold(first)
	if first != second {
		t.Fatalf("second pass changed the document:\nfirst=%s\nsecond=%s", first, second)
	}
	if again := NormalizeAbstractLabelBold(second); again != second {
		t.Fatalf("third pass changed the document: %s", again)
	}
}
