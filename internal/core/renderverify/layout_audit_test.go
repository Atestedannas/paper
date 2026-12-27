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
