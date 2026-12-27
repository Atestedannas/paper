package templatefiller

import "testing"

func TestParseCoverLineIntoFieldsHandlesChineseLabels(t *testing.T) {
	var fields CoverFields
	lines := []string{
		"题目：基于Spring Boot的校园管理系统",
		"副标题：——以重庆工程学院为例",
		"学院：软件学院",
		"专业：软件工程",
		"班级：2022级软件1班",
		"学号：2022010101",
		"姓名：张三",
		"指导教师：李四",
		"2026 年 5 月",
	}
	for _, line := range lines {
		parseCoverLineIntoFields(&fields, line)
	}
	if fields.Title != "基于Spring Boot的校园管理系统" {
		t.Fatalf("Title = %q", fields.Title)
	}
	if fields.Subtitle != "——以重庆工程学院为例" {
		t.Fatalf("Subtitle = %q", fields.Subtitle)
	}
	if fields.College != "软件学院" || fields.Major != "软件工程" || fields.Grade != "2022级软件1班" {
		t.Fatalf("unexpected college/major/grade: %+v", fields)
	}
	if fields.StudentID != "2022010101" || fields.Name != "张三" || fields.Advisor != "李四" {
		t.Fatalf("unexpected id/name/advisor: %+v", fields)
	}
	if fields.Date != "2026 年 5 月" {
		t.Fatalf("Date = %q", fields.Date)
	}
}

func TestLooksLikePaperTitleRejectsChineseLabelsAndHeaders(t *testing.T) {
	rejected := []string{
		"本科毕业论文设计说明书",
		"重庆人文科技学院本科毕业论文",
		"摘要和目录页说明文字",
		"参考文献格式要求示例",
		"学院：软件学院信息填写",
		"专业：软件工程填写区",
		"班级：2022级1班填写区",
		"学号：2022010101",
		"姓名：张三同学的论文",
		"题目：请填写论文题目",
	}
	for _, s := range rejected {
		if looksLikePaperTitle(s) {
			t.Fatalf("expected looksLikePaperTitle(%q) = false", s)
		}
	}
	if !looksLikePaperTitle("基于深度学习的医学影像识别研究") {
		t.Fatalf("expected valid paper title to be accepted")
	}
}

func TestLooksLikeSubtitleAndTOCPlaceholderFilter(t *testing.T) {
	if !looksLikeSubtitle("——以某高校为例进行分析") {
		t.Fatalf("expected Chinese dash subtitle to be recognized")
	}
	toc := &SectionContent{
		Paragraphs: []ContentParagraph{{Text: "目录将在打开文档后自动更新"}},
	}
	if tocSectionHasMeaningfulContent(toc) {
		t.Fatalf("expected TOC auto-update hint to be filtered out")
	}
	tocWithItem := &SectionContent{
		Paragraphs: []ContentParagraph{{Text: "1 绪论 1"}},
	}
	if !tocSectionHasMeaningfulContent(tocWithItem) {
		t.Fatalf("expected real TOC entry to count as meaningful content")
	}
}
