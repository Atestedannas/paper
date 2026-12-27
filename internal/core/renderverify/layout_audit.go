package renderverify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// PageBlock 表示渲染 PDF 页面上的一个文本块（左上角为原点，Y 向下递增，单位 pt）。
type PageBlock struct {
	Text string  `json:"text"`
	X0   float64 `json:"x0"`
	Y0   float64 `json:"y0"`
	X1   float64 `json:"x1"`
	Y1   float64 `json:"y1"`
}

// PageRect 表示渲染 PDF 页面上的图形或图像包围盒（左上角为原点，Y 向下递增，单位 pt）。
type PageRect struct {
	X0 float64 `json:"x0"`
	Y0 float64 `json:"y0"`
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
}

// PageLayout 记录单页渲染结果的结构化坐标数据，兼容 PyMuPDF、pypdf 与纯 Go 回退。
type PageLayout struct {
	Page      int         `json:"page"`
	Width     float64     `json:"width"`
	Height    float64     `json:"height"`
	RawText   string      `json:"raw_text,omitempty"`
	HasMedia  bool        `json:"has_media,omitempty"`
	Blocks    []PageBlock `json:"blocks,omitempty"`
	Drawings  []PageRect  `json:"drawings,omitempty"`
	Extractor string      `json:"extractor,omitempty"`
}

// FigureLandmarkRule 描述跨页检查的图文/流程图首尾节点锚点。
type FigureLandmarkRule struct {
	Name      string `json:"name"`
	StartText string `json:"start_text"`
	EndText   string `json:"end_text"`
}

// LayoutAuditOptions 控制渲染 PDF 通用版面体检的行为与阈值。
type LayoutAuditOptions struct {
	TOCNoFooter      bool                 `json:"toc_no_footer,omitempty"`
	CheckCoverFooter bool                 `json:"check_cover_footer,omitempty"`
	MarginMinPt      float64              `json:"margin_min_pt,omitempty"`
	FigureLandmarks  []FigureLandmarkRule `json:"figure_landmarks,omitempty"`
	PythonBin        string               `json:"python_bin,omitempty"`
}

// LayoutDefect 描述 PDF 体检检出的一条通用版面缺陷（含精确页码与可选定向修复上下文）。
type LayoutDefect struct {
	Kind          string   `json:"kind"`
	Severity      Severity `json:"severity"`
	Page          int      `json:"page"`
	Pages         []int    `json:"pages,omitempty"`
	Message       string   `json:"message"`
	AutoFixable   bool     `json:"auto_fixable"`
	Target        string   `json:"target,omitempty"`
	AnchorText    string   `json:"anchor_text,omitempty"`
	OverflowRatio float64  `json:"overflow_ratio,omitempty"`
}

// LayoutAuditReport 汇总整份 PDF 的版面体检结果。
type LayoutAuditReport struct {
	Passed    bool           `json:"passed"`
	Extractor string         `json:"extractor,omitempty"`
	PageCount int            `json:"page_count"`
	Defects   []LayoutDefect `json:"defects,omitempty"`
}

var (
	layoutFieldErrorTexts = []string{
		"错误: 引用源未找到",
		"错误：引用源未找到",
		"错误! 未定义书签",
		"错误！未定义书签",
		"error! reference source not found",
		"error! bookmark not defined",
	}
	layoutIsolatedHeadingPattern = regexp.MustCompile(`^(?:目录|目次|参考文献|致谢|谢辞|摘要|引言|绪论|结论|附录[A-Za-z0-9一二三四]?|abstract)$`)
	layoutRomanPagePattern       = regexp.MustCompile(`(?i)^[IVXLCDM]{1,7}$`)
	layoutTOCDotLeaderPattern    = regexp.MustCompile(`(?:……|\.{3,})\s*(?:\d+|[IVXLCDM]+)?$`)
	layoutWrapFragPattern        = regexp.MustCompile(`^(?:\.\d+|\d+\.|[)）\]%]+|\d{1,2}|[0-9a-zA-Z=<>≤≥+\-]+\(?)$`)
)

// AuditPDF 提取渲染后的 PDF 页面坐标并执行 6 类与学校无关的通用版面体检。
func AuditPDF(ctx context.Context, pdfPath string, opts LayoutAuditOptions) (LayoutAuditReport, error) {
	pages, extractor, err := ExtractPageLayouts(ctx, pdfPath, opts.PythonBin)
	if err != nil {
		return LayoutAuditReport{}, err
	}
	report := AuditPDFPages(pages, opts)
	if report.Extractor == "" {
		report.Extractor = extractor
	}
	return report, nil
}

// ExtractPageLayouts 按 PyMuPDF (fitz) -> pypdf -> 纯 Go (rsc.io/pdf) 三层自动降级提取 PDF 每页坐标块。
func ExtractPageLayouts(ctx context.Context, pdfPath string, pythonBin string) ([]PageLayout, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for _, py := range resolveLayoutPythonCandidates(pythonBin) {
		if pages, extractor, err := extractPageLayoutsWithPython(ctx, py, pdfPath); err == nil && len(pages) > 0 {
			return pages, extractor, nil
		}
	}
	pages, err := extractPageLayoutsWithRsc(pdfPath)
	if err != nil {
		return nil, "", err
	}
	return pages, "rsc", nil
}

func resolveLayoutPythonCandidates(preferred string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(cand string) {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			return
		}
		key := cand
		if runtime.GOOS == "windows" {
			key = strings.ToLower(cand)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, cand)
	}
	addResolved := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		resolved, err := exec.LookPath(name)
		if err != nil || resolved == "" {
			return
		}
		// 过滤 Windows Microsoft Store 伪 python3.exe 占位桩（直接退出码 9009 / 无第三方包）
		if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(resolved), `\windowsapps\python`) {
			return
		}
		add(resolved)
	}

	// 显式指定与环境变量优先
	addResolved(preferred)
	addResolved(os.Getenv("PDF_TEXT_PYTHON"))
	addResolved(os.Getenv("PDF_PREFLIGHT_PYTHON"))

	// 按 PATH 顺序扫描真实可执行文件（Windows 上优先 python.exe，规避 pyenv-win\shims\python.bat 遮蔽）
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python.exe"}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		for _, name := range names {
			cand := filepath.Join(dir, name)
			if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(cand), `\windowsapps\python`) {
				continue
			}
			info, err := os.Stat(cand)
			if err != nil || info.IsDir() {
				continue
			}
			add(cand)
		}
	}

	if runtime.GOOS == "windows" {
		addResolved("python")
		addResolved("python3")
	} else {
		addResolved("python3")
		addResolved("python")
	}
	return out
}

const pythonExtractLayoutScript = `
import json, sys

pdf_path = sys.argv[1]

def _load_pymupdf():
    try:
        import pymupdf as _m
    except ImportError:
        import fitz as _m
    if not hasattr(_m, "open"):
        raise ImportError("not real PyMuPDF")
    return _m

def extract_with_fitz():
    pymupdf = _load_pymupdf()
    pages = []
    with pymupdf.open(pdf_path) as doc:
        for i, p in enumerate(doc):
            w = float(p.rect.width)
            h = float(p.rect.height)
            blocks = []
            for b in p.get_text("blocks"):
                if len(b) >= 5 and str(b[4]).strip():
                    blocks.append({
                        "x0": round(float(b[0]), 2),
                        "y0": round(float(b[1]), 2),
                        "x1": round(float(b[2]), 2),
                        "y1": round(float(b[3]), 2),
                        "text": str(b[4]).strip(),
                    })
            drawings = []
            for d in p.get_drawings():
                r = d.get("rect")
                if not r:
                    continue
                rw, rh = float(r.width), float(r.height)
                if rw >= 24.0 and rh >= 24.0 and not (rw > w * 0.96 and rh > h * 0.96):
                    drawings.append({
                        "x0": round(float(r.x0), 2),
                        "y0": round(float(r.y0), 2),
                        "x1": round(float(r.x1), 2),
                        "y1": round(float(r.y1), 2),
                    })
            imgs = p.get_images(full=False)
            for img in imgs:
                try:
                    for ir in p.get_image_rects(img[0]):
                        if ir.width >= 24.0 and ir.height >= 24.0 and not (ir.width > w * 0.96 and ir.height > h * 0.96):
                            drawings.append({
                                "x0": round(float(ir.x0), 2),
                                "y0": round(float(ir.y0), 2),
                                "x1": round(float(ir.x1), 2),
                                "y1": round(float(ir.y1), 2),
                            })
                except Exception:
                    pass
            has_media = bool(drawings or imgs)
            pages.append({
                "page": i + 1,
                "width": round(w, 2),
                "height": round(h, 2),
                "raw_text": p.get_text() or "",
                "has_media": has_media,
                "blocks": blocks,
                "drawings": drawings,
                "extractor": "pymupdf",
            })
    return "pymupdf", pages

def extract_with_pypdf():
    from pypdf import PdfReader
    reader = PdfReader(pdf_path)
    pages = []
    for i, page in enumerate(reader.pages):
        mb = page.mediabox
        w = float(mb.width)
        h = float(mb.height)
        ox = float(mb.left)
        oy = float(mb.bottom)
        frags = []
        def visitor(text, cm, tm, font_dict, font_size):
            if not text or not text.strip():
                return
            tx = float(tm[4]) if tm and len(tm) >= 6 else 0.0
            ty = float(tm[5]) if tm and len(tm) >= 6 else 0.0
            if cm and len(cm) >= 6:
                ex = float(cm[0]) * tx + float(cm[2]) * ty + float(cm[4]) - ox
                ey = float(cm[1]) * tx + float(cm[3]) * ty + float(cm[5]) - oy
            else:
                ex = tx - ox
                ey = ty - oy
            fs = float(font_size) if font_size else 10.5
            if fs <= 0 or fs > 96:
                fs = 10.5
            y_base = h - ey
            y0 = max(0.0, y_base - fs)
            y1 = min(h, y_base + 2.0)
            clean = text.strip()
            x1 = ex + max(len(clean) * fs * 0.55, 4.0)
            frags.append((ex, y0, x1, y1, clean))
        raw = page.extract_text(visitor_text=visitor) or ""
        frags.sort(key=lambda item: (round(item[1] / 3.0), item[0]))
        blocks = []
        for x0, y0, x1, y1, txt in frags:
            if blocks and abs(blocks[-1]["y0"] - y0) <= 4.0 and x0 >= blocks[-1]["x0"] - 2.0 and x0 - blocks[-1]["x1"] <= 16.0:
                prev = blocks[-1]
                prev["x1"] = round(max(prev["x1"], x1), 2)
                prev["y0"] = round(min(prev["y0"], y0), 2)
                prev["y1"] = round(max(prev["y1"], y1), 2)
                prev["text"] = prev["text"] + txt
            else:
                blocks.append({
                    "x0": round(x0, 2),
                    "y0": round(y0, 2),
                    "x1": round(x1, 2),
                    "y1": round(y1, 2),
                    "text": txt,
                })
        has_media = False
        try:
            has_media = len(list(page.images)) > 0
        except Exception:
            pass
        pages.append({
            "page": i + 1,
            "width": round(w, 2),
            "height": round(h, 2),
            "raw_text": raw,
            "has_media": has_media,
            "blocks": blocks,
            "drawings": [],
            "extractor": "pypdf",
        })
    return "pypdf", pages

try:
    extractor, pages = extract_with_fitz()
except (ImportError, AttributeError):
    extractor, pages = extract_with_pypdf()

sys.stdout.buffer.write(json.dumps({"extractor": extractor, "pages": pages}, ensure_ascii=False).encode("utf-8"))
`

func extractPageLayoutsWithPython(ctx context.Context, pythonBin string, pdfPath string) ([]PageLayout, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	scriptFile, err := os.CreateTemp("", "layout_audit_*.py")
	if err != nil {
		return nil, "", fmt.Errorf("create layout audit script: %w", err)
	}
	scriptPath := scriptFile.Name()
	defer os.Remove(scriptPath)
	if _, err := scriptFile.WriteString(pythonExtractLayoutScript); err != nil {
		_ = scriptFile.Close()
		return nil, "", fmt.Errorf("write layout audit script: %w", err)
	}
	if err := scriptFile.Close(); err != nil {
		return nil, "", fmt.Errorf("close layout audit script: %w", err)
	}
	cmd := exec.CommandContext(ctx, pythonBin, scriptPath, pdfPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		diag := strings.TrimSpace(stderr.String())
		if diag == "" {
			diag = strings.TrimSpace(stdout.String())
		}
		return nil, "", fmt.Errorf("python pdf layout extract: %w (%s)", err, diag)
	}
	var payload struct {
		Extractor string       `json:"extractor"`
		Pages     []PageLayout `json:"pages"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		return nil, "", fmt.Errorf("decode python layout output: %w", err)
	}
	return payload.Pages, payload.Extractor, nil
}

func extractPageLayoutsWithRsc(pdfPath string) ([]PageLayout, error) {
	pageTexts, spans, err := (RscPDFTextExtractor{}).ExtractPageLayout(pdfPath)
	if err != nil {
		return nil, err
	}
	byPage := map[int][]TextSpan{}
	widthByPage := map[int]float64{}
	for _, sp := range spans {
		byPage[sp.Page] = append(byPage[sp.Page], sp)
		if sp.PageWidth > 0 {
			widthByPage[sp.Page] = sp.PageWidth
		}
	}
	pages := make([]PageLayout, 0, len(pageTexts))
	for i, txt := range pageTexts {
		pNum := i + 1
		w := widthByPage[pNum]
		if w <= 0 {
			w = 595.28
		}
		h := 841.89
		var blocks []PageBlock
		for _, sp := range byPage[pNum] {
			clean := strings.TrimSpace(sp.Text)
			if clean == "" {
				continue
			}
			fs := sp.FontSize
			if fs <= 0 || fs > 96 {
				fs = 10.5
			}
			y1 := h - sp.Y
			y0 := y1 - fs
			if y0 < 0 {
				y0 = 0
			}
			if y1 > h {
				y1 = h
			}
			blocks = append(blocks, PageBlock{
				Text: clean,
				X0:   sp.X,
				Y0:   y0,
				X1:   sp.X + sp.Width,
				Y1:   y1,
			})
		}
		pages = append(pages, PageLayout{
			Page:      pNum,
			Width:     w,
			Height:    h,
			RawText:   txt,
			Blocks:    blocks,
			Extractor: "rsc",
		})
	}
	return pages, nil
}

// AuditPDFPages 对提取出的页面布局结构执行 6 项通用版面体检。
func AuditPDFPages(pages []PageLayout, opts LayoutAuditOptions) LayoutAuditReport {
	report := LayoutAuditReport{
		PageCount: len(pages),
		Passed:    true,
	}
	if len(pages) == 0 {
		return report
	}
	report.Extractor = pages[0].Extractor
	marginMin := opts.MarginMinPt
	if marginMin <= 0 {
		marginMin = 28.0
	}

	inTOCSection := false
	for idx, p := range pages {
		w := p.Width
		h := p.Height
		if w <= 0 {
			w = 595.28
		}
		if h <= 0 {
			h = 841.89
		}
		headerCutoff := 75.0
		footerCutoff := h - 60.0

		var bodyBlocks []PageBlock
		var footerBlocks []PageBlock
		var bodyTexts []string
		for _, b := range p.Blocks {
			txt := strings.TrimSpace(b.Text)
			if txt == "" {
				continue
			}
			if b.Y1 < headerCutoff {
				continue
			}
			if b.Y0 > footerCutoff {
				footerBlocks = append(footerBlocks, b)
				continue
			}
			bodyBlocks = append(bodyBlocks, b)
			bodyTexts = append(bodyTexts, txt)
		}

		var bodyDrawings []PageRect
		for _, d := range p.Drawings {
			dw := d.X1 - d.X0
			dh := d.Y1 - d.Y0
			if dw < 24 || dh < 24 {
				continue
			}
			if dw > w*0.96 && dh > h*0.96 {
				continue
			}
			if d.Y1 >= headerCutoff && d.Y0 <= footerCutoff {
				bodyDrawings = append(bodyDrawings, d)
			}
		}

		// 1. 域报错体检
		fullLower := strings.ToLower(p.RawText + "\n" + strings.Join(bodyTexts, "\n"))
		for _, errNeedle := range layoutFieldErrorTexts {
			if strings.Contains(fullLower, errNeedle) {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_field_error",
					Severity:    SeverityError,
					Page:        p.Page,
					Message:     fmt.Sprintf("第 %d 页存在域引用错误（%s）", p.Page, errNeedle),
					AutoFixable: true,
					Target:      fmt.Sprintf("page:%d", p.Page),
					AnchorText:  errNeedle,
				})
				break
			}
		}

		compactBody := compactAuditText(strings.Join(bodyTexts, ""))
		if compactBody == "" && len(bodyTexts) == 0 && p.RawText != "" && len(p.Blocks) == 0 {
			compactBody = compactAuditText(p.RawText)
		}

		// 2. 纯空白页体检（剔除页眉页脚区后既无文本也无图形/图片）
		if compactBody == "" && !p.HasMedia && len(bodyDrawings) == 0 {
			report.Defects = append(report.Defects, LayoutDefect{
				Kind:        "rendered_blank_page",
				Severity:    SeverityError,
				Page:        p.Page,
				Message:     fmt.Sprintf("第 %d 页正文区为空白页", p.Page),
				AutoFixable: true,
				Target:      fmt.Sprintf("page:%d", p.Page),
			})
			continue
		}

		// 3. 孤立标题页体检（非封面、非末页，上方仅残存单个短标题且无图无正文，下方大面积留白）
		if p.Page > 1 && idx+1 < len(pages) && !p.HasMedia && len(bodyDrawings) == 0 && len(bodyBlocks) > 0 && len(bodyBlocks) <= 2 {
			runeCount := len([]rune(compactBody))
			maxY1 := 0.0
			for _, b := range bodyBlocks {
				if b.Y1 > maxY1 {
					maxY1 = b.Y1
				}
			}
			if runeCount > 0 && runeCount <= 16 && maxY1 < h*0.42 && layoutIsolatedHeadingPattern.MatchString(strings.ToLower(compactBody)) {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_isolated_heading_page",
					Severity:    SeverityError,
					Page:        p.Page,
					Message:     fmt.Sprintf("第 %d 页存在孤立标题页（%q 单独占页，下方留白）", p.Page, compactBody),
					AutoFixable: true,
					Target:      fmt.Sprintf("page:%d", p.Page),
					AnchorText:  compactBody,
				})
			}
		}

		// 4. 目录页脚漏页码体检
		hasTOCHeading := strings.Contains(compactBody, "目录") || strings.Contains(compactBody, "目次")
		hasTOCDotEntry := false
		for _, bt := range bodyTexts {
			if layoutTOCDotLeaderPattern.MatchString(strings.TrimSpace(bt)) {
				hasTOCDotEntry = true
				break
			}
		}
		isTOCPage := false
		if hasTOCHeading && (hasTOCDotEntry || len([]rune(compactBody)) <= 12) {
			isTOCPage = true
			inTOCSection = true
		} else if inTOCSection && hasTOCDotEntry {
			isTOCPage = true
		} else if !hasTOCDotEntry && compactBody != "" {
			inTOCSection = false
		}
		if opts.TOCNoFooter && isTOCPage {
			for _, fb := range footerBlocks {
				if footerHasPageNumberToken(fb.Text) {
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:        "rendered_toc_footer_leak",
						Severity:    SeverityError,
						Page:        p.Page,
						Message:     fmt.Sprintf("第 %d 页目录页脚误残留页码 %q", p.Page, strings.TrimSpace(fb.Text)),
						AutoFixable: true,
						Target:      fmt.Sprintf("page:%d", p.Page),
					})
					break
				}
			}
		}
		if opts.CheckCoverFooter && p.Page == 1 {
			for _, fb := range footerBlocks {
				if footerHasPageNumberToken(fb.Text) {
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:        "rendered_cover_footer_leak",
						Severity:    SeverityError,
						Page:        p.Page,
						Message:     fmt.Sprintf("第 %d 页封面页脚误残留页码 %q", p.Page, strings.TrimSpace(fb.Text)),
						AutoFixable: true,
						Target:      "page:1",
					})
					break
				}
			}
		}

		// 5a. 图形/流程图越界体检（超出安全边距）
		for _, d := range bodyDrawings {
			if (d.X1-d.X0) >= 60 && (d.Y1-d.Y0) >= 40 {
				if d.X0 < marginMin-4 || d.X1 > w-marginMin+4 || d.Y1 > h-marginMin+4 {
					ratio := computeOverflowScaleRatio(d, w, h, marginMin)
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:          "rendered_figure_split_or_overflow",
						Severity:      SeverityError,
						Page:          p.Page,
						Message:       fmt.Sprintf("第 %d 页存在图形包围盒越出安全版心边距 (x:[%.1f,%.1f], y:[%.1f,%.1f])", p.Page, d.X0, d.X1, d.Y0, d.Y1),
						AutoFixable:   true,
						Target:        fmt.Sprintf("page:%d", p.Page),
						OverflowRatio: ratio,
					})
					break
				}
			}
		}

		// 6. 表格窄列异常竖排折行体检（仅在结构化坐标提取 pymupdf/fitz/pypdf 下启用，防止 rsc 逐字拆 span 误报）
		if (p.Extractor == "pymupdf" || p.Extractor == "fitz" || p.Extractor == "pypdf") && hasCrampedTableVerticalWrap(bodyBlocks) {
			report.Defects = append(report.Defects, LayoutDefect{
				Kind:        "rendered_table_narrow_wrap",
				Severity:    SeverityError,
				Page:        p.Page,
				Message:     fmt.Sprintf("第 %d 页检测到表格窄列异常竖排折行碎片", p.Page),
				AutoFixable: true,
				Target:      fmt.Sprintf("page:%d", p.Page),
				AnchorText:  extractTableAnchorKeywords(bodyTexts),
			})
		}
	}

	// 5b. 流程图/组图首尾节点跨页拆断体检
	for _, lm := range opts.FigureLandmarks {
		startNeedle := compactAuditText(lm.StartText)
		endNeedle := compactAuditText(lm.EndText)
		if startNeedle == "" || endNeedle == "" {
			continue
		}
		startPage, endPage := 0, 0
		for _, p := range pages {
			var txtBuilder strings.Builder
			for _, b := range p.Blocks {
				if b.Y1 >= 75 && b.Y0 <= p.Height-60 {
					txtBuilder.WriteString(b.Text)
				}
			}
			compact := compactAuditText(txtBuilder.String())
			if compact == "" {
				compact = compactAuditText(p.RawText)
			}
			if startPage == 0 && strings.Contains(compact, startNeedle) {
				startPage = p.Page
			}
			if strings.Contains(compact, endNeedle) {
				endPage = p.Page
			}
		}
		if startPage > 0 && endPage > 0 && startPage != endPage {
			report.Defects = append(report.Defects, LayoutDefect{
				Kind:          "rendered_figure_split_or_overflow",
				Severity:      SeverityError,
				Page:          startPage,
				Pages:         []int{startPage, endPage},
				Message:       fmt.Sprintf("图形/流程图 %q 跨越第 %d 页与第 %d 页被拆断", lm.Name, startPage, endPage),
				AutoFixable:   true,
				Target:        fmt.Sprintf("page:%d-%d", startPage, endPage),
				AnchorText:    lm.StartText,
				OverflowRatio: 0.82,
			})
		}
	}

	report.Passed = len(report.Defects) == 0
	return report
}

func footerHasPageNumberToken(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	for _, tok := range strings.Fields(trimmed) {
		if layoutRomanPagePattern.MatchString(tok) {
			return true
		}
	}
	return false
}

func hasCrampedTableVerticalWrap(blocks []PageBlock) bool {
	// 按视觉行拆分再统计孤立续行碎片：例如前一行以 '(' / '.' / '=' 结尾或窄小碎片紧接同 X 列 ".17" / ")" / "2)"
	type lineItem struct {
		text string
		x0   float64
		y0   float64
	}
	var lines []lineItem
	for _, b := range blocks {
		for idx, rawLine := range strings.Split(b.Text, "\n") {
			t := strings.TrimSpace(rawLine)
			if t == "" {
				continue
			}
			lines = append(lines, lineItem{text: t, x0: b.X0, y0: b.Y0 + float64(idx)*12.0})
		}
	}
	if len(lines) < 6 {
		return false
	}
	sort.SliceStable(lines, func(i, j int) bool {
		if abs(lines[i].x0-lines[j].x0) > 16.0 {
			return lines[i].x0 < lines[j].x0
		}
		return lines[i].y0 < lines[j].y0
	})

	crampedHits := 0
	for i := 1; i < len(lines); i++ {
		prev := lines[i-1]
		cur := lines[i]
		if abs(prev.x0-cur.x0) > 18.0 {
			continue
		}
		dy := cur.y0 - prev.y0
		if dy < 0 || dy > 26.0 {
			continue
		}
		// 典型被首行缩进挤爆的特征：小数点打头（".17"）、孤立闭括号（")", "）"）、数字尾括号（"2)"）或 "(" 结尾紧跟短小数
		if strings.HasPrefix(cur.text, ".") || cur.text == ")" || cur.text == "）" ||
			(strings.HasSuffix(cur.text, ")") && len([]rune(cur.text)) <= 3 && (strings.HasSuffix(prev.text, "(") || strings.Contains(prev.text, "("))) ||
			(strings.HasSuffix(prev.text, "(") && layoutWrapFragPattern.MatchString(cur.text)) {
			crampedHits++
		}
	}
	return crampedHits >= 3
}

func compactAuditText(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func computeOverflowScaleRatio(d PageRect, pageW, pageH, marginMin float64) float64 {
	safeW := pageW - 2*marginMin
	safeH := (pageH - 2*marginMin) * 0.90
	dw := d.X1 - d.X0
	dh := d.Y1 - d.Y0
	ratio := 0.90
	if dw > 0 && safeW > 0 && dw > safeW {
		if r := safeW / dw; r < ratio {
			ratio = r
		}
	}
	if dh > 0 && safeH > 0 && dh > safeH {
		if r := safeH / dh; r < ratio {
			ratio = r
		}
	}
	if ratio < 0.55 {
		return 0.55
	}
	if ratio > 0.95 {
		return 0.95
	}
	return ratio
}

func extractTableAnchorKeywords(bodyTexts []string) string {
	var picked []string
	seen := map[string]bool{}
	for _, raw := range bodyTexts {
		for _, line := range strings.Split(raw, "\n") {
			c := compactAuditText(line)
			n := len([]rune(c))
			if n < 3 || n > 24 || seen[c] {
				continue
			}
			if layoutWrapFragPattern.MatchString(c) {
				continue
			}
			seen[c] = true
			picked = append(picked, c)
			if len(picked) >= 4 {
				return strings.Join(picked, "|")
			}
		}
	}
	return strings.Join(picked, "|")
}
