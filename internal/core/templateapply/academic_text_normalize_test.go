package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNormalizeAcademicTextMicroNormalization(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="H2"><w:r><w:t>2.1.研究背景</w:t></w:r></w:p>
    <w:p w14:paraId="H3"><w:r><w:t>2.1.1　　关键问题</w:t></w:r></w:p>
    <w:p w14:paraId="KWCN"><w:r><w:t>关键词:深度学习、格式检查，自动化。</w:t></w:r></w:p>
    <w:p w14:paraId="KWEN"><w:r><w:t>Key words：Deep Learning，Format Check；NLP.</w:t></w:r></w:p>
    <w:p w14:paraId="R1"><w:r><w:t>【1】张三，李四。基于《中国科学，辑》的研究（2024）[EB/OL]。http://example.edu/a_b?x=1&amp;y=2</w:t></w:r></w:p>
    <w:p w14:paraId="R2"><w:r><w:t>[2].Wang A. Method[J]. Journal, 2023.</w:t></w:r></w:p>
  </w:body>
</w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:H2", Role: "heading_2", Index: 0, Trusted: true},
		{NodeID: "p:H3", Role: "heading_3", Index: 1, Trusted: true},
		{NodeID: "p:KWCN", Role: "keywords_cn", Index: 2, Trusted: true},
		{NodeID: "p:KWEN", Role: "keywords_en", Index: 3, Trusted: true},
		{NodeID: "p:R1", Role: "references", Index: 4, Trusted: true},
		{NodeID: "p:R2", Role: "references", Index: 5, Trusted: true},
	}

	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			KeywordSeparatorCN: "；",
			KeywordSeparatorEN: ",  ",
		},
	}

	got, rewrites := NormalizeAcademicTextInDocumentXML(doc, profile, assignments)
	if len(rewrites) != 6 {
		t.Fatalf("rewrites = %d, want 6: %+v", len(rewrites), rewrites)
	}

	for _, want := range []string{
		"2.1 研究背景",
		"2.1.1 关键问题",
		"关键词：深度学习；格式检查；自动化",
		"Key words: Deep Learning,  Format Check,  NLP",
		"[1] 张三,李四.基于《中国科学，辑》的研究(2024)[EB/OL].http://example.edu/a_b?x=1&amp;y=2",
		"[2] Wang A. Method[J]. Journal, 2023.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing expected normalized text %q in:\n%s", want, got)
		}
	}

	// 幂等验证
	if _, again := NormalizeAcademicTextInDocumentXML(got, profile, assignments); len(again) != 0 {
		t.Fatalf("expected 0 rewrites on second pass, got %+v", again)
	}
}

func TestNormalizeReferencePreservesPublisherColonAndPreserveCNMode(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="R3"><w:r><w:t>【3】王明. 论文写作[M]. 北京：清华大学出版社，2020。</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{{NodeID: "p:R3", Role: "references", Index: 0, Trusted: true}}

	// 默认模式：保护「北京：清华大学出版社」中的全角冒号，其余标点按 GB/T 7714 半角化
	gotDefault, _ := NormalizeAcademicTextInDocumentXML(doc, &templateprofile.Profile{}, assigns)
	if !strings.Contains(gotDefault, "[3] 王明. 论文写作[M]. 北京：清华大学出版社,2020.") {
		t.Fatalf("expected publisher fullwidth colon preserved in default mode, got:\n%s", gotDefault)
	}

	// preserve_cn 模式：含中文参考文献仅规范行首序号，保留正文全角逗号与句号
	preserveProfile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{ReferencePunctuationMode: "preserve_cn"},
	}
	gotPreserve, _ := NormalizeAcademicTextInDocumentXML(doc, preserveProfile, assigns)
	if !strings.Contains(gotPreserve, "[3] 王明. 论文写作[M]. 北京：清华大学出版社，2020。") {
		t.Fatalf("expected preserve_cn to keep Chinese fullwidth punctuation, got:\n%s", gotPreserve)
	}
}

func TestNormalizeKeywordsPreservesValidColonSpacing(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="K1"><w:r><w:t>关键词： 深度学习；格式检查</w:t></w:r></w:p>
    <w:p w14:paraId="K2"><w:r><w:t>Keywords:Deep Learning,  Format Check</w:t></w:r></w:p>
    <w:p w14:paraId="K3"><w:r><w:t>关键词： 深度学习、格式检查</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:K1", Role: "keywords_cn", Index: 0, Trusted: true},
		{NodeID: "p:K2", Role: "keywords_en", Index: 1, Trusted: true},
		{NodeID: "p:K3", Role: "keywords_cn", Index: 2, Trusted: true},
	}
	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			KeywordSeparatorCN: "；",
			KeywordSeparatorEN: ",  ",
		},
	}

	got, rewrites := NormalizeAcademicTextInDocumentXML(doc, profile, assigns)
	if len(rewrites) != 1 {
		t.Fatalf("expected only K3 rewritten, got %d: %+v", len(rewrites), rewrites)
	}
	if !strings.Contains(got, "关键词： 深度学习；格式检查") {
		t.Fatalf("expected K1 kept and K3 preserving colon+space prefix:\n%s", got)
	}
	if !strings.Contains(got, "Keywords:Deep Learning,  Format Check") {
		t.Fatalf("expected K2 kept verbatim:\n%s", got)
	}
	if strings.Count(got, "关键词： 深度学习；格式检查") != 2 {
		t.Fatalf("expected both K1 and K3 to equal '关键词： 深度学习；格式检查':\n%s", got)
	}
}

func TestNormalizeKeywordsMixedSeparatorsSpacesBoldLabelAndTemplateFollow(t *testing.T) {
	// 1. 加粗“关键词：”前缀 + 混用空格/全角空格/顿号/逗号，含英文短语 Spring Boot 不应被误切
	boldDoc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="B1"><w:r><w:rPr><w:b/></w:rPr><w:t>关键词：</w:t></w:r><w:r><w:t>Spring Boot 深度学习、格式检查，自动化。</w:t></w:r></w:p>
    <w:p w14:paraId="B2"><w:r><w:rPr><w:b/></w:rPr><w:t>KEY WORDS: </w:t></w:r><w:r><w:t>Deep Learning  Format Check，NLP.</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:B1", Role: "keywords_cn", Index: 0, Trusted: true},
		{NodeID: "p:B2", Role: "keywords_en", Index: 1, Trusted: true},
	}

	// 模板要求中文用两个半角空格分隔、英文用 "; " 分隔（验证纯空白分隔符不被 TrimSpace 丢弃）
	spaceProfile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			KeywordSeparatorCN: "  ",
			KeywordSeparatorEN: "; ",
		},
	}
	gotSpace, rewrites := NormalizeAcademicTextInDocumentXML(boldDoc, spaceProfile, assigns)
	if len(rewrites) != 2 {
		t.Fatalf("expected 2 rewrites, got %d: %+v", len(rewrites), rewrites)
	}
	if !strings.Contains(gotSpace, `<w:r><w:rPr><w:b/></w:rPr><w:t>关键词：</w:t></w:r>`) {
		t.Fatalf("bold Chinese keyword label run must remain intact:\n%s", gotSpace)
	}
	if !strings.Contains(gotSpace, `Spring Boot  深度学习  格式检查  自动化`) {
		t.Fatalf("expected mixed separators split into spaces keeping 'Spring Boot' intact:\n%s", gotSpace)
	}
	if !strings.Contains(gotSpace, `<w:r><w:rPr><w:b/></w:rPr><w:t>KEY WORDS: </w:t></w:r>`) {
		t.Fatalf("bold English keyword label and casing must remain intact:\n%s", gotSpace)
	}
	if !strings.Contains(gotSpace, `Deep Learning; Format Check; NLP`) {
		t.Fatalf("expected English double-space and fullwidth comma normalized to '; ':\n%s", gotSpace)
	}

	// 2. 模板未指定分隔符时：原稿合法一致的顿号/半角冒号原样保留，混用时按出现频次（相等按学术优先顺序 ； > ， > 、）统一
	keepDoc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="U1"><w:r><w:t>关键词: 深度学习、格式检查、自动化</w:t></w:r></w:p>
    <w:p w14:paraId="U2"><w:r><w:t>关键词：深度学习、格式检查、系统，自动化</w:t></w:r></w:p>
  </w:body>
</w:document>`
	keepAssigns := []roleclassify.Assignment{
		{NodeID: "p:U1", Role: "keywords_cn", Index: 0, Trusted: true},
		{NodeID: "p:U2", Role: "keywords_cn", Index: 1, Trusted: true},
	}
	gotKeep, keepRewrites := NormalizeAcademicTextInDocumentXML(keepDoc, &templateprofile.Profile{}, keepAssigns)
	if len(keepRewrites) != 1 {
		t.Fatalf("expected only mixed U2 rewritten, got %d: %+v", len(keepRewrites), keepRewrites)
	}
	if !strings.Contains(gotKeep, `关键词: 深度学习、格式检查、自动化`) {
		t.Fatalf("consistent U1 colon and '、' should stay untouched:\n%s", gotKeep)
	}
	if !strings.Contains(gotKeep, `关键词：深度学习、格式检查、系统、自动化`) {
		t.Fatalf("mixed U2 should unify to majority '、':\n%s", gotKeep)
	}
}

func TestNormalizeKeywordsTemplateLabelsAndVariants(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="L1"><w:r><w:t>关 键 词：深度学习、格式检查</w:t></w:r></w:p>
    <w:p w14:paraId="L2"><w:r><w:t>Keyword: Deep Learning; NLP.</w:t></w:r></w:p>
    <w:p w14:paraId="L3"><w:r><w:t>关键词 深度学习、格式检查</w:t></w:r></w:p>
    <w:p w14:paraId="L4"><w:r><w:t>关键词 数量一般为3至5个</w:t></w:r></w:p>
    <w:p w14:paraId="L5"><w:r><w:t>Keywords are separated by semicolons</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:L1", Role: "keywords_cn", Index: 0, Trusted: true},
		{NodeID: "p:L2", Role: "keywords_en", Index: 1, Trusted: true},
		{NodeID: "p:L3", Role: "keywords_cn", Index: 2, Trusted: true},
		{NodeID: "p:L4", Role: "keywords_cn", Index: 3, Trusted: true},
		{NodeID: "p:L5", Role: "keywords_en", Index: 4, Trusted: true},
	}

	// 1. 模板显式指定 KeywordLabelCN/EN 与分隔符时按模板规范输出，且不误改讨论词/语法词开头
	withLabel := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			KeywordLabelCN:     "关键字",
			KeywordSeparatorCN: "；",
			KeywordLabelEN:     "KEY WORDS",
			KeywordSeparatorEN: ", ",
		},
	}
	got, rewrites := NormalizeAcademicTextInDocumentXML(doc, withLabel, assigns)
	if len(rewrites) != 3 {
		t.Fatalf("expected 3 rewrites (L1/L2/L3), got %d: %+v", len(rewrites), rewrites)
	}
	for _, want := range []string{
		"关键字：深度学习；格式检查",
		"KEY WORDS: Deep Learning, NLP",
		"关键词 数量一般为3至5个",
		"Keywords are separated by semicolons",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "关键字：深度学习；格式检查") != 2 {
		t.Errorf("expected both L1 and L3 normalized to template label+separator:\n%s", got)
	}
	// 幂等验证
	if _, again := NormalizeAcademicTextInDocumentXML(got, withLabel, assigns); len(again) != 0 {
		t.Fatalf("expected 0 rewrites on second pass, got %+v", again)
	}

	// 2. 模板未指定标签与分隔符时，无冒号合法写法不强行补冒号
	gotNoLabel, noLabelRewrites := NormalizeAcademicTextInDocumentXML(doc, &templateprofile.Profile{}, assigns)
	for _, nr := range noLabelRewrites {
		if strings.Contains(nr.Before, "关键词 深度学习") {
			t.Fatalf("should not force colon on spaced CN keywords when template omits label/sep: %+v", nr)
		}
	}
	if !strings.Contains(gotNoLabel, "关键词 深度学习、格式检查") {
		t.Fatalf("expected spaced CN keywords unchanged:\n%s", gotNoLabel)
	}
}

func TestNormalizeReferenceFullwidthDotBracketsAndEnglishPunctSpacing(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="RF1"><w:r><w:t>[14] Liao X ,Zhang Y ,Xu J , et al.A Narrative Review［J］.Sedimentology, 1975, 2(3): 311-386．</w:t></w:r></w:p>
    <w:p w14:paraId="RF2"><w:r><w:t>[15] 王明. 论文写作［M］. 北京：清华大学出版社，2020． http://example.com/a,b?x=1</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:RF1", Role: "references", Index: 0, Trusted: true},
		{NodeID: "p:RF2", Role: "references", Index: 1, Trusted: true},
	}
	got, rewrites := NormalizeAcademicTextInDocumentXML(doc, &templateprofile.Profile{}, assigns)
	if len(rewrites) != 2 {
		t.Fatalf("expected 2 rewrites, got %d: %+v", len(rewrites), rewrites)
	}
	want1 := `[14] Liao X, Zhang Y, Xu J, et al. A Narrative Review[J]. Sedimentology, 1975, 2(3): 311-386.`
	want2 := `[15] 王明. 论文写作[M]. 北京：清华大学出版社,2020. http://example.com/a,b?x=1`
	if !strings.Contains(got, want1) {
		t.Errorf("missing %q in:\n%s", want1, got)
	}
	if !strings.Contains(got, want2) {
		t.Errorf("missing %q in:\n%s", want2, got)
	}
	if _, again := NormalizeAcademicTextInDocumentXML(got, &templateprofile.Profile{}, assigns); len(again) != 0 {
		t.Fatalf("expected 0 rewrites on second pass, got %+v", again)
	}
}

func TestNormalizeReferenceENYearIssueSpacingAndDOIProtection(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="E1"><w:r><w:t>[14] Liao X ,Zhang Y ,Xu J , et al.A Narrative Review[J].Biomedicines,2025,13(2):473-473.</w:t></w:r></w:p>
    <w:p w14:paraId="C1"><w:r><w:t>[9] 张丛笑，章华米. 糖尿病知识研究[J]. 中国慢性病预防与控制,2016,24(01):35-37.DOI:10.16386/j.cjpccd.issn.1004-6194.2016.01.010.</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:E1", Role: "references", Index: 0, Trusted: true},
		{NodeID: "p:C1", Role: "references", Index: 1, Trusted: true},
	}
	got, rewrites := NormalizeAcademicTextInDocumentXML(doc, &templateprofile.Profile{}, assigns)
	if len(rewrites) != 2 {
		t.Fatalf("expected 2 rewrites, got %d: %+v", len(rewrites), rewrites)
	}
	wantEN := `[14] Liao X, Zhang Y, Xu J, et al. A Narrative Review[J]. Biomedicines, 2025, 13(2):473-473.`
	wantCN := `DOI:10.16386/j.cjpccd.issn.1004-6194.2016.01.010.`
	if !strings.Contains(got, wantEN) {
		t.Errorf("missing %q in:\n%s", wantEN, got)
	}
	if !strings.Contains(got, wantCN) {
		t.Errorf("DOI was altered, missing %q in:\n%s", wantCN, got)
	}
}

func TestNormalizeReferenceCollapsesDuplicateSemicolonAndComma(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">
  <w:body>
    <w:p w14:paraId="D1"><w:r><w:t>[6] 廖艳. 探究老年2型糖尿病的自我管理水平提升的研究进展[C]//重庆市健康促进与健康教育学会. 临床医学健康与传播学术研讨会论文集(第四册). 广西壮族自治区南溪山医院;;2025:285-288.</w:t></w:r></w:p>
    <w:p w14:paraId="D2"><w:r><w:t>[7] 张三,,李四. 标题[J]. 期刊,2024. http://example.com/a;;b</w:t></w:r></w:p>
  </w:body>
</w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "p:D1", Role: "references", Index: 0, Trusted: true},
		{NodeID: "p:D2", Role: "references", Index: 1, Trusted: true},
	}
	got, rewrites := NormalizeAcademicTextInDocumentXML(doc, &templateprofile.Profile{}, assigns)
	if len(rewrites) != 2 {
		t.Fatalf("expected 2 rewrites, got %d: %+v", len(rewrites), rewrites)
	}
	for _, want := range []string{`[C]//重庆市健康促进与健康教育学会`, `广西壮族自治区南溪山医院;2025:285-288.`, `张三,李四.`, `http://example.com/a;;b`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if _, again := NormalizeAcademicTextInDocumentXML(got, &templateprofile.Profile{}, assigns); len(again) != 0 {
		t.Fatalf("expected 0 rewrites on second pass, got %+v", again)
	}
}
