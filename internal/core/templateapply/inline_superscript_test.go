package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestApplyInlineCircledNoteSuperscriptsInDocumentXML(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">
  <w:body>
    <w:p w14:paraId="1001"><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>时值山东书局邮介张公①重刻之②。</w:t></w:r></w:p>
    <w:p w14:paraId="1002"><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>③</w:t></w:r></w:p>
    <w:p w14:paraId="1003"><w:r><w:t>① 王氏所言“张公”即晚清大臣张曜。</w:t></w:r></w:p>
    <w:p w14:paraId="1004"><w:r><w:t>[1] 参考文献内带①说明</w:t></w:r></w:p>
  </w:body>
</w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:1001", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:1002", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:1003", Role: "body", Trusted: true, Index: 2},
		{NodeID: "p:1004", Role: "references", Trusted: true, Index: 3},
	}

	updated, changed := ApplyInlineCircledNoteSuperscriptsInDocumentXML(doc, assignments)
	if changed != 1 {
		t.Fatalf("expected 1 paragraph changed, got %d", changed)
	}
	if !strings.Contains(updated, `<w:vertAlign w:val="superscript"/>`) || !strings.Contains(updated, `<w:t>①</w:t>`) || !strings.Contains(updated, `<w:t>②</w:t>`) {
		t.Fatalf("expected circled markers ① and ② split with superscript, got: %s", updated)
	}
	if !strings.Contains(updated, `<w:t>时值山东书局邮介张公</w:t>`) || !strings.Contains(updated, `<w:t>重刻之</w:t>`) {
		t.Fatalf("expected surrounding body runs preserved: %s", updated)
	}
	// 行首独立注释条目 ① 与 references 段落均不得被改成上标
	if strings.Contains(updated, `<w:p w14:paraId="1003"><w:r><w:rPr><w:vertAlign`) {
		t.Fatalf("annotation item at start of line should not be superscripted: %s", updated)
	}
	if strings.Contains(updated, `<w:p w14:paraId="1004"><w:r><w:rPr><w:vertAlign`) {
		t.Fatalf("references paragraph should not be modified: %s", updated)
	}
}

func TestApplyInlineBracketCitationSuperscriptsGB7714(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="C1"><w:r><w:t>董世运[6]进行了激光预处理，多项研究[1-3]证实有效[4,5]。</w:t></w:r></w:p>
    <w:p w14:paraId="C2"><w:r><w:t>根据文献[1]指出，参见[2]，且年份为[2024]。</w:t></w:r></w:p>
    <w:p w14:paraId="C3"><w:r><w:t>参考文献</w:t></w:r><w:r><w:t>[3]对此有论述。</w:t></w:r></w:p>
    <w:p w14:paraId="C4"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>val = arr[1]</w:t></w:r></w:p>
  </w:body>
</w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:C1", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:C2", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:C3", Role: "body", Trusted: true, Index: 2},
		{NodeID: "p:C4", Role: "body", Trusted: true, Index: 3},
	}

	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}
	updated, changed := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, profile, assignments)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only C1); got=%s", changed, updated)
	}
	for _, want := range []string{`<w:t>[6]</w:t>`, `<w:t>[1-3]</w:t>`, `<w:t>[4,5]</w:t>`, `<w:vertAlign w:val="superscript"/>`} {
		if !strings.Contains(updated, want) {
			t.Errorf("missing expected superscript citation %q in %s", want, updated)
		}
	}
	// 幂等校验
	if _, again := ApplyInlineBracketCitationSuperscriptsInDocumentXML(updated, profile, assignments); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
	// author-year 哈佛制模板应跳过
	harvard := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "author-year"}}
	if _, hChanged := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, harvard, assignments); hChanged != 0 {
		t.Fatalf("expected 0 changes for author-year citation style, got %d", hChanged)
	}
}

func TestApplyInlineBracketCitationSuperscriptsAcrossSplitRuns(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="S1"><w:r><w:t>研究表明[</w:t></w:r><w:r><w:rPr><w:color w:val="112233"/></w:rPr><w:t>1-3</w:t></w:r><w:r><w:t>]效果显著。</w:t></w:r></w:p>
    <w:p w14:paraId="S2"><w:r><w:t>参见[</w:t></w:r><w:r><w:t>2]</w:t></w:r><w:r><w:t>所示结论。</w:t></w:r></w:p>
    <w:p w14:paraId="S3"><w:r><w:t>隔开书签[</w:t></w:r><w:bookmarkStart w:id="1" w:name="bm1"/><w:r><w:t>4]</w:t></w:r></w:p>
  </w:body>
</w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:S1", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:S2", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:S3", Role: "body", Trusted: true, Index: 2},
	}

	got, changed := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}, assignments)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only S1); got=%s", changed, got)
	}
	s1End := strings.Index(got, `w14:paraId="S2"`)
	s1 := got[:s1End]
	for _, want := range []string{
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>[</w:t></w:r>`,
		`<w:r><w:rPr><w:color w:val="112233"/><w:vertAlign w:val="superscript"/></w:rPr><w:t>1-3</w:t></w:r>`,
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>]</w:t></w:r>`,
		`<w:r><w:t>研究表明</w:t></w:r>`,
		`<w:r><w:t>效果显著。</w:t></w:r>`,
	} {
		if !strings.Contains(s1, want) {
			t.Errorf("S1 missing %q:\n%s", want, s1)
		}
	}
	if strings.Count(got, `<w:vertAlign w:val="superscript"/>`) != 3 {
		t.Errorf("expected exactly 3 superscript segments in S1 only, got:\n%s", got)
	}
	// 幂等校验
	supProfile := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}
	if _, again := ApplyInlineBracketCitationSuperscriptsInDocumentXML(got, supProfile, assignments); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestApplyInlineBracketCitationSuperscriptsConservativeGateAndGuards(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="G1"><w:r><w:t>颜色空间 [1,2] 和范围 [1-3] 以及 x ∈ [1,2] 不应上标。</w:t></w:r></w:p>
    <w:p w14:paraId="G2"><w:r><w:t>先前研究[5]给出了证明。</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:G1", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:G2", Role: "body", Trusted: true, Index: 1},
	}

	// CitationStyle 与 ReferenceStandard 均为空时必须保守跳过
	if _, ch := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, &templateprofile.Profile{}, assigns); ch != 0 {
		t.Fatalf("expected 0 changes when citation style and standard are empty, got %d", ch)
	}

	// 显式 GB/T 7714 时启用，但非引用数学/工程语境 G1 仍被守卫跳过
	gbProfile := &templateprofile.Profile{RulePack: templateprofile.RulePack{ReferenceStandard: "GB/T 7714"}}
	got, ch := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, gbProfile, assigns)
	if ch != 1 {
		t.Fatalf("expected only G2 changed under GB/T 7714, got %d:\n%s", ch, got)
	}
	g2Idx := strings.Index(got, `w14:paraId="G2"`)
	if strings.Contains(got[:g2Idx], `<w:vertAlign w:val="superscript"/>`) {
		t.Fatalf("G1 non-citation brackets must not be superscripted:\n%s", got[:g2Idx])
	}
	if !strings.Contains(got[g2Idx:], `<w:t>[5]</w:t>`) {
		t.Fatalf("G2 citation [5] should be superscripted:\n%s", got[g2Idx:])
	}
}

func TestInlineSuperscriptSkipsRunWithNonTextChildren(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="NT1"><w:r><w:tab/><w:t>带制表符的引用[1]</w:t></w:r><w:r><w:t>与纯文本引用[2]。</w:t></w:r></w:p>
    <w:p w14:paraId="NT2"><w:r><w:br/><w:t>带换行的注释①</w:t></w:r><w:r><w:t>与纯文本注释②。</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:NT1", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:NT2", Role: "body", Trusted: true, Index: 1},
	}
	gbProfile := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}

	got, ch := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, gbProfile, assigns)
	if ch != 1 {
		t.Fatalf("expected NT1 pure text run updated once, got %d:\n%s", ch, got)
	}
	if !strings.Contains(got, `<w:tab/><w:t>带制表符的引用[1]</w:t>`) {
		t.Fatalf("tab run must be preserved untouched:\n%s", got)
	}
	if !strings.Contains(got, `<w:vertAlign w:val="superscript"/>`) || !strings.Contains(got, `<w:t>[2]</w:t>`) {
		t.Fatalf("sibling pure text [2] should still be superscripted:\n%s", got)
	}

	got2, ch2 := ApplyInlineCircledNoteSuperscriptsInDocumentXML(got, assigns)
	if ch2 != 1 {
		t.Fatalf("expected NT2 pure text run updated once, got %d:\n%s", ch2, got2)
	}
	if !strings.Contains(got2, `<w:br/><w:t>带换行的注释①</w:t>`) {
		t.Fatalf("br run must be preserved untouched:\n%s", got2)
	}
	if !strings.Contains(got2, `<w:t>②</w:t>`) {
		t.Fatalf("sibling pure text ② should still be superscripted:\n%s", got2)
	}
}

func TestInlineSuperscriptSkipsRunsWithNonTextChildren(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="S1"><w:r><w:sym w:font="Wingdings" w:char="F06C"/><w:t>符号旁引用[1]与注释①</w:t></w:r></w:p>
    <w:p w14:paraId="S2"><w:r><w:noBreakHyphen/><w:t>连字符旁引用[2]与注释②</w:t></w:r></w:p>
    <w:p w14:paraId="S3"><w:r><w:lastRenderedPageBreak w:type="auto"/><w:t>正常引用[3]</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:S1", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:S2", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:S3", Role: "body", Trusted: true, Index: 2},
	}
	gbProfile := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}

	got, ch := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, gbProfile, assigns)
	if ch != 1 {
		t.Fatalf("expected only S3 changed, got %d:\n%s", ch, got)
	}
	if !strings.Contains(got, `<w:sym w:font="Wingdings" w:char="F06C"/><w:t>符号旁引用[1]与注释①</w:t>`) {
		t.Fatalf("sym run must remain untouched:\n%s", got)
	}
	if !strings.Contains(got, `<w:noBreakHyphen/><w:t>连字符旁引用[2]与注释②</w:t>`) {
		t.Fatalf("noBreakHyphen run must remain untouched:\n%s", got)
	}
	if !strings.Contains(got, `<w:t>[3]</w:t>`) || !strings.Contains(got, `<w:vertAlign w:val="superscript"/>`) {
		t.Fatalf("S3 with lastRenderedPageBreak attribute should still superscript [3]:\n%s", got)
	}
	if _, chNote := ApplyInlineCircledNoteSuperscriptsInDocumentXML(got, assigns); chNote != 0 {
		t.Fatalf("expected circled notes inside sym/noBreakHyphen runs skipped, got %d", chNote)
	}
}

func TestApplyInlineBracketCitationSuperscriptsInsideInternalHyperlinkAndNestedField(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <w:body>
    <w:p w14:paraId="H0"><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:t>未闭合域</w:t></w:r></w:p>
    <w:p w14:paraId="H1"><w:r><w:t>Between Gotland and Mainland </w:t></w:r><w:hyperlink w:anchor="_bookmark38" w:history="1"><w:r><w:t>[6].</w:t></w:r></w:hyperlink></w:p>
    <w:p w14:paraId="H2"><w:r><w:t>外部链接 </w:t></w:r><w:hyperlink r:id="rId5"><w:r><w:t>https://example.com/[1]</w:t></w:r></w:hyperlink></w:p>
    <w:p w14:paraId="H3"><w:r><w:t>文献</w:t></w:r><w:hyperlink w:anchor="_bm1"><w:r><w:t>[2]</w:t></w:r></w:hyperlink><w:r><w:t>指出</w:t></w:r></w:p>
    <w:p w14:paraId="H4"><w:r><w:t>输人变量取值为  [7,8]</w:t></w:r></w:p>
    <w:p w14:paraId="H5"><w:r><w:t>跨段未闭合域后正文引用[9]。</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:H0", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:H1", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:H2", Role: "body", Trusted: true, Index: 2},
		{NodeID: "p:H3", Role: "body", Trusted: true, Index: 3},
		{NodeID: "p:H4", Role: "body", Trusted: true, Index: 4},
		{NodeID: "p:H5", Role: "body", Trusted: true, Index: 5},
	}
	prof := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}

	got, ch := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, prof, assigns)
	if ch != 2 {
		t.Fatalf("expected exactly H1 and H5 changed, got %d:\n%s", ch, got)
	}
	if !strings.Contains(got, `<w:hyperlink w:anchor="_bookmark38" w:history="1">`) ||
		!strings.Contains(got, `<w:vertAlign w:val="superscript"/></w:rPr><w:t>[6]</w:t></w:r><w:r><w:t>.</w:t></w:r></w:hyperlink>`) {
		t.Fatalf("internal hyperlink [6]. not split cleanly with superscript [6]:\n%s", got)
	}
	if !strings.Contains(got, `<w:hyperlink r:id="rId5"><w:r><w:t>https://example.com/[1]</w:t></w:r></w:hyperlink>`) {
		t.Fatalf("external hyperlink must stay untouched:\n%s", got)
	}
	if !strings.Contains(got, `<w:hyperlink w:anchor="_bm1"><w:r><w:t>[2]</w:t></w:r></w:hyperlink>`) {
		t.Fatalf("guarded 文献[2] inside internal hyperlink must stay non-superscript:\n%s", got)
	}
	if !strings.Contains(got, `<w:t>输人变量取值为  [7,8]</w:t>`) {
		t.Fatalf("math range 取值为 [7,8] must stay non-superscript:\n%s", got)
	}
	if !strings.Contains(got, `<w:vertAlign w:val="superscript"/></w:rPr><w:t>[9]</w:t>`) {
		t.Fatalf("unclosed field in H0 must not block H5 citation [9]:\n%s", got)
	}
}

func TestInlineSuperscriptsSkipRunsWithControlChildren(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="C1"><w:r><w:br/><w:t>正文①[1]含软换行</w:t></w:r></w:p>
    <w:p w14:paraId="C2"><w:r><w:tab/><w:t>正文②[2]含制表符</w:t></w:r></w:p>
    <w:p w14:paraId="C3"><w:r><w:sym w:font="Symbol" w:char="F0B7"/><w:t>正文③[3]含符号</w:t></w:r></w:p>
    <w:p w14:paraId="C4"><w:r><w:cr/><w:t>正文④[4]含回车</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:C1", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:C2", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:C3", Role: "body", Trusted: true, Index: 2},
		{NodeID: "p:C4", Role: "body", Trusted: true, Index: 3},
	}
	prof := &templateprofile.Profile{RulePack: templateprofile.RulePack{CitationStyle: "superscript_bracket"}}

	gotCircled, ch1 := ApplyInlineCircledNoteSuperscriptsInDocumentXML(doc, assigns)
	if ch1 != 0 || gotCircled != doc {
		t.Fatalf("circled superscript must skip runs with br/tab/sym/cr, changed=%d:\n%s", ch1, gotCircled)
	}
	gotBracket, ch2 := ApplyInlineBracketCitationSuperscriptsInDocumentXML(doc, prof, assigns)
	if ch2 != 0 || gotBracket != doc {
		t.Fatalf("bracket citation superscript must skip runs with br/tab/sym/cr, changed=%d:\n%s", ch2, gotBracket)
	}
	for _, marker := range []string{`<w:br/>`, `<w:tab/>`, `<w:sym `, `<w:cr/>`} {
		if !strings.Contains(gotBracket, marker) {
			t.Fatalf("expected control child %s preserved", marker)
		}
	}
}
