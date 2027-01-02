package renderverify

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	for _, d := range report.Defects {
		switch d.Kind {
		case "rendered_isolated_heading_page":
			if d.AnchorText == "" {
				t.Errorf("isolated heading defect missing AnchorText: %+v", d)
			}
		case "rendered_field_error":
			if d.AnchorText == "" {
				t.Errorf("field error defect missing AnchorText: %+v", d)
			}
		case "rendered_figure_split_or_overflow":
			if d.OverflowRatio < 0.55 || d.OverflowRatio > 0.95 {
				t.Errorf("figure defect OverflowRatio out of [0.55,0.95]: %+v", d)
			}
		case "rendered_table_narrow_wrap":
			if d.AnchorText == "" {
				t.Errorf("table narrow wrap defect missing AnchorText: %+v", d)
			}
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

func TestExtractPageLayoutsSeparatesStderrAndPrefersPyMuPDF(t *testing.T) {
	cands := resolveLayoutPythonCandidates("")
	if len(cands) == 0 {
		t.Skip("no python candidate found")
	}
	// 用候选 Python 生成一份极简 1 页 PDF（若本机已装 pymupdf）
	pdfPath := filepath.Join(t.TempDir(), "mini.pdf")
	genPy := ""
	for _, c := range cands {
		if strings.HasSuffix(strings.ToLower(c), "python.exe") || !strings.HasSuffix(strings.ToLower(c), ".bat") {
			genScript := `import pymupdf, sys
doc = pymupdf.open()
p = doc.new_page()
p.insert_text((72, 72), "Hello PyMuPDF Audit")
doc.save(sys.argv[1])
doc.close()
`
			sf, err := os.CreateTemp("", "gen_mini_*.py")
			if err != nil {
				t.Fatal(err)
			}
			sp := sf.Name()
			_, _ = sf.WriteString(genScript)
			_ = sf.Close()
			cmd := exec.CommandContext(context.Background(), c, sp, pdfPath)
			err = cmd.Run()
			_ = os.Remove(sp)
			if err == nil {
				genPy = c
				break
			}
		}
	}
	if genPy == "" {
		t.Skip("no local python with pymupdf installed")
	}
	// 验证 extractPageLayoutsWithPython 忽略 stderr 警告并正确返回 extractor=pymupdf
	pages, extractor, err := extractPageLayoutsWithPython(context.Background(), genPy, pdfPath)
	if err != nil {
		t.Fatalf("extractPageLayoutsWithPython() error = %v", err)
	}
	if extractor != "pymupdf" {
		t.Fatalf("extractor = %q, want %q", extractor, "pymupdf")
	}
	if len(pages) != 1 || !strings.Contains(pages[0].RawText, "Hello PyMuPDF Audit") {
		t.Fatalf("unexpected extracted pages: %+v", pages)
	}
	// 验证 stderr 噪音不会污染 stdout JSON 解码（使用真实 Python 写 stderr + stdout JSON）
	noisyScript := `import json, sys
sys.stderr.write("WARNING: harmless font warning\n")
sys.stdout.buffer.write(json.dumps(["page 1 ok"], ensure_ascii=False).encode("utf-8"))
`
	sf, err := os.CreateTemp("", "noisy_pdf_*.py")
	if err != nil {
		t.Fatal(err)
	}
	sp := sf.Name()
	defer os.Remove(sp)
	_, _ = sf.WriteString(noisyScript)
	_ = sf.Close()
	cmd := exec.CommandContext(context.Background(), genPy, sp)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("noisy script failed: %v stderr=%s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "WARNING") {
		t.Fatalf("expected stderr warning captured separately, got %q", stderr.String())
	}
	parsed, err := parsePythonPDFTextOutput(stdout.Bytes())
	if err != nil || len(parsed) != 1 || parsed[0] != "page 1 ok" {
		t.Fatalf("parsePythonPDFTextOutput(stdout) = %+v, %v, want [page 1 ok]", parsed, err)
	}
}

func TestAuditEnhancedLayoutRulesParsesFooterPageWhenBodyLineNearBottom(t *testing.T) {
	pages := []PageLayout{
		{
			Page: 104, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "正文段落", X0: 80, Y0: 120, X1: 500, Y1: 140},
				{Text: "第 88 页 共 93 页", X0: 250, Y0: 785, X1: 350, Y1: 802},
			},
			RawText: "正文段落\n第 88 页 共 93 页\n",
		},
		{
			Page: 105, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "正文底行挤进页脚阈值区", X0: 80, Y0: 765, X1: 500, Y1: 782},
				{Text: "第 89 页 共 93 页", X0: 250, Y0: 785, X1: 350, Y1: 802},
			},
			RawText: "正文底行挤进页脚阈值区\n第 89 页 共 93 页\n",
		},
		{
			Page: 106, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "后续正文", X0: 80, Y0: 120, X1: 500, Y1: 140},
				{Text: "第 90 页 共 93 页", X0: 250, Y0: 785, X1: 350, Y1: 802},
			},
			RawText: "后续正文\n第 90 页 共 93 页\n",
		},
	}
	report := AuditPDFPages(pages, LayoutAuditOptions{CheckPageNumberContinuity: true, ExpectBodyPageStart: 88})
	for _, d := range report.Defects {
		if d.Kind == "rendered_page_number_discontinuity" {
			t.Fatalf("unexpected page discontinuity false positive: %+v", d)
		}
	}
}

func TestAuditEnhancedVisualRulesDetectAndAvoidFalsePositives(t *testing.T) {
	pages := []PageLayout{
		// p1: 封面（底部溢出到 p2）
		{
			Page: 1, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "本科毕业论文\n某学院 计算机专业", X0: 140, Y0: 200, X1: 440, Y1: 680},
			},
		},
		// p2: 封面溢出残尾页
		{
			Page: 2, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "2026年5月", X0: 260, Y0: 95, X1: 340, Y1: 112},
			},
		},
		// p3: 目录页右端页码列错位 + 居中页眉偏移 + 居中页脚偏心
		{
			Page: 3, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "某某大学本科毕业论文", X0: 250, Y0: 32, X1: 430, Y1: 48}, // center=340 vs 297.5 -> 偏移 42.5pt
				{Text: "目 录", X0: 260, Y0: 95, X1: 335, Y1: 115},
				{Text: "1 绪论……1", X0: 85, Y0: 140, X1: 500, Y1: 158},
				{Text: "2 方法……3", X0: 85, Y0: 162, X1: 440, Y1: 180},
				{Text: "3 结果……6", X0: 85, Y0: 184, X1: 435, Y1: 202},
				{Text: "4 总结……9", X0: 85, Y0: 206, X1: 500, Y1: 224},
				{Text: "第 1 页 共 10 页", X0: 280, Y0: 785, X1: 390, Y1: 800}, // center=335 vs 297.5 -> 偏移 37.5pt
			},
		},
		// p4: 页底孤立标题 + 左右分栏页眉（不应误报居中偏移）
		{
			Page: 4, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "左页眉", X0: 70, Y0: 32, X1: 140, Y1: 48},
				{Text: "右页眉", X0: 460, Y0: 32, X1: 525, Y1: 48},
				{Text: "正常正文段落。", X0: 80, Y0: 120, X1: 510, Y1: 140},
				{Text: "3.2 系统核心架构设计", X0: 80, Y0: 665, X1: 260, Y1: 685},
				{Text: "第 2 页 共 10 页", X0: 255, Y0: 785, X1: 340, Y1: 800},
			},
		},
		// p5: 下一页正文
		{
			Page: 5, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "某某大学本科毕业论文", X0: 220, Y0: 32, X1: 375, Y1: 48},
				{Text: "本节详细介绍核心架构。", X0: 80, Y0: 100, X1: 510, Y1: 120},
				{Text: "第 3 页 共 10 页", X0: 255, Y0: 785, X1: 340, Y1: 800},
			},
		},
	}

	report := AuditPDFPages(pages, LayoutAuditOptions{
		CheckTOCPageConsistency:  true,
		CheckBottomOrphanHeading: true,
		CheckHeaderFooterVisual:  true,
		CheckCoverOverflow:       true,
	})
	counts := map[string]int{}
	for _, d := range report.Defects {
		counts[d.Kind]++
		if !d.AutoFixable {
			t.Errorf("expected visual defect %s to be auto-fixable: %+v", d.Kind, d)
		}
	}
	for _, want := range []string{
		"rendered_cover_overflow",
		"rendered_toc_alignment_drift",
		"rendered_header_visual_defect",
		"rendered_footer_off_center",
		"rendered_bottom_orphan_heading",
	} {
		if counts[want] != 1 {
			t.Errorf("defect %s count = %d, want 1; all=%+v", want, counts[want], report.Defects)
		}
	}
}

func TestAuditBottomOrphanHeadingSkipsTableDataRows(t *testing.T) {
	pages := []PageLayout{
		{
			Page: 1, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{{Text: "封面", X0: 200, Y0: 200, X1: 350, Y1: 230}},
		},
		{
			Page: 23, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "4 created_time datetime 32 否 否 点赞时间", X0: 80, Y0: 710, X1: 500, Y1: 726},
			},
		},
		{
			Page: 24, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "4 系统总体设计", X0: 80, Y0: 710, X1: 260, Y1: 730},
			},
		},
		{
			Page: 25, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "系统总体架构分为三层。", X0: 80, Y0: 100, X1: 420, Y1: 120},
			},
		},
	}
	report := AuditPDFPages(pages, LayoutAuditOptions{CheckBottomOrphanHeading: true})
	var hits []int
	for _, d := range report.Defects {
		if d.Kind == "rendered_bottom_orphan_heading" {
			hits = append(hits, d.Page)
		}
	}
	if len(hits) != 1 || hits[0] != 24 {
		t.Fatalf("expected only real heading on page 24 flagged (not table row on page 23), got hits=%v all=%+v", hits, report.Defects)
	}
}

func TestAuditCoverUnresolvedPlaceholder(t *testing.T) {
	badPages := []PageLayout{
		{
			Page: 1, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "本科毕业论文/设计", X0: 180, Y0: 200, X1: 420, Y1: 240},
				{Text: "学院 护理学院", X0: 180, Y0: 400, X1: 420, Y1: 420},
			},
		},
	}
	badReport := AuditPDFPages(badPages, LayoutAuditOptions{})
	found := false
	for _, d := range badReport.Defects {
		if d.Kind == "rendered_cover_unresolved_placeholder" && strings.Contains(d.AnchorText, "本科毕业论文/设计") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected rendered_cover_unresolved_placeholder defect, got %+v", badReport.Defects)
	}

	goodPages := []PageLayout{
		{
			Page: 1, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "本科毕业论文", X0: 180, Y0: 200, X1: 420, Y1: 240},
				{Text: "学院 护理学院", X0: 180, Y0: 400, X1: 420, Y1: 420},
				{Text: "2026年 3 月", X0: 220, Y0: 650, X1: 380, Y1: 680},
			},
		},
	}
	goodReport := AuditPDFPages(goodPages, LayoutAuditOptions{})
	if !goodReport.Passed || len(goodReport.Defects) != 0 {
		t.Fatalf("expected clean cover to pass with 0 defects, got %+v", goodReport.Defects)
	}
}

func TestAuditBottomOrphanHeadingSkipsProseChapterSummary(t *testing.T) {
	// 假阳性反例：第4 章综述长句在页底，不得误报
	prosePages := []PageLayout{
		{
			Page: 10, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "1.5 论文的结构", X0: 72, Y0: 200, X1: 200, Y1: 220},
				{Text: "第4 章：校园SNS 系统的实现，展示了校园SNS 系统的系统，包括后台登录、后台公", X0: 72, Y0: 720, X1: 520, Y1: 740},
			},
		},
		{
			Page: 11, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{{Text: "告管理等功能。", X0: 72, Y0: 80, X1: 220, Y1: 100}},
		},
	}
	rep1 := AuditPDFPages(prosePages, LayoutAuditOptions{CheckBottomOrphanHeading: true})
	for _, d := range rep1.Defects {
		if d.Kind == "rendered_bottom_orphan_heading" {
			t.Fatalf("unexpected false positive bottom orphan heading on prose summary: %+v", d)
		}
	}

	// 真阳性正例：真正的孤立小节标题在页底，仍须检出
	realPages := []PageLayout{
		{
			Page: 35, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{Text: "正文结束。", X0: 72, Y0: 660, X1: 200, Y1: 680},
				{Text: "4.1.4 会员发布消息", X0: 72, Y0: 720, X1: 250, Y1: 740},
			},
		},
		{
			Page: 36, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{{Text: "实现界面如图所示。", X0: 72, Y0: 80, X1: 220, Y1: 100}},
		},
	}
	rep2 := AuditPDFPages(realPages, LayoutAuditOptions{CheckBottomOrphanHeading: true})
	found := false
	for _, d := range rep2.Defects {
		if d.Kind == "rendered_bottom_orphan_heading" && d.Page == 35 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected real bottom orphan heading on page 35, got %+v", rep2.Defects)
	}
}

func TestAuditPDFPagesAllowsCenteredFooterWithinAsymmetricGutterContentArea(t *testing.T) {
	// 模拟山东大学非对称装订线页面：纸宽 592.4pt（中点 296.2），正文版心 [118, 534]（中点 326.0），页脚 "I" 在 320.1
	pagesOK := []PageLayout{
		{
			Page:      2,
			Width:     592.4,
			Height:    841.9,
			Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 118, Y0: 120, X1: 534, Y1: 200, Text: "摘要正文内容占满装订线偏移后的标准宽版心区域。"},
				{X0: 317.6, Y0: 780, X1: 322.6, Y1: 792, Text: "I"},
			},
		},
	}
	repOK := AuditPDFPages(pagesOK, LayoutAuditOptions{CheckHeaderFooterVisual: true})
	for _, d := range repOK.Defects {
		if d.Kind == "rendered_footer_off_center" {
			t.Fatalf("unexpected rendered_footer_off_center for gutter-centered footer: %+v", d)
		}
	}

	// 同一版心下真正严重右偏的页脚（中心 360.0）必须检出 rendered_footer_off_center
	pagesBad := []PageLayout{
		{
			Page:      2,
			Width:     592.4,
			Height:    841.9,
			Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 118, Y0: 120, X1: 534, Y1: 200, Text: "摘要正文内容占满装订线偏移后的标准宽版心区域。"},
				{X0: 357.5, Y0: 780, X1: 362.5, Y1: 792, Text: "I"},
			},
		},
	}
	repBad := AuditPDFPages(pagesBad, LayoutAuditOptions{CheckHeaderFooterVisual: true})
	found := false
	for _, d := range repBad.Defects {
		if d.Kind == "rendered_footer_off_center" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected rendered_footer_off_center for genuinely skewed footer, got %+v", repBad.Defects)
	}
}

func TestAuditPDFPagesCatchesDirtyTemplateHeaderHintsAndAllowsGutterCenteredHeader(t *testing.T) {
	dirtyHeaders := []string{
		"楷体小5河北师范大学本科生毕业论文（设计）",
		"常州大学本科生毕业论文（设计）（居中 宋体 小四号）",
		"符号和缩略语说明",
		"宋体 五号 某某大学论文",
	}
	for _, hdr := range dirtyHeaders {
		pages := []PageLayout{
			{
				Page:      3,
				Width:     595.0,
				Height:    842.0,
				Extractor: "pymupdf",
				Blocks: []PageBlock{
					{X0: 150, Y0: 36, X1: 445, Y1: 48, Text: hdr},
					{X0: 85, Y0: 100, X1: 510, Y1: 220, Text: "正文段落内容用于形成常规页面结构。"},
				},
			},
		}
		rep := AuditPDFPages(pages, LayoutAuditOptions{CheckHeaderFooterVisual: true})
		caught := false
		for _, d := range rep.Defects {
			if d.Kind == "rendered_header_visual_defect" {
				caught = true
				break
			}
		}
		if !caught {
			t.Errorf("expected rendered_header_visual_defect for dirty header %q, got %+v", hdr, rep.Defects)
		}
	}

	// 非对称装订线宽版心（版心中点=(118+534)/2=326.0，纸张中点=296.2，差值29.8pt）：页眉对齐版心中点应放行
	pagesGutter := []PageLayout{
		{
			Page:      4,
			Width:     592.4,
			Height:    841.9,
			Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 210, Y0: 36, X1: 442, Y1: 48, Text: "山东大学本科毕业论文"},
				{X0: 118, Y0: 120, X1: 534, Y1: 240, Text: "正文内容占满装订线偏移后的标准宽版心区域。"},
			},
		},
	}
	repGutter := AuditPDFPages(pagesGutter, LayoutAuditOptions{CheckHeaderFooterVisual: true})
	for _, d := range repGutter.Defects {
		if d.Kind == "rendered_header_visual_defect" {
			t.Fatalf("unexpected header defect for gutter-centered header: %+v", d)
		}
	}
}

func TestAuditPDFPagesCatchesColonFieldErrorInHeaderAndAvoidsTableRowOrMergedFooterFalsePositives(t *testing.T) {
	// 1. 页眉中的英文冒号版 LibreOffice 域报错必须被检出 rendered_field_error
	pagesErr := []PageLayout{
		{
			Page:      24,
			Width:     595.0,
			Height:    842.0,
			Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 180, Y0: 36, X1: 415, Y1: 48, Text: "Error: Reference source not found"},
				{X0: 85, Y0: 110, X1: 510, Y1: 240, Text: "正文内容区域正常排版。"},
			},
		},
	}
	repErr := AuditPDFPages(pagesErr, LayoutAuditOptions{CheckHeaderFooterVisual: true})
	foundFieldErr := false
	for _, d := range repErr.Defects {
		if d.Kind == "rendered_field_error" {
			foundFieldErr = true
			break
		}
	}
	if !foundFieldErr {
		t.Fatalf("expected rendered_field_error for colon-style header STYLEREF error, got %+v", repErr.Defects)
	}

	// 2. 多行合并页脚（"1）前端代码：\n26"）应正常识别页码 26，不报 rendered_page_number_discontinuity
	pagesFooter := []PageLayout{
		{
			Page: 31, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 85, Y0: 100, X1: 510, Y1: 300, Text: "第 25 页正文内容。"},
				{X0: 290, Y0: 780, X1: 305, Y1: 792, Text: "25"},
			},
		},
		{
			Page: 32, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 85, Y0: 100, X1: 510, Y1: 300, Text: "第 26 页正文内容。"},
				{X0: 90, Y0: 765, X1: 305, Y1: 792, Text: "1）前端代码：\n26"},
			},
		},
		{
			Page: 33, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 85, Y0: 100, X1: 510, Y1: 300, Text: "第 27 页正文内容。"},
				{X0: 290, Y0: 780, X1: 305, Y1: 792, Text: "27"},
			},
		},
	}
	repFooter := AuditPDFPages(pagesFooter, LayoutAuditOptions{CheckPageNumberContinuity: true, ExpectBodyPageStart: 25})
	for _, d := range repFooter.Defects {
		if d.Kind == "rendered_page_number_discontinuity" {
			t.Fatalf("unexpected page discontinuity for merged footer block: %+v", d)
		}
	}

	// 3. 表格末行（紧贴底部水平封底线）不得误报 rendered_bottom_orphan_heading
	pagesTbl := []PageLayout{
		{
			Page: 17, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 220, Y0: 660, X1: 360, Y1: 675, Text: "表 3.1 功能列表"},
				{X0: 240, Y0: 720, X1: 480, Y1: 734, Text: "1.2 个人中心 修改个人的相关信息"},
			},
			Drawings: []PageRect{
				{X0: 85, Y0: 738, X1: 510, Y1: 739.5},
			},
		},
		{
			Page: 18, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 85, Y0: 100, X1: 510, Y1: 200, Text: "下一页正文。"},
			},
		},
	}
	repTbl := AuditPDFPages(pagesTbl, LayoutAuditOptions{CheckBottomOrphanHeading: true})
	for _, d := range repTbl.Defects {
		if d.Kind == "rendered_bottom_orphan_heading" {
			t.Fatalf("unexpected orphan heading for table bottom row: %+v", d)
		}
	}
}

func TestAuditPDFPagesCatchesTOCOrphanLeaderLine(t *testing.T) {
	pagesBad := []PageLayout{
		{
			Page: 16, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 250, Y0: 90, X1: 345, Y1: 110, Text: "目  录"},
				{X0: 85, Y0: 140, X1: 510, Y1: 155, Text: "1 绪论..................................................................................1"},
				{X0: 105, Y0: 165, X1: 510, Y1: 180, Text: "1.1 课题背景及研究意义（Background and Research Significance of the Subject）"},
				{X0: 105, Y0: 185, X1: 510, Y1: 200, Text: ".................................................................................................... 1"},
			},
		},
	}
	repBad := AuditPDFPages(pagesBad, LayoutAuditOptions{CheckTOCPageConsistency: true})
	found := false
	for _, d := range repBad.Defects {
		if d.Kind == "rendered_toc_orphan_leader_line" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected rendered_toc_orphan_leader_line for orphan dot-leader line, got %+v", repBad.Defects)
	}

	pagesGood := []PageLayout{
		{
			Page: 16, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 250, Y0: 90, X1: 345, Y1: 110, Text: "目  录"},
				{X0: 85, Y0: 140, X1: 510, Y1: 155, Text: "1 绪论..................................................................................1"},
				{X0: 105, Y0: 165, X1: 510, Y1: 180, Text: "1.1 课题背景及研究意义（Background and Research Significance of the"},
				{X0: 105, Y0: 185, X1: 510, Y1: 200, Text: "Subject）........................................................................................... 1"},
			},
		},
	}
	repGood := AuditPDFPages(pagesGood, LayoutAuditOptions{CheckTOCPageConsistency: true})
	for _, d := range repGood.Defects {
		if d.Kind == "rendered_toc_orphan_leader_line" {
			t.Fatalf("unexpected rendered_toc_orphan_leader_line on clean wrapped TOC line: %+v", d)
		}
	}

	// 情形 A：PyMuPDF 将同一视觉行横向拆成左右两块（Abstract 与 ........ II 同 Y0）不误报
	pagesSplitHorizontal := []PageLayout{
		{
			Page: 13, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 250, Y0: 90, X1: 345, Y1: 110, Text: "目  录"},
				{X0: 85, Y0: 140, X1: 510, Y1: 155, Text: "1 绪论..................................................................................1"},
				{X0: 85, Y0: 680, X1: 135, Y1: 696, Text: "Abstract"},
				{X0: 140, Y0: 682, X1: 510, Y1: 696, Text: "............................................................................................ II"},
			},
		},
	}
	repHoriz := AuditPDFPages(pagesSplitHorizontal, LayoutAuditOptions{CheckTOCPageConsistency: true})
	for _, d := range repHoriz.Defects {
		if d.Kind == "rendered_toc_orphan_leader_line" {
			t.Fatalf("unexpected rendered_toc_orphan_leader_line on horizontally split same visual line: %+v", d)
		}
	}

	// 情形 B：块内极短单词前驱（因大字号基线差拆成两行文本）不误报
	pagesSplitShortPrev := []PageLayout{
		{
			Page: 13, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 250, Y0: 90, X1: 345, Y1: 110, Text: "目  录"},
				{X0: 85, Y0: 140, X1: 510, Y1: 155, Text: "1 绪论..................................................................................1"},
				{X0: 85, Y0: 680, X1: 510, Y1: 698, Text: "Abstract\n............................................................................................ II"},
			},
		},
	}
	repShort := AuditPDFPages(pagesSplitShortPrev, LayoutAuditOptions{CheckTOCPageConsistency: true})
	for _, d := range repShort.Defects {
		if d.Kind == "rendered_toc_orphan_leader_line" {
			t.Fatalf("unexpected rendered_toc_orphan_leader_line on short word baseline split: %+v", d)
		}
	}

	// 块内满行长标题后孤立引导点行仍必须 100% 触发告警
	pagesLongInBlock := []PageLayout{
		{
			Page: 13, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 250, Y0: 90, X1: 345, Y1: 110, Text: "目  录"},
				{X0: 85, Y0: 140, X1: 510, Y1: 155, Text: "1 绪论..................................................................................1"},
				{X0: 105, Y0: 165, X1: 510, Y1: 198, Text: "1.1 柔性直流输电技术在多端电网中的应用研究现状（Research Status）\n.................................................................................................... 1"},
			},
		},
	}
	repLongInBlock := AuditPDFPages(pagesLongInBlock, LayoutAuditOptions{CheckTOCPageConsistency: true})
	foundLong := false
	for _, d := range repLongInBlock.Defects {
		if d.Kind == "rendered_toc_orphan_leader_line" {
			foundLong = true
			break
		}
	}
	if !foundLong {
		t.Fatalf("expected rendered_toc_orphan_leader_line for wrapped long title + orphan leader inside same block, got %+v", repLongInBlock.Defects)
	}
}

func TestAuditEnhancedLayoutRulesTableMultiColBottomRowAndAsymmetricFooter(t *testing.T) {
	// 1. 多列表格最后一行（同水平行横向多个块）不得误报 rendered_bottom_orphan_heading
	pagesTbl := []PageLayout{
		{
			Page: 13, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 75, Y0: 700, X1: 145, Y1: 726, Text: "特殊饮食习\n惯"},
				{X0: 155, Y0: 706, X1: 175, Y1: 720, Text: "是"},
				{X0: 210, Y0: 706, X1: 230, Y1: 720, Text: "80"},
				{X0: 260, Y0: 706, X1: 320, Y1: 720, Text: "52(42.62)"},
				{X0: 495, Y0: 706, X1: 520, Y1: 720, Text: "0.548"},
			},
		},
		{
			Page: 14, Width: 595, Height: 842, Extractor: "pymupdf",
			Blocks: []PageBlock{{X0: 75, Y0: 100, X1: 520, Y1: 200, Text: "下一页正文。"}},
		},
	}
	repTbl := AuditPDFPages(pagesTbl, LayoutAuditOptions{CheckBottomOrphanHeading: true})
	for _, d := range repTbl.Defects {
		if d.Kind == "rendered_bottom_orphan_heading" {
			t.Fatalf("unexpected orphan heading for multi-column table bottom row: %+v", d)
		}
	}

	// 2. 非对称装订线的少字残尾页（参照全篇正文版心中点 314.3）页脚中心在 314.3 不得误报 rendered_footer_off_center
	pagesFooter := []PageLayout{
		{
			Page: 2, Width: 595.28, Height: 841.89, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 90, Y0: 100, X1: 538.6, Y1: 600, Text: "宽正文页内容"},
				{X0: 309, Y0: 785, X1: 319, Y1: 798, Text: "I"},
			},
		},
		{
			Page: 3, Width: 595.28, Height: 841.89, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 90, Y0: 100, X1: 150, Y1: 115, Text: "the disease."},
				{X0: 309, Y0: 785, X1: 319, Y1: 798, Text: "II"},
			},
		},
		{
			Page: 4, Width: 595.28, Height: 841.89, Extractor: "pymupdf",
			Blocks: []PageBlock{
				{X0: 90, Y0: 100, X1: 538.6, Y1: 600, Text: "另一宽正文页内容"},
				{X0: 309, Y0: 785, X1: 319, Y1: 798, Text: "1"},
			},
		},
	}
	repFooter := AuditPDFPages(pagesFooter, LayoutAuditOptions{CheckHeaderFooterVisual: true})
	for _, d := range repFooter.Defects {
		if d.Kind == "rendered_footer_off_center" {
			t.Fatalf("unexpected footer off-center on asymmetric binding short tail page: %+v", d)
		}
	}
}

func TestAuditDrawingTextOverflow(t *testing.T) {
	opts := LayoutAuditOptions{CheckDrawingTextOverflow: true}

	// 1. 文本完全位于绘图框内 -> 0 缺陷
	okPages := []PageLayout{{
		Page: 4, Width: 595.28, Height: 841.89, Extractor: "pymupdf",
		Drawings: []PageRect{{X0: 150, Y0: 200, X1: 300, Y1: 240}},
		Blocks:   []PageBlock{{X0: 165, Y0: 210, X1: 280, Y1: 230, Text: "查阅文献"}},
	}}
	if rep := AuditPDFPages(okPages, opts); len(rep.Defects) != 0 {
		t.Fatalf("expected 0 defects for text inside box, got %+v", rep.Defects)
	}

	// 2. 短文本明显溢出绘图框（模拟流程图方框裁字）-> 精准上报 rendered_drawing_text_overflow
	overflowPages := []PageLayout{{
		Page: 4, Width: 595.28, Height: 841.89, Extractor: "pymupdf",
		Drawings: []PageRect{{X0: 150, Y0: 200, X1: 240, Y1: 226}},
		Blocks:   []PageBlock{{X0: 155, Y0: 202, X1: 268, Y1: 244, Text: "发放和回收调查问卷"}},
	}}
	repOver := AuditPDFPages(overflowPages, opts)
	found := false
	for _, d := range repOver.Defects {
		if d.Kind == "rendered_drawing_text_overflow" && d.Page == 4 && d.Severity == SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected rendered_drawing_text_overflow warning on page 4, got %+v", repOver.Defects)
	}

	// 3. 外层分组大框完整包裹内层文本 -> 不误报
	groupedPages := []PageLayout{{
		Page: 4, Width: 595.28, Height: 841.89, Extractor: "pymupdf",
		Drawings: []PageRect{
			{X0: 120, Y0: 180, X1: 420, Y1: 340}, // 外层分组大框
			{X0: 150, Y0: 200, X1: 240, Y1: 226}, // 内层小框
		},
		Blocks: []PageBlock{{X0: 155, Y0: 202, X1: 268, Y1: 244, Text: "发放和回收调查问卷"}},
	}}
	if rep := AuditPDFPages(groupedPages, opts); len(rep.Defects) != 0 {
		t.Fatalf("expected 0 defects when outer group box contains text, got %+v", rep.Defects)
	}
}
