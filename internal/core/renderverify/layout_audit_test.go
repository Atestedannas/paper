package renderverify

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAuditPDFPagesDetectsAllSixGenericDefects(t *testing.T) {
	pages := []PageLayout{
		// 第 1 页：正常封面
		{
			Page: 1, Width: 595, Height: 842, Extractor: "pypdf",
			Blocks: []PageBlock{{Text: "本科毕业论文", X0: 150, Y0: 200, X1: 420, Y1: 230}},
		},
		// 第 2 页：孤立目录标题页 + 目录页脚泄漏页码 "3"
		{
			Page: 2, Width: 595, Height: 842, Extractor: "pypdf",
			Blocks: []PageBlock{
				{Text: "目   录", X0: 240, Y0: 100, X1: 350, Y1: 122},
				{Text: "3", X0: 295, Y0: 792, X1: 305, Y1: 806},
			},
		},
		// 第 3 页：纯空白页（只有页眉页脚）
		{
			Page: 3, Width: 595, Height: 842, Extractor: "pypdf",
			Blocks: []PageBlock{
				{Text: "某学院本科毕业论文", X0: 200, Y0: 35, X1: 400, Y1: 50},
				{Text: "IV", X0: 290, Y0: 792, X1: 305, Y1: 806},
			},
		},
		// 第 4 页：域报错 + 流程图起点 + 图形包围盒越界
		{
			Page: 4, Width: 595, Height: 842, Extractor: "fitz",
			Blocks: []PageBlock{
				{Text: "错误: 引用源未找到", X0: 100, Y0: 120, X1: 260, Y1: 140},
				{Text: "查阅文献确定选题", X0: 180, Y0: 300, X1: 360, Y1: 330},
			},
			Drawings: []PageRect{
				{X0: 12, Y0: 280, X1: 588, Y1: 540},
			},
		},
		// 第 5 页：流程图终点被拆到下一页 + 表格窄列竖排折行
		{
			Page: 5, Width: 595, Height: 842, Extractor: "pypdf",
			Blocks: []PageBlock{
				{Text: "结果讨论论文撰写", X0: 180, Y0: 140, X1: 360, Y1: 170},
				{Text: "0\n.17\n7", X0: 470, Y0: 260, X1: 495, Y1: 300},
				{Text: "57(\n46.72\n)", X0: 260, Y0: 260, X1: 295, Y1: 300},
				{Text: "(n=12\n2)", X0: 260, Y0: 180, X1: 295, Y1: 210},
			},
		},
	}

	report := AuditPDFPages(pages, LayoutAuditOptions{
		TOCNoFooter: true,
		FigureLandmarks: []FigureLandmarkRule{
			{Name: "2.1.6 技术路线图", StartText: "查阅文献确定选题", EndText: "结果讨论论文撰写"},
		},
	})
	if report.Passed {
		t.Fatalf("expected AuditPDFPages to fail with 6 defects, got Passed=true")
	}

	seenKinds := map[string]bool{}
	for _, d := range report.Defects {
		seenKinds[d.Kind] = true
		if d.Page == 0 {
			t.Errorf("defect missing exact page number: %+v", d)
		}
	}
	wantKinds := []string{
		"rendered_isolated_heading_page",
		"rendered_toc_footer_leak",
		"rendered_blank_page",
		"rendered_field_error",
		"rendered_figure_split_or_overflow",
		"rendered_table_narrow_wrap",
	}
	for _, k := range wantKinds {
		if !seenKinds[k] {
			t.Errorf("missing expected defect kind %q; got defects=%+v", k, report.Defects)
		}
	}
}

func TestAuditPDFPagesCleanThesisHasZeroFalsePositives(t *testing.T) {
	pages := []PageLayout{
		{
			Page: 1, Width: 595, Height: 842, Extractor: "pypdf",
			Blocks: []PageBlock{{Text: "本科毕业论文\n学号：2022001", X0: 140, Y0: 200, X1: 440, Y1: 500}},
		},
		{
			Page: 2, Width: 595, Height: 842, Extractor: "pypdf",
			Blocks: []PageBlock{
				{Text: "目   录", X0: 250, Y0: 95, X1: 340, Y1: 115},
				{Text: "1 绪论……1", X0: 85, Y0: 140, X1: 500, Y1: 158},
				{Text: "2 研究对象与方法……3", X0: 85, Y0: 162, X1: 500, Y1: 180},
			},
		},
		{
			Page: 3, Width: 595, Height: 842, Extractor: "fitz",
			Blocks: []PageBlock{
				{Text: "2.1.6 技术路线图", X0: 85, Y0: 100, X1: 240, Y1: 120},
				{Text: "查阅文献确定选题", X0: 180, Y0: 160, X1: 360, Y1: 180},
				{Text: "结果讨论论文撰写", X0: 180, Y0: 420, X1: 360, Y1: 440},
				{Text: "表4.1 单因素分析", X0: 210, Y0: 500, X1: 380, Y1: 520},
				{Text: "88  0.177  57(46.72)", X0: 90, Y0: 550, X1: 500, Y1: 570},
				{Text: "第1页 共15页", X0: 260, Y0: 792, X1: 340, Y1: 806},
			},
			Drawings: []PageRect{{X0: 80, Y0: 140, X1: 510, Y1: 455}},
		},
	}

	report := AuditPDFPages(pages, LayoutAuditOptions{
		TOCNoFooter:      true,
		CheckCoverFooter: true,
		FigureLandmarks: []FigureLandmarkRule{
			{Name: "2.1.6 技术路线图", StartText: "查阅文献确定选题", EndText: "结果讨论论文撰写"},
		},
	})
	if !report.Passed || len(report.Defects) != 0 {
		t.Fatalf("clean thesis should have zero defects, got %+v", report.Defects)
	}
}

func TestExtractPageLayoutsFromRenderedDocx(t *testing.T) {
	if !(LibreOfficeRenderer{}).Available() {
		t.Skip("libreoffice not installed")
	}
	templateDocx := filepath.Join("..", "..", "..", "uploads", "template.docx")
	if _, err := os.Stat(templateDocx); err != nil {
		t.Skipf("uploads/template.docx unavailable: %v", err)
	}
	ctx := context.Background()
	artifact, err := (LibreOfficeRenderer{}).RenderPDF(ctx, templateDocx, t.TempDir())
	if err != nil {
		t.Fatalf("RenderPDF failed: %v", err)
	}
	pages, extractor, err := ExtractPageLayouts(ctx, artifact.Path, "")
	if err != nil {
		t.Fatalf("ExtractPageLayouts failed: %v", err)
	}
	if len(pages) == 0 || extractor == "" {
		t.Fatalf("unexpected ExtractPageLayouts result: len=%d extractor=%q", len(pages), extractor)
	}
}
