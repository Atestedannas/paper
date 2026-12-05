package templateprofile

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestTOCFieldCacheDoesNotPolluteTemplateHeadingConsensus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toc-cache.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>目录</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		`<w:p><w:hyperlink w:anchor="_Toc1"><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>2. 研究方法</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGEREF _Toc1</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>2. 研究方法</w:t></w:r></w:p>` +
		`</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	rule, blocked := ExecutableStyle(profile.Styles["heading_1"])
	if rule.FontEastAsia != "黑体" || rule.FontSizeHalfPt != "32" || len(blocked) != 0 {
		t.Errorf("Extract(TOC Song24 plus actual heading Hei32) = %+v blocked:%v, want actual heading 黑体32 without cache conflict", rule, blocked)
	}
	found := false
	for _, source := range profile.ExcludedSamples {
		found = found || source.Reason == "ooxml:toc_field_result"
	}
	if !found {
		t.Errorf("Extract(TOC field result) exclusions = %+v, want explicit field evidence diagnostic", profile.ExcludedSamples)
	}
}

func TestTemplateTOCFieldParagraphsFollowExplicitBoundaries(t *testing.T) {
	const begin = `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`
	const end = `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	const nested = `<w:p><w:hyperlink w:anchor="_Toc1"><w:r><w:t>2. 研究方法</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGEREF _Toc1</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	for _, tc := range []struct {
		name string
		xml  []string
		want map[int]string
	}{
		{"nested cached result", []string{begin, nested, end, nested}, map[int]string{1: "ooxml:toc_field_result"}},
		{"lowercase command with whitespace", []string{`<w:p><w:fldSimple w:instr="  toc \o &quot;1-3&quot; "><w:r><w:t>1. 目录内容</w:t></w:r></w:fldSimple></w:p>`, nested}, map[int]string{0: "ooxml:toc_field_result"}},
		{"different command prefix", []string{`<w:p><w:fldSimple w:instr="TOCX"><w:r><w:t>1. 正文标题</w:t></w:r></w:fldSimple></w:p>`}, map[int]string{}},
		{"missing command separator", []string{`<w:p><w:fldSimple w:instr="TOC\o &quot;1-3&quot;"><w:r><w:t>1. 未确定域</w:t></w:r></w:fldSimple></w:p>`}, map[int]string{}},
		{"mixed before result", []string{`<w:p><w:r><w:t>正文内容</w:t></w:r><w:fldSimple w:instr="TOC"><w:r><w:t>目录内容</w:t></w:r></w:fldSimple></w:p>`}, map[int]string{0: "conflict:mixed_toc_field_paragraph"}},
		{"rebound nonword prefix", []string{`<w:p xmlns:w="urn:not-word"><w:fldSimple w:instr="TOC"><w:r><w:t>1. 外来标签</w:t></w:r></w:fldSimple></w:p>`}, map[int]string{}},
		{"local word namespace alias", []string{`<z:p xmlns:z="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><z:fldSimple z:instr="TOC"><z:r><z:t>1. 目录内容</z:t></z:r></z:fldSimple></z:p>`}, map[int]string{0: "ooxml:toc_field_result"}},
		{"split instruction", []string{`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>T</w:instrText></w:r></w:p>`, `<w:p><w:r><w:instrText>OC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`, nested, end}, map[int]string{2: "ooxml:toc_field_result"}},
		{"unclosed TOC", []string{begin, nested}, map[int]string{1: "conflict:unclosed_toc_field"}},
		{"mixed result and body", []string{begin, `<w:p><w:r><w:t>目录内容</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t>正文内容</w:t></w:r></w:p>`}, map[int]string{1: "conflict:mixed_toc_field_paragraph"}},
		{"no separator", []string{`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC</w:instrText></w:r><w:r><w:t>未知边界内容</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`}, map[int]string{0: "conflict:toc_field_without_separator"}},
		{"body page reference", []string{nested}, map[int]string{}},
		{"bookmark name alone", []string{`<w:p><w:bookmarkStart w:name="_Toc1"/><w:r><w:t>1. 正文标题</w:t></w:r></w:p>`}, map[int]string{}},
		{"foreign field tags", []string{`<w:p xmlns:x="urn:not-word"><w:r><x:fldChar x:fldCharType="begin"/><x:instrText>TOC</x:instrText><x:fldChar x:fldCharType="separate"/><w:t>1. 正文标题</w:t><x:fldChar x:fldCharType="end"/></w:r></w:p>`}, map[int]string{}},
		{"simple TOC field", []string{`<w:p><w:fldSimple w:instr="TOC \o &quot;1-3&quot;"><w:r><w:t>1. 目录内容</w:t></w:r></w:fldSimple></w:p>`}, map[int]string{0: "ooxml:toc_field_result"}},
		{"simple body reference", []string{`<w:p><w:fldSimple w:instr="PAGEREF _Toc1"><w:r><w:t>1</w:t></w:r></w:fldSimple></w:p>`}, map[int]string{}},
		{"malformed result XML", []string{begin, `<w:p><w:r><w:t>损坏的缓存`}, map[int]string{1: "conflict:invalid_toc_field_xml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paras := make([]paragraph, len(tc.xml))
			for i, raw := range tc.xml {
				paras[i].XML = raw
			}
			if got := templateTOCFieldParagraphs(paras); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("templateTOCFieldParagraphs(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestExtractTOCFieldResultsCannotBecomeFormatRequirements(t *testing.T) {
	const toc = `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		`<w:p><w:r><w:t>正文采用五号宋体</w:t></w:r></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	const body = `<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>这是实际正文，目录缓存文本不代表当前格式要求。</w:t></w:r></w:p>`
	for _, tc := range []struct{ name, before, after string }{
		{"confirmed instruction section", `<w:p><w:r><w:t>参考文献的格式说明</w:t></w:r></w:p>`, body},
		{"placeholder note entry", `<w:p><w:r><w:t>【输入正文】</w:t></w:r></w:p><w:p><w:r><w:t>参考文献的格式说明</w:t></w:r></w:p>`, body},
		{"selected requirements scope", `<w:p><w:r><w:t>参考文献的格式说明</w:t></w:r></w:p>`, `<w:p><w:r><w:t>7-1.理工类毕业设计（论文）范本</w:t></w:r></w:p>` + body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "toc-guidance.docx")
			writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tc.before + toc + tc.after + `</w:body></w:document>`})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			got, blocked := ExecutableStyle(profile.Styles["body"])
			if got.FontSizeHalfPt != "24" || len(blocked) != 0 {
				t.Errorf("Extract(TOC cache in %s) body size=%q blocked=%v, want actual sample24 without cache-derived rules", tc.name, got.FontSizeHalfPt, blocked)
			}
		})
	}
}

func TestTOCRuleGuidanceClearsCacheWithoutChangingSourceSlots(t *testing.T) {
	const cache = `<w:p><w:fldSimple w:instr="TOC"><w:r><w:t>正文采用五号宋体</w:t></w:r></w:fldSimple></w:p>`
	paras := []paragraph{
		{Text: "参考文献的格式说明", XML: `<w:p><w:r><w:t>参考文献的格式说明</w:t></w:r></w:p>`},
		{Text: "正文采用五号宋体", XML: cache, InstructionText: "正文采用五号宋体", BlankLineAnnotation: true, InTable: true},
		{Text: "正文示例开始", XML: `<w:p><w:r><w:t>正文示例开始</w:t></w:r></w:p>`},
	}
	original := append([]paragraph(nil), paras...)
	got := templateRuleGuidanceParagraphs(paras)
	if len(got) != len(paras) || !reflect.DeepEqual(got[0], paras[0]) || !reflect.DeepEqual(got[2], paras[2]) || !reflect.DeepEqual(got[1], paragraph{InTable: true}) {
		t.Errorf("templateRuleGuidanceParagraphs() = %+v, want unchanged slots with cache content cleared", got)
	}
	if !reflect.DeepEqual(paras, original) {
		t.Error("guidance filtering mutated original template paragraphs")
	}
}

func TestExtractCompleteTOCWithExactStyleRetainsSameLevelDirectSample(t *testing.T) {
	for _, tc := range []struct{ name, before string }{
		{"ordinary cache", ""},
		{"after guidance heading", `<w:p><w:r><w:t>参考文献的格式说明</w:t></w:r></w:p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "toc-direct.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tc.before +
					`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
					`<w:p><w:pPr><w:pStyle w:val="ExactTOC2"/><w:ind w:leftChars="240"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="21"/></w:rPr><w:t>1.1 缓存条目</w:t></w:r></w:p>` +
					`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`,
				"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="ExactTOC2"><w:name w:val="toc 2"/><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:style></w:styles>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			got, blocked := ExecutableStyle(profile.Styles["toc_entry_2"])
			if got.FontEastAsia != "黑体" || got.FontSizeHalfPt != "21" || got.LeftChars != "240" || len(blocked) != 0 {
				t.Errorf("Extract(exact TOC2 cached sample) = %+v blocked:%v, want same-level direct 黑体21/leftChars240", got, blocked)
			}
			if _, exists := profile.Styles["heading_2"]; exists {
				t.Error("TOC2 result contaminated heading_2 samples")
			}
		})
	}
}

func TestExtractTOCCacheCannotChangeCoverOrBodyState(t *testing.T) {
	para := func(text string) string {
		return `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	for _, tc := range []struct{ name, before, cached, after, role, want string }{
		{"cache cannot consume pending cover title", para("题目"), "目录缓存条目", para("山地水文模型的分析与研究"), "cover_title", "山地水文模型的分析与研究"},
		{"cached label cannot move actual body into cover", para("1 绪论") + para("这是第一段实际正文，必须保留正文身份。"), "题目", para("这是第二段实际正文，也必须保留正文身份。"), "body", "这是第二段实际正文，也必须保留正文身份。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "toc-state.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tc.before +
					`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
					`<w:p><w:pPr><w:pStyle w:val="ExactTOC2"/></w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>` + tc.cached + `</w:t></w:r></w:p>` +
					`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` + tc.after + `</w:body></w:document>`,
				"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="ExactTOC2"><w:name w:val="toc 2"/><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:style></w:styles>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, source := range profile.Styles[tc.role].Sources {
				if source.Text == tc.want {
					found = true
				}
			}
			if !found {
				t.Errorf("Extract(cache text=%q) %s sources=%+v, want actual following paragraph %q", tc.cached, tc.role, profile.Styles[tc.role].Sources, tc.want)
			}
			if profile.Styles["toc_entry_2"].SampleCount != 1 {
				t.Errorf("TOC sample count=%d, want exact cached sample retained", profile.Styles["toc_entry_2"].SampleCount)
			}
		})
	}
}

func TestExtractTOCCacheCannotResolveConflictingStyleIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toc-conflicting-identity.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:fldSimple w:instr="TOC"><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>1.1 目录缓存</w:t></w:r></w:fldSimple></w:p></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 2"/><w:rPr><w:sz w:val="24"/></w:rPr></w:style></w:styles>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"toc_entry", "toc_entry_2", "heading_2"} {
		if rule, exists := profile.Styles[role]; exists {
			t.Errorf("Extract(conflicting TOC1/nameTOC2 identity) produced %s size=%s samples=%d, want unresolved identity withheld", role, rule.FontSizeHalfPt, rule.SampleCount)
		}
	}
}
