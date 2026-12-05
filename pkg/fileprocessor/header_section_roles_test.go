package fileprocessor

import (
	"strings"
	"testing"
)

func headerRoleTestSection(title, refs string, outline bool) string {
	properties := ""
	if outline {
		properties = `<w:pPr><w:outlineLvl w:val="0"/></w:pPr>`
	}
	return `<w:p>` + properties + `<w:r><w:t>` + title + `</w:t></w:r></w:p><w:p><w:pPr><w:sectPr>` + refs + `</w:sectPr></w:pPr></w:p>`
}

func TestTemplateMainBodyHeaderSkipsFrontMatterLists(t *testing.T) {
	ref := func(id string) string { return `<w:headerReference w:type="default" r:id="` + id + `"/>` }
	template := headerRoleTestSection("封面", ref("cover"), false) +
		headerRoleTestSection("目录", ref("toc"), false) +
		headerRoleTestSection("插图清单", ref("figures"), false) +
		headerRoleTestSection("附表清单", ref("tables"), false) +
		headerRoleTestSection("符号和缩略语说明", ref("symbols"), false) +
		headerRoleTestSection("【说明：正文第1章应以奇数页开始，请删除此说明】", ref("blank"), false) +
		headerRoleTestSection("第1章 引言", ref("body"), true)
	output := headerRoleTestSection("封面", "", false) + headerRoleTestSection("目录", "", false) + headerRoleTestSection("绪论", "", true)
	roles := map[string]strictSectionRole{}
	for id, title := range map[string]string{"toc": "目录", "figures": "插图清单", "tables": "附表清单", "symbols": "符号和缩略语说明", "body": "第1章 引言"} {
		roles[id] = classifyTemplateHeaderRole(title)
	}
	got := mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(output, template, roles)
	if len(got) != 3 || len(got[2]) != 1 || got[2][0] != ref("body") {
		t.Errorf("mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(frontmatter lists) = %v, want final body ref %s", got, ref("body"))
	}
}

func TestProvenBodyStartDoesNotConsumeMissingAbstractSection(t *testing.T) {
	ref := func(id string) string { return `<w:headerReference w:type="default" r:id="` + id + `"/>` }
	template := headerRoleTestSection("封面", ref("cover"), false) +
		headerRoleTestSection("摘要", ref("abstract"), false) +
		headerRoleTestSection("目录", ref("toc"), false) +
		headerRoleTestSection("第1章 引言", ref("body"), true)
	output := headerRoleTestSection("封面", "", false) +
		headerRoleTestSection("致谢", "", false) +
		headerRoleTestSection("绪论", "", true) +
		headerRoleTestSection("控制策略", "", true) +
		headerRoleTestSection("这里是正文的续节，没有独立章标题。", "", false)
	got := mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(output, template, map[string]strictSectionRole{"body": strictSectionBody, "abstract": strictSectionAbstractCN})
	for _, i := range []int{2, 3, 4} {
		if len(got) <= i || len(got[i]) != 1 || got[i][0] != ref("body") {
			t.Errorf("mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(no standalone TOC), section %d = %v, want body ref %s", i, got, ref("body"))
		}
	}
}

func TestBodyHeaderCandidateDoesNotComeFromUnrelatedFrontMatter(t *testing.T) {
	ref := func(id string) string { return `<w:headerReference w:type="default" r:id="` + id + `"/>` }
	template := headerRoleTestSection("封面", ref("cover-masthead"), false) +
		headerRoleTestSection("目录", ref("toc"), false) +
		headerRoleTestSection("第1章 引言", ref("body-masthead"), true)
	output := headerRoleTestSection("封面", "", false) + headerRoleTestSection("目录", "", false) + headerRoleTestSection("绪论", "", true)
	got := mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(output, template, map[string]strictSectionRole{"cover-masthead": strictSectionBody, "body-masthead": strictSectionBody})
	if len(got) != 3 || len(got[2]) != 1 || !strings.Contains(got[2][0], `r:id="body-masthead"`) {
		t.Errorf("mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(fixed mastheads) = %v, want actual body section masthead", got)
	}
}

func TestStrictSectionBodyStartRequiresOpeningHeadingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, fragment string
		want           bool
	}{
		{name: "real unnumbered chapter", fragment: headerRoleTestSection("控制策略", "", true), want: true},
		{name: "numbered chapter", fragment: headerRoleTestSection("第1章 引言", "", false), want: true},
		{name: "numbered English chapter", fragment: headerRoleTestSection("1 Introduction", "", false), want: true},
		{name: "chapter researching abstracts", fragment: headerRoleTestSection("第1章 摘要分析方法", "", false), want: true},
		{name: "copied outline on abstract", fragment: headerRoleTestSection("摘要", "", true)},
		{name: "copied outline on list", fragment: headerRoleTestSection("插图清单", "", true)},
		{name: "copied outline on references", fragment: headerRoleTestSection("参考文献", "", true)},
		{name: "copied outline on appendix", fragment: headerRoleTestSection("附录A 实验结果", "", true)},
		{name: "copied outline on declaration", fragment: headerRoleTestSection("学位论文原创性声明", "", true)},
		{name: "copied outline on taskbook", fragment: headerRoleTestSection("本科论文任务书", "", true)},
		{name: "numbered prose", fragment: headerRoleTestSection("第1章阐述了系统的背景。", "", false)},
		{name: "instruction mentions chapter", fragment: headerRoleTestSection("【说明：正文第1章应以奇数页开始，请删除此说明】", "", false)},
		{name: "later heading is not section start", fragment: headerRoleTestSection("这里仍为前言。", "", false) + headerRoleTestSection("绪论", "", true)},
		{name: "revision outline is not active", fragment: `<w:p><w:pPr><w:pPrChange><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:pPrChange></w:pPr><w:r><w:t>控制策略</w:t></w:r></w:p>`},
		{name: "TC instruction is not a revision", fragment: `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>绪论</w:t></w:r><w:r><w:instrText> TC "绪论" </w:instrText></w:r></w:p>`, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := strictSectionStartsBody(tc.fragment); got != tc.want {
				t.Errorf("strictSectionStartsBody(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestFrontMatterListsSelectTheirOwnTemplateHeaders(t *testing.T) {
	ref := func(id string) string { return `<w:headerReference w:type="default" r:id="` + id + `"/>` }
	template := headerRoleTestSection("封面", ref("cover"), false)
	for _, title := range []string{"插图清单", "附表清单", "符号说明", "缩略语表", "符号和缩略语说明"} {
		template += headerRoleTestSection(title, ref(title), false)
	}
	template += headerRoleTestSection("第1章 引言", ref("body"), true)
	for _, tc := range []struct{ title, templateTitle string }{
		{"图目录", "插图清单"},
		{"List of Tables", "附表清单"},
		{"符号说明", "符号说明"},
		{"List of Abbreviations", "缩略语表"},
		{"符号与缩略语说明", "符号和缩略语说明"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			output := headerRoleTestSection("封面", "", false) + headerRoleTestSection(tc.title, "", false)
			got := mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(output, template, nil)
			if len(got) != 2 || len(got[1]) != 1 || got[1][0] != ref(tc.templateTitle) {
				t.Errorf("mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(%q) = %v, want own list header %s", tc.title, got, ref(tc.templateTitle))
			}
		})
	}
}

func TestMissingFrontMatterListTemplateKeepsStudentSlots(t *testing.T) {
	studentRef := `<w:headerReference w:type="default" r:id="student-tables"/>`
	template := headerRoleTestSection("封面", "", false) + headerRoleTestSection("插图清单", `<w:headerReference w:type="default" r:id="figures"/>`, false)
	output := headerRoleTestSection("封面", "", false) + headerRoleTestSection("附表清单", studentRef, false)
	sections := describeStrictSections(output)
	selected := mapTemplateSectionHeaderFooterRefsWithVisibleHeaders(output, template, nil)
	got, required, retained, _ := mergeSectionHeaderFooterRefsPerSlot(nil, sections, selected)
	if len(got) != 2 || len(got[1]) != 1 || got[1][0] != studentRef || len(required) != 0 || !retained["student-tables"] {
		t.Errorf("mergeSectionHeaderFooterRefsPerSlot(missing table-list template) = refs:%v required:%v retained:%v, want original student slot only", got, required, retained)
	}
}

func TestStylelessTemplateChapterHeaderUsesUnambiguousTargetStyle(t *testing.T) {
	template := headerRoleTestSection("封面", "", false) + headerRoleTestSection("第1章 引言", "", false)
	output := headerRoleTestSection("封面", "", false) + headerRoleTestSection("绪论", "", true)
	for _, tc := range []struct {
		name, output string
		observed     map[string]string
		want         string
	}{
		{name: "one proven target style", output: output, observed: map[string]string{"绪论": "1"}, want: "1"},
		{name: "no observed style", output: output},
		{name: "conflicting target styles", output: output + headerRoleTestSection("控制策略", "", true), observed: map[string]string{"绪论": "1", "控制策略": `"Custom Chapter"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samples := map[string]string{}
			supplementTemplateChapterHeaderSamples(samples, tc.observed, template, tc.output)
			if got := samples["第1章 引言"]; got != tc.want {
				t.Errorf("supplementTemplateChapterHeaderSamples(%s) = %q, want %q", tc.name, got, tc.want)
			}
			fixed := `<w:hdr><w:p><w:r><w:t>某大学学位论文</w:t></w:r></w:p></w:hdr>`
			if got := materializeRunningHeaderStyleRef(fixed, samples); got != fixed {
				t.Errorf("materializeRunningHeaderStyleRef(fixed masthead, %s) = %s, want unchanged %s", tc.name, got, fixed)
			}
		})
	}
}
