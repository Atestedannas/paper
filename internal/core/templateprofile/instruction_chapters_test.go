package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFrontmatterProseDoesNotRestartAbstractSection(t *testing.T) {
	for _, text := range []string{
		"摘要是论文内容的总结概括，应具有独立性和自明性。",
		"摘要中不宜使用公式、图表和非公知公用的符号。",
		"中文摘要部分的标题为“摘要”，用黑体三号字。",
		"关键词与摘要内容同页间隔一行，用小四号宋体。",
		"中文摘要方法的研究",
	} {
		if got := classifyParagraph(text); got != "" {
			t.Errorf("classifyParagraph(%q) = %q, want no standalone front matter role", text, got)
		}
	}
}

func TestTemplateInstructionChapterBoundaries(t *testing.T) {
	paras := []paragraph{
		{Text: "第1章 研究背景"}, {Text: "这是完整论文的正文，讨论排版软件的研究背景。"},
		{Text: "第2章 内容要素"}, {Text: "2.5 摘要和关键词"},
		{Text: "摘要正文采用小四号宋体，两端对齐。"},
		{Text: "第3章 撰写要求"}, {Text: "正文采用小四号宋体，固定行距20磅。"},
		{Text: "第4章 结果分析"}, {Text: "本文根据字体实验的对照结果进行了分析。"},
	}
	excluded, _ := templateInstructionParagraphs(paras)
	for i := range paras {
		want := i >= 2 && i < 7
		if got := excluded[i]; got != want {
			t.Errorf("templateInstructionParagraphs[%d](%q) = %v, want %v", i, paras[i].Text, got, want)
		}
	}
	var got strings.Builder
	for _, p := range confirmedInstructionGuidance(paras) {
		got.WriteString(p.Text)
	}
	if !strings.Contains(got.String(), "摘要正文采用") || !strings.Contains(got.String(), "正文采用") || strings.Contains(got.String(), "对照结果") {
		t.Errorf("confirmedInstructionGuidance(chapters) = %q, want only explicit guide chapters", got.String())
	}
	plain := []paragraph{{Text: "第2章 内容要素"}, {Text: "这些内容要素来自访谈的文本分析，没有任何格式规范。"}}
	if got, _ := templateInstructionParagraphs(plain); len(got) != 0 {
		t.Errorf("templateInstructionParagraphs(chapter without formatting evidence) = %v, want no excluded sample", got)
	}
}

func TestExtractKeepsNormativeChaptersOutOfAbstractAndBody(t *testing.T) {
	para := func(text, size string) string {
		return `<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="` + size + `"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	path := filepath.Join(t.TempDir(), "instruction-chapters.docx")
	doc := para("摘要", "30") + para("这是实际的中文摘要正文，研究过程和主要结论均在此概括。", "24") + para("关键词：规范；测量", "24") +
		para("第1章 引言", "32") + para("这是原生正文格式样例，其中的普通论述应保留为正文证据。", "24") +
		para("第2章 内容要素", "32") + para("2.5 摘要和关键词", "28") +
		para("摘要是论文内容的总结概括，应具有独立性和自明性。", "28") +
		para("摘要正文采用小四号宋体，两端对齐。", "28") +
		para("第3章 撰写要求", "32") + para("正文采用小四号宋体，两端对齐。", "28") +
		para("第4章 结果分析", "32") + para("这是真正结果章节的正文，需要保留其直接格式作为独立样例。", "24")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document><w:body>` + doc + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(%q) error = %v", path, err)
	}
	for key, count := range map[string]int{"abstract_body": 1, "body": 2} {
		style := profile.Styles[key]
		if style.SampleCount != count || style.FontSizeHalfPt != "24" {
			t.Errorf("Extract(instruction chapters).Styles[%q] = count:%d size:%q, want %d/24", key, style.SampleCount, style.FontSizeHalfPt, count)
		}
	}
}

func TestInstructionChapterDoesNotExcludeResearchAboutFormatting(t *testing.T) {
	paras := []paragraph{{Text: "第2章 内容要素"}, {Text: "本章分析字号变化对摘要识别性能的影响。"}}
	if got, _ := templateInstructionParagraphs(paras); len(got) != 0 {
		t.Errorf("templateInstructionParagraphs(format research) = %v, want no excluded research paragraph", got)
	}
	if got := confirmedInstructionGuidance(paras); len(got) != 0 {
		t.Errorf("confirmedInstructionGuidance(format research) = %v, want no requirements", got)
	}
}

func TestTeachingHeadingEndsBothInstructionPaths(t *testing.T) {
	for _, heading := range []string{"排版说明", "第2章 格式要求"} {
		for _, identity := range []bool{false, true} {
			paras := []paragraph{}
			if identity {
				paras = append(paras, paragraph{Text: "Your abstract Your abstract Your abstract 关键词1"})
			}
			start := len(paras)
			paras = append(paras, paragraph{Text: heading}, paragraph{Text: "正文字体用宋体小四号。"}, paragraph{Text: "一级标题（黑体小3，居中）"}, paragraph{Text: "这是实际的正文样例，不能因为之前的排版说明被剔除。"})
			excluded, _ := templateInstructionParagraphs(paras)
			if !excluded[start+1] || excluded[start+2] || excluded[start+3] {
				t.Errorf("templateInstructionParagraphs(%q, template=%v) = %v, want requirement excluded and following teaching heading/body retained", heading, identity, excluded)
			}
			for _, p := range confirmedInstructionGuidance(paras) {
				if p.Text == paras[start+2].Text || p.Text == paras[start+3].Text {
					t.Errorf("confirmedInstructionGuidance(%q, template=%v) includes %q, want stop before actual sample", heading, identity, p.Text)
				}
			}
		}
	}
}

func TestInstructionGuideIdentityIsScopedForwardToGuideChapters(t *testing.T) {
	identity := paragraph{Text: "本《撰写模板》具有工具书的性质，提供论文撰写建议。"}
	research := []paragraph{{Text: "第2章 内容要素"}, {Text: "本章分析字号变化对摘要识别性能的影响。"}}
	for _, boundary := range []string{"一级标题（黑体小3，顶格）", "摘要", "第1章 引言", "第4章 结果分析", "参考文献", "致谢", "附录A 数据"} {
		paras := append([]paragraph{identity, {Text: boundary}}, research...)
		if got := templateInstructionChapterParagraphs(paras); len(got) != 0 {
			t.Errorf("templateInstructionChapterParagraphs(identity then %q) = %v, want no identity carried into research", boundary, got)
		}
	}
	paras := append(append([]paragraph{}, research...), identity)
	if got := templateInstructionChapterParagraphs(paras); len(got) != 0 {
		t.Errorf("templateInstructionChapterParagraphs(identity after research) = %v, want no retrospective authority", got)
	}
}
