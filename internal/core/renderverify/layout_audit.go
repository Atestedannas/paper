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
	"strconv"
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
	TOCNoFooter               bool                 `json:"toc_no_footer,omitempty"`
	CheckCoverFooter          bool                 `json:"check_cover_footer,omitempty"`
	CheckCaptionOrphan        bool                 `json:"check_caption_orphan,omitempty"`
	CheckPageNumberContinuity bool                 `json:"check_page_number_continuity,omitempty"`
	CheckTOCPageConsistency   bool                 `json:"check_toc_page_consistency,omitempty"`
	CheckBottomOrphanHeading  bool                 `json:"check_bottom_orphan_heading,omitempty"`
	CheckHeaderFooterVisual   bool                 `json:"check_header_footer_visual,omitempty"`
	CheckCoverOverflow        bool                 `json:"check_cover_overflow,omitempty"`
	CheckDrawingTextOverflow  bool                 `json:"check_drawing_text_overflow,omitempty"`
	ExpectBodyPageStart       int                  `json:"expect_body_page_start,omitempty"`
	MarginMinPt               float64              `json:"margin_min_pt,omitempty"`
	FigureLandmarks           []FigureLandmarkRule `json:"figure_landmarks,omitempty"`
	PythonBin                 string               `json:"python_bin,omitempty"`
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
		"error: reference source not found",
		"error! bookmark not defined",
		"error: bookmark not defined",
	}
	layoutIsolatedHeadingPattern = regexp.MustCompile(`^(?:目录|目次|参考文献|致谢|谢辞|摘要|引言|绪论|结论|附录[A-Za-z0-9一二三四]?|abstract)$`)
	layoutRomanPagePattern       = regexp.MustCompile(`(?i)^[IVXLCDM]{1,7}$`)
	layoutTOCDotLeaderPattern    = regexp.MustCompile(`(?:……|\.{3,})\s*(?:\d+|[IVXLCDM]+)?$`)
	layoutTOCOrphanLeaderLinePat = regexp.MustCompile(`^(?:\.{6,}|……{2,}|…{4,})\s*(?:\d+|[IVXLCDM]+)$`)
	layoutWrapFragPattern        = regexp.MustCompile(`^(?:\.\d+|\d+\.|[)）\]%]+|\d{1,2}|[0-9a-zA-Z=<>≤≥+\-]+\(?)$`)
	layoutFigCaptionPrefixPat    = regexp.MustCompile(`(?i)^(?:图\s*\d+(?:[-.．]\d+)?|(?:figure|fig\.?)\s*\d+(?:[-.．]\d+)?)`)
	layoutTblCaptionPrefixPat    = regexp.MustCompile(`^表\s*\d+(?:[-.．]\d+)?`)
	layoutArabicFooterPat        = regexp.MustCompile(`(?:第\s*(\d+)\s*页|^\s*[-—–]?\s*(\d+)\s*[-—–]?\s*$)`)
	layoutTOCArabicEntryPat      = regexp.MustCompile(`^(.*?)\s*(?:……|\.{3,}|…{2,})\s*(\d+)\s*$`)
	layoutBottomHeadingPat       = regexp.MustCompile(`^(?:第\s*[一二三四五六七八九十百零\d]+\s*[章节篇]|[1-9]\d{0,2}(?:\.\d+){0,3}\s+\S|[一二三四五六七八九十]+[、.．]\s*\S|参考文献$|致\s*谢$|谢\s*辞$|结\s*论$|总\s*结$|摘\s*要$|引\s*言$|绪\s*论$|附\s*录\s*[A-Za-z0-9一二三四]?)`)
	layoutHeaderBadTokens        = []string{"XXX", "××", "202X", "双击页眉", "修改此处", "楷体小5", "宋体小5", "宋体五号", "（居中", "小四号）", "小五号）", "符号和缩略语说明"}
	layoutCoverMarkerPat         = regexp.MustCompile(`(?:本科毕业论文|毕业设计|学位论文|学\s*号|指导教师|学院|大学)`)
	layoutCoverUnresolvedPattern = regexp.MustCompile(`(?:本科毕业论文\s*/\s*设计|论文\s*/\s*设计|202[Xx]\s*年|X{4,})`)
	layoutFrontSectionMarkerPat  = regexp.MustCompile(`(?i)(?:摘\s*要|abstract|目\s*录|目\s*次|声明|承诺|授权|参考文献|致\s*谢|绪\s*论|引\s*言|^第\s*[一1]\s*章|^1\s+\S)`)
	layoutDBColumnTypePat        = regexp.MustCompile(`(?i)\b(?:varchar|datetime|timestamp|bigint|tinyint|smallint|decimal|boolean|nvarchar|char\(\d+\))\b`)
	layoutPureIntTokenPat        = regexp.MustCompile(`^\d+$`)
)

func minCenterOffsetFromPaperOrBody(center, pageWidth float64, bodyBlocks []PageBlock) float64 {
	minOffset := abs(center - pageWidth/2.0)
	// 若模板存在非对称装订线（如 left=1800, right=1133, gutter=567），页眉/页脚居中于正文版心而非纸张物理中点，
	// 当正文块覆盖宽版心时，允许以版心中点为合法居中基准。
	if len(bodyBlocks) == 0 {
		return minOffset
	}
	minX0, maxX1 := pageWidth, 0.0
	for _, bb := range bodyBlocks {
		if bb.X1-bb.X0 < 20 {
			continue
		}
		if bb.X0 < minX0 {
			minX0 = bb.X0
		}
		if bb.X1 > maxX1 {
			maxX1 = bb.X1
		}
	}
	if maxX1-minX0 >= pageWidth*0.45 && minX0 >= 18.0 && maxX1 <= pageWidth-18.0 {
		contentOffset := abs(center - (minX0+maxX1)/2.0)
		if contentOffset < minOffset {
			minOffset = contentOffset
		}
	}
	return minOffset
}

func looksLikeTableDataRow(text string) bool {
	fields := strings.Fields(text)
	if len(fields) >= 4 && layoutPureIntTokenPat.MatchString(fields[0]) {
		return true
	}
	if layoutDBColumnTypePat.MatchString(text) {
		return true
	}
	yesNoCount := 0
	for _, f := range fields {
		if f == "是" || f == "否" {
			yesNoCount++
		}
	}
	return yesNoCount >= 2
}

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

		// 1. 域报错体检（覆盖正文、页眉与页脚所有块，捕获 LibreOffice 页眉 STYLEREF 报错）
		var allBlockTexts []string
		for _, b := range p.Blocks {
			if t := strings.TrimSpace(b.Text); t != "" {
				allBlockTexts = append(allBlockTexts, t)
			}
		}
		fullLower := strings.ToLower(p.RawText + "\n" + strings.Join(allBlockTexts, "\n"))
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
		// 封面未消歧模板占位检测（仅针对第 1 页非目录封面正文区）
		if p.Page == 1 && !isTOCPage && layoutCoverMarkerPat.MatchString(compactBody) {
			joinedBody := strings.Join(bodyTexts, " ")
			if m := layoutCoverUnresolvedPattern.FindString(joinedBody); m != "" {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_cover_unresolved_placeholder",
					Severity:    SeverityError,
					Page:        p.Page,
					Message:     fmt.Sprintf("封面残留未消歧模板字样或占位符（%q）", m),
					AutoFixable: false,
					Target:      "cover",
					AnchorText:  m,
				})
			}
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

	// 7~9. 人工级增强视觉检查（均按开关启用，且仅在具备结构化坐标提取时执行以防 rsc 误报）
	auditEnhancedLayoutRules(pages, opts, &report)
	if opts.CheckDrawingTextOverflow {
		auditDrawingTextOverflow(pages, &report)
	}

	report.Passed = len(report.Defects) == 0
	return report
}

type parsedLayoutPageInfo struct {
	page         PageLayout
	width        float64
	height       float64
	headerCut    float64
	footerCut    float64
	headerBlocks []PageBlock
	bodyBlocks   []PageBlock
	footerBlocks []PageBlock
	bodyDraw     []PageRect
	tableRuleYs  []float64
	footerText   string
	isTOCPage    bool
	arabicNum    int
	hasArabic    bool
	structured   bool
}

func auditEnhancedLayoutRules(pages []PageLayout, opts LayoutAuditOptions, report *LayoutAuditReport) {
	if !opts.CheckCaptionOrphan && !opts.CheckPageNumberContinuity && !opts.CheckTOCPageConsistency &&
		!opts.CheckBottomOrphanHeading && !opts.CheckHeaderFooterVisual && !opts.CheckCoverOverflow {
		return
	}
	infos := make([]parsedLayoutPageInfo, 0, len(pages))
	inTOC := false
	for _, p := range pages {
		w, h := p.Width, p.Height
		if w <= 0 {
			w = 595.28
		}
		if h <= 0 {
			h = 841.89
		}
		hCut := h * 0.085
		fCut := h * 0.905
		info := parsedLayoutPageInfo{
			page:       p,
			width:      w,
			height:     h,
			headerCut:  hCut,
			footerCut:  fCut,
			structured: p.Extractor == "pymupdf" || p.Extractor == "fitz" || p.Extractor == "pypdf",
		}
		var footerParts []string
		var bodyTextBuf strings.Builder
		hasTOCDot := false
		for _, b := range p.Blocks {
			txt := strings.TrimSpace(b.Text)
			if txt == "" {
				continue
			}
			if b.Y1 < hCut {
				info.headerBlocks = append(info.headerBlocks, b)
				continue
			}
			if b.Y0 > fCut {
				info.footerBlocks = append(info.footerBlocks, b)
				footerParts = append(footerParts, txt)
				continue
			}
			info.bodyBlocks = append(info.bodyBlocks, b)
			bodyTextBuf.WriteString(txt)
			if layoutTOCDotLeaderPattern.MatchString(txt) {
				hasTOCDot = true
			}
		}
		sort.SliceStable(info.bodyBlocks, func(i, j int) bool {
			return info.bodyBlocks[i].Y0 < info.bodyBlocks[j].Y0
		})
		for _, d := range p.Drawings {
			dw := d.X1 - d.X0
			dh := d.Y1 - d.Y0
			if dw >= w*0.35 && dh <= 6 && d.Y1 >= hCut && d.Y0 <= fCut {
				info.tableRuleYs = append(info.tableRuleYs, (d.Y0+d.Y1)/2.0)
			}
			if dw >= 24 && dh >= 24 && !(dw > w*0.96 && dh > h*0.96) {
				if d.Y1 >= hCut && d.Y0 <= fCut {
					info.bodyDraw = append(info.bodyDraw, d)
				}
			}
		}
		compact := compactAuditText(bodyTextBuf.String())
		hasTOCHead := strings.Contains(compact, "目录") || strings.Contains(compact, "目次")
		if hasTOCHead && (hasTOCDot || len([]rune(compact)) <= 12) {
			info.isTOCPage = true
			inTOC = true
		} else if inTOC && hasTOCDot {
			info.isTOCPage = true
		} else if !hasTOCDot && compact != "" {
			inTOC = false
		}
		info.footerText = strings.TrimSpace(strings.Join(footerParts, " "))
		// 先从底部向上逐块、逐行解析页码（避免正文底行与页码合并为同一块，如 "1）前端代码：\n26"，导致页码漏检）
		for fi := len(footerParts) - 1; fi >= 0 && !info.hasArabic; fi-- {
			lines := strings.Split(footerParts[fi], "\n")
			for li := len(lines) - 1; li >= 0; li-- {
				if n, ok := parseArabicFooterPageNumber(lines[li]); ok {
					info.arabicNum = n
					info.hasArabic = true
					break
				}
			}
		}
		if !info.hasArabic {
			if n, ok := parseArabicFooterPageNumber(info.footerText); ok {
				info.arabicNum = n
				info.hasArabic = true
			}
		}
		if !info.hasArabic && strings.TrimSpace(p.RawText) != "" {
			if n, ok := parseTrailingRawChineseFooterPage(p.RawText); ok {
				info.arabicNum = n
				info.hasArabic = true
			}
		}
		infos = append(infos, info)
	}

	// 规则 7：图题/表题与对应图/表跨页分离
	if opts.CheckCaptionOrphan {
		for i, info := range infos {
			if !info.structured || len(info.bodyBlocks) == 0 || info.isTOCPage {
				continue
			}
			// 7a. 表题落在页底最后 1 块且下方无任何表格/图形/正文行
			last := info.bodyBlocks[len(info.bodyBlocks)-1]
			lastTxt := strings.TrimSpace(strings.ReplaceAll(last.Text, "\n", " "))
			if last.Y1 > info.height*0.78 && len([]rune(lastTxt)) <= 80 && layoutTblCaptionPrefixPat.MatchString(lastTxt) && !strings.HasSuffix(lastTxt, "。") {
				hasBelowDraw := false
				for _, d := range info.bodyDraw {
					if d.Y0 >= last.Y0-4 {
						hasBelowDraw = true
						break
					}
				}
				if !hasBelowDraw && i+1 < len(infos) {
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:        "rendered_caption_orphan",
						Severity:    SeverityError,
						Page:        info.page.Page,
						Pages:       []int{info.page.Page, infos[i+1].page.Page},
						Message:     fmt.Sprintf("第 %d 页表题 %q 孤立落在页底，与紧随表格跨页分离", info.page.Page, lastTxt),
						AutoFixable: true,
						Target:      fmt.Sprintf("page:%d", info.page.Page),
						AnchorText:  lastTxt,
					})
				}
			}
			// 7b. 图题孤立落在页首第 1 块且上方无图、而上一页底部存在图
			if i > 0 {
				first := info.bodyBlocks[0]
				firstTxt := strings.TrimSpace(strings.ReplaceAll(first.Text, "\n", " "))
				if first.Y0 < info.height*0.22 && len([]rune(firstTxt)) <= 100 && layoutFigCaptionPrefixPat.MatchString(firstTxt) && !strings.HasSuffix(firstTxt, "。") {
					prev := infos[i-1]
					prevBottomHasMedia := false
					for _, d := range prev.bodyDraw {
						if d.Y1 > prev.height*0.60 {
							prevBottomHasMedia = true
							break
						}
					}
					curTopHasMedia := false
					for _, d := range info.bodyDraw {
						if d.Y1 <= first.Y0+6 {
							curTopHasMedia = true
							break
						}
					}
					if prevBottomHasMedia && !curTopHasMedia {
						report.Defects = append(report.Defects, LayoutDefect{
							Kind:        "rendered_caption_orphan",
							Severity:    SeverityError,
							Page:        info.page.Page,
							Pages:       []int{prev.page.Page, info.page.Page},
							Message:     fmt.Sprintf("第 %d 页图题 %q 与第 %d 页底部图片跨页分离", info.page.Page, firstTxt, prev.page.Page),
							AutoFixable: true,
							Target:      fmt.Sprintf("page:%d", info.page.Page),
							AnchorText:  firstTxt,
						})
					}
				}
			}
		}
	}

	// 规则 8：正文阿拉伯页码起始值与连续性校验
	if opts.CheckPageNumberContinuity {
		firstBodySeen := false
		prevArabic := 0
		prevPhysPage := 0
		for _, info := range infos {
			if !info.structured || info.isTOCPage || !info.hasArabic {
				continue
			}
			if !firstBodySeen {
				firstBodySeen = true
				if opts.ExpectBodyPageStart > 0 && info.arabicNum != opts.ExpectBodyPageStart {
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:        "rendered_page_number_discontinuity",
						Severity:    SeverityWarning,
						Page:        info.page.Page,
						Message:     fmt.Sprintf("第 %d 页正文起始页码为 %d，预期为 %d", info.page.Page, info.arabicNum, opts.ExpectBodyPageStart),
						AutoFixable: false,
						Target:      fmt.Sprintf("page:%d", info.page.Page),
					})
				}
			} else if info.arabicNum != prevArabic+1 {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_page_number_discontinuity",
					Severity:    SeverityWarning,
					Page:        info.page.Page,
					Pages:       []int{prevPhysPage, info.page.Page},
					Message:     fmt.Sprintf("第 %d 页页码不连续（上一页 %d -> 当前页 %d）", info.page.Page, prevArabic, info.arabicNum),
					AutoFixable: false,
					Target:      fmt.Sprintf("page:%d", info.page.Page),
				})
			}
			prevArabic = info.arabicNum
			prevPhysPage = info.page.Page
		}
	}

	// 规则 9：目录宣称页码与章节实际渲染页码一致性校验
	if opts.CheckTOCPageConsistency {
		type tocEntryClaim struct {
			title   string
			compact string
			page    int
			tocPhys int
		}
		var claims []tocEntryClaim
		for _, info := range infos {
			if !info.structured || !info.isTOCPage {
				continue
			}
			for _, b := range info.bodyBlocks {
				for _, line := range strings.Split(b.Text, "\n") {
					m := layoutTOCArabicEntryPat.FindStringSubmatch(strings.TrimSpace(line))
					if len(m) != 3 {
						continue
					}
					title := strings.TrimSpace(m[1])
					pg, err := strconv.Atoi(m[2])
					comp := compactAuditText(title)
					if err == nil && pg > 0 && len([]rune(comp)) >= 2 {
						claims = append(claims, tocEntryClaim{title: title, compact: comp, page: pg, tocPhys: info.page.Page})
					}
				}
			}
		}
		if len(claims) > 0 {
			for _, cl := range claims {
				var matchedPages []int
				for _, info := range infos {
					if info.isTOCPage || !info.hasArabic || info.page.Page <= cl.tocPhys {
						continue
					}
					hit := false
					for _, b := range info.bodyBlocks {
						for _, line := range strings.Split(b.Text, "\n") {
							lc := compactAuditText(line)
							if lc == cl.compact || (len([]rune(cl.compact)) >= 4 && strings.HasPrefix(lc, cl.compact) && len([]rune(lc)) <= len([]rune(cl.compact))+2) {
								hit = true
								break
							}
						}
						if hit {
							break
						}
					}
					if hit {
						matchedPages = append(matchedPages, info.arabicNum)
					}
				}
				if len(matchedPages) == 1 && matchedPages[0] != cl.page {
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:        "rendered_toc_page_mismatch",
						Severity:    SeverityWarning,
						Page:        cl.tocPhys,
						Message:     fmt.Sprintf("目录条目 %q 标注页码 %d，实际渲染在第 %d 页", cl.title, cl.page, matchedPages[0]),
						AutoFixable: true,
						Target:      fmt.Sprintf("page:%d", cl.tocPhys),
						AnchorText:  cl.title,
					})
				}
			}
		}
		// 目录右端页码列对齐漂移检查
		for _, info := range infos {
			if !info.structured || !info.isTOCPage {
				continue
			}
			var rightEdges []float64
			for _, b := range info.bodyBlocks {
				if layoutTOCArabicEntryPat.MatchString(strings.TrimSpace(strings.ReplaceAll(b.Text, "\n", " "))) {
					rightEdges = append(rightEdges, b.X1)
				}
			}
			if len(rightEdges) < 3 {
				continue
			}
			sorted := append([]float64(nil), rightEdges...)
			sort.Float64s(sorted)
			median := sorted[len(sorted)/2]
			driftCount := 0
			for _, x1 := range rightEdges {
				if abs(x1-median) > 24.0 {
					driftCount++
				}
			}
			if driftCount >= 2 {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_toc_alignment_drift",
					Severity:    SeverityWarning,
					Page:        info.page.Page,
					Message:     fmt.Sprintf("第 %d 页目录右端页码列存在 %d 条明显错位（中位数 x1=%.1f）", info.page.Page, driftCount, median),
					AutoFixable: true,
					Target:      fmt.Sprintf("page:%d", info.page.Page),
				})
			}
		}
		// 目录孤立引导点行检查（整行仅剩引导点与页码、无任何标题文字；独立遍历避免被 len(rightEdges)<3 跳过）
		for _, info := range infos {
			if !info.structured || !info.isTOCPage {
				continue
			}
			for bi, b := range info.bodyBlocks {
				foundOrphan := false
				lines := strings.Split(b.Text, "\n")
				prevNonEmpty := ""
				for _, line := range lines {
					trimmedLine := strings.TrimSpace(line)
					if trimmedLine == "" {
						continue
					}
					if layoutTOCOrphanLeaderLinePat.MatchString(trimmedLine) {
						isFalseSplit := false
						if prevNonEmpty == "" {
							// 情形 A：独立块/块首行，检查同页是否存在同一视觉行左侧的标题块（PyMuPDF 横向拆块）
							for oj, other := range info.bodyBlocks {
								if oj == bi || strings.TrimSpace(other.Text) == "" {
									continue
								}
								if abs(other.Y0-b.Y0) <= 8.0 && other.X1 <= b.X0+8.0 {
									isFalseSplit = true
									break
								}
							}
						} else if len([]rune(prevNonEmpty)) < 14 {
							// 情形 B：块内非首行且前驱行极短（如 Abstract/Contents 因大字号基线差被拆行）
							isFalseSplit = true
						}
						if !isFalseSplit {
							report.Defects = append(report.Defects, LayoutDefect{
								Kind:        "rendered_toc_orphan_leader_line",
								Severity:    SeverityWarning,
								Page:        info.page.Page,
								Message:     fmt.Sprintf("第 %d 页目录存在孤立引导点行（仅剩点线与页码 %q）", info.page.Page, trimmedLine),
								AutoFixable: true,
								Target:      fmt.Sprintf("page:%d", info.page.Page),
							})
							foundOrphan = true
							break
						}
					}
					prevNonEmpty = trimmedLine
				}
				if foundOrphan {
					break
				}
			}
		}
	}

	// 规则 10：页底孤立标题（标题留在页尾、正文掉到下一页）
	if opts.CheckBottomOrphanHeading {
		for i, info := range infos {
			if !info.structured || info.isTOCPage || len(info.bodyBlocks) == 0 || i+1 >= len(infos) || info.page.Page == 1 {
				continue
			}
			last := info.bodyBlocks[len(info.bodyBlocks)-1]
			lastTxt := strings.TrimSpace(strings.ReplaceAll(last.Text, "\n", " "))
			rc := len([]rune(lastTxt))
			if last.Y0 <= info.height*0.76 || rc < 2 || rc > 45 {
				continue
			}
			if strings.HasSuffix(lastTxt, "。") || strings.HasSuffix(lastTxt, "！") || strings.HasSuffix(lastTxt, "？") || strings.HasSuffix(lastTxt, ".") {
				continue
			}
			if layoutTblCaptionPrefixPat.MatchString(lastTxt) || layoutFigCaptionPrefixPat.MatchString(lastTxt) || looksLikeTableDataRow(lastTxt) {
				continue
			}
			if !layoutBottomHeadingPat.MatchString(lastTxt) || looksLikeProseNotHeading(lastTxt) {
				continue
			}
			hasBelowDraw := false
			for _, d := range info.bodyDraw {
				if d.Y0 >= last.Y0-4 {
					hasBelowDraw = true
					break
				}
			}
			// 若末块下方紧贴表格水平封底线，或位于表格非首列且同页存在表题，视为表格数据行而非孤立标题
			looksLikeTableBottomRow := false
			for _, ry := range info.tableRuleYs {
				if ry >= last.Y0-4 && ry <= last.Y1+16 {
					looksLikeTableBottomRow = true
					break
				}
			}
			if !looksLikeTableBottomRow {
				// 若末块同一水平行还存在 >= 1 个横向分离的非空块（共 >= 2 块，多列表格典型特征），判定为表格数据行
				sameRowPeers := 0
				for oj, other := range info.bodyBlocks {
					if oj == len(info.bodyBlocks)-1 || strings.TrimSpace(other.Text) == "" {
						continue
					}
					if abs(other.Y0-last.Y0) <= 10.0 && (other.X0 >= last.X1-2.0 || last.X0 >= other.X1-2.0) {
						sameRowPeers++
					}
				}
				if sameRowPeers >= 1 {
					looksLikeTableBottomRow = true
				}
			}
			if !looksLikeTableBottomRow && last.X0 > info.width*0.28 {
				blockCenter := (last.X0 + last.X1) / 2.0
				if abs(blockCenter-info.width/2.0) > 20.0 {
					for _, bb := range info.bodyBlocks {
						bt := strings.TrimSpace(bb.Text)
						if layoutTblCaptionPrefixPat.MatchString(bt) || strings.HasPrefix(bt, "续表") {
							looksLikeTableBottomRow = true
							break
						}
					}
				}
			}
			if !hasBelowDraw && !looksLikeTableBottomRow {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_bottom_orphan_heading",
					Severity:    SeverityError,
					Page:        info.page.Page,
					Pages:       []int{info.page.Page, infos[i+1].page.Page},
					Message:     fmt.Sprintf("第 %d 页页底出现孤立标题 %q，正文掉入下一页", info.page.Page, lastTxt),
					AutoFixable: true,
					Target:      fmt.Sprintf("page:%d", info.page.Page),
					AnchorText:  lastTxt,
				})
			}
		}
	}

	// 规则 11：页眉/页脚视觉体检（占位符、折行压正文、水平居中偏移、页脚贴底裁切）
	if opts.CheckHeaderFooterVisual {
		// 预先计算整篇文档宽正文页的版心中点中位数，避免非对称装订线的少字残尾页（如摘要尾页仅剩 2 行）误报页脚偏心
		var bodyCenters []float64
		for _, inf := range infos {
			if !inf.structured || inf.isTOCPage || len(inf.bodyBlocks) == 0 {
				continue
			}
			minX0, maxX1 := inf.width, 0.0
			for _, bb := range inf.bodyBlocks {
				if bb.X1-bb.X0 < 20 {
					continue
				}
				if bb.X0 < minX0 {
					minX0 = bb.X0
				}
				if bb.X1 > maxX1 {
					maxX1 = bb.X1
				}
			}
			if maxX1-minX0 >= inf.width*0.45 && minX0 >= 18.0 && maxX1 <= inf.width-18.0 {
				bodyCenters = append(bodyCenters, (minX0+maxX1)/2.0)
			}
		}
		hasDocBodyCenter := len(bodyCenters) >= 2
		docBodyCenter := 0.0
		if hasDocBodyCenter {
			sort.Float64s(bodyCenters)
			docBodyCenter = bodyCenters[len(bodyCenters)/2]
		}
		for _, info := range infos {
			if !info.structured {
				continue
			}
			// 页眉检查
			if len(info.headerBlocks) > 0 {
				maxHdrY1 := 0.0
				hdrDefect := ""
				for _, hb := range info.headerBlocks {
					if hb.Y1 > maxHdrY1 {
						maxHdrY1 = hb.Y1
					}
					htxt := strings.TrimSpace(hb.Text)
					compactHdr := compactAuditText(htxt)
					for _, tok := range layoutHeaderBadTokens {
						if strings.Contains(htxt, tok) || strings.Contains(compactHdr, tok) {
							hdrDefect = fmt.Sprintf("第 %d 页页眉残留占位符 %q: %q", info.page.Page, tok, htxt)
							break
						}
					}
					if hdrDefect == "" && (compactHdr == "论文题目" || compactHdr == "毕业论文题目" || compactHdr == "毕业设计题目") {
						hdrDefect = fmt.Sprintf("第 %d 页页眉残留模板占位题目 %q", info.page.Page, htxt)
					}
					if hdrDefect == "" && strings.Contains(htxt, "\n") && (hb.Y1-hb.Y0) > 28.0 {
						hdrDefect = fmt.Sprintf("第 %d 页页眉异常折行（高度 %.1fpt）: %q", info.page.Page, hb.Y1-hb.Y0, htxt)
					}
					if hdrDefect != "" {
						break
					}
				}
				if hdrDefect == "" && len(info.bodyBlocks) > 0 && info.bodyBlocks[0].Y0-maxHdrY1 < 3.0 {
					hdrDefect = fmt.Sprintf("第 %d 页页眉贴近/压住正文（间距 %.1fpt）", info.page.Page, info.bodyBlocks[0].Y0-maxHdrY1)
				}
				// 单块非左右分栏居中页眉偏移检查
				if hdrDefect == "" && len(info.headerBlocks) == 1 {
					hb := info.headerBlocks[0]
					htxt := strings.TrimSpace(hb.Text)
					bw := hb.X1 - hb.X0
					if !strings.Contains(htxt, "\n") && bw > 10 && bw < info.width*0.72 && hb.X0 > info.width*0.18 && hb.X1 < info.width*0.82 {
						center := (hb.X0 + hb.X1) / 2.0
						paperCenter := info.width / 2.0
						if minCenterOffsetFromPaperOrBody(center, info.width, info.bodyBlocks) > 18.0 {
							hdrDefect = fmt.Sprintf("第 %d 页居中页眉水平偏移 %.1fpt（中心=%.1f，页宽中点=%.1f）: %q", info.page.Page, center-paperCenter, center, paperCenter, htxt)
						}
					}
				}
				if hdrDefect != "" {
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:        "rendered_header_visual_defect",
						Severity:    SeverityError,
						Page:        info.page.Page,
						Message:     hdrDefect,
						AutoFixable: true,
						Target:      fmt.Sprintf("page:%d", info.page.Page),
					})
				}
			}
			// 页脚检查（单个居中页码块偏心或贴底裁切）
			if len(info.footerBlocks) == 1 {
				fb := info.footerBlocks[0]
				ftxt := strings.TrimSpace(fb.Text)
				bw := fb.X1 - fb.X0
				if footerHasPageNumberToken(ftxt) && bw > 2 && bw < info.width*0.45 && fb.X0 > info.width*0.25 && fb.X1 < info.width*0.75 {
					center := (fb.X0 + fb.X1) / 2.0
					if fb.Y1 > info.height-6.0 {
						report.Defects = append(report.Defects, LayoutDefect{
							Kind:        "rendered_footer_off_center",
							Severity:    SeverityWarning,
							Page:        info.page.Page,
							Message:     fmt.Sprintf("第 %d 页页脚贴近纸张底边可能被裁切（y1=%.1f，页高=%.1f）: %q", info.page.Page, fb.Y1, info.height, ftxt),
							AutoFixable: true,
							Target:      fmt.Sprintf("page:%d", info.page.Page),
						})
					} else {
						paperCenter := info.width / 2.0
						minOffset := minCenterOffsetFromPaperOrBody(center, info.width, info.bodyBlocks)
						if hasDocBodyCenter {
							if off := abs(center - docBodyCenter); off < minOffset {
								minOffset = off
							}
							if mirrorOff := abs(center - (info.width - docBodyCenter)); mirrorOff < minOffset {
								minOffset = mirrorOff
							}
						}
						if minOffset > 18.0 {
							report.Defects = append(report.Defects, LayoutDefect{
								Kind:        "rendered_footer_off_center",
								Severity:    SeverityWarning,
								Page:        info.page.Page,
								Message:     fmt.Sprintf("第 %d 页居中页脚水平偏移 %.1fpt（中心=%.1f，页宽中点=%.1f）: %q", info.page.Page, center-paperCenter, center, paperCenter, ftxt),
								AutoFixable: true,
								Target:      fmt.Sprintf("page:%d", info.page.Page),
							})
						}
					}
				}
			}
		}
	}

	// 规则 12：封面溢出残尾页体检（第 2 页仅有 <=2 块极短无图无章节标记尾巴）
	if opts.CheckCoverOverflow && len(infos) >= 2 && infos[0].structured && infos[1].structured {
		p1 := infos[0]
		p2 := infos[1]
		var p1Buf strings.Builder
		for _, b := range p1.bodyBlocks {
			p1Buf.WriteString(b.Text)
		}
		p1Compact := compactAuditText(p1Buf.String())
		if !p1.isTOCPage && layoutCoverMarkerPat.MatchString(p1Compact) &&
			!p2.isTOCPage && !p2.page.HasMedia && len(p2.bodyDraw) == 0 && len(p2.bodyBlocks) > 0 && len(p2.bodyBlocks) <= 2 {
			var p2Buf strings.Builder
			maxY1 := 0.0
			for _, b := range p2.bodyBlocks {
				p2Buf.WriteString(b.Text)
				if b.Y1 > maxY1 {
					maxY1 = b.Y1
				}
			}
			p2Compact := compactAuditText(p2Buf.String())
			if len([]rune(p2Compact)) > 0 && len([]rune(p2Compact)) <= 24 && maxY1 < p2.height*0.32 && !layoutFrontSectionMarkerPat.MatchString(p2Compact) {
				report.Defects = append(report.Defects, LayoutDefect{
					Kind:        "rendered_cover_overflow",
					Severity:    SeverityWarning,
					Page:        2,
					Pages:       []int{1, 2},
					Message:     fmt.Sprintf("封面疑似溢出到第 2 页形成残尾页（%q）", p2Compact),
					AutoFixable: true,
					Target:      "page:2",
					AnchorText:  p2Compact,
				})
			}
		}
	}
}

func parseArabicFooterPageNumber(text string) (int, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0, false
	}
	m := layoutArabicFooterPat.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return 0, false
	}
	numStr := m[1]
	if numStr == "" {
		numStr = m[2]
	}
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 || n > 2000 {
		return 0, false
	}
	return n, true
}

var layoutRawChineseTotalFooterPat = regexp.MustCompile(`第\s*(\d+)\s*页\s*共\s*\d+\s*页`)

// parseTrailingRawChineseFooterPage 在页脚坐标块与正文底行粘连时，兜底从 RawText 最后 2 个非空行提取中文总页脚页码。
func parseTrailingRawChineseFooterPage(rawText string) (int, bool) {
	rawLines := strings.Split(rawText, "\n")
	checked := 0
	for i := len(rawLines) - 1; i >= 0 && checked < 2; i-- {
		line := strings.TrimSpace(rawLines[i])
		if line == "" {
			continue
		}
		checked++
		if m := layoutRawChineseTotalFooterPat.FindStringSubmatch(line); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 2000 {
				return n, true
			}
		}
	}
	return 0, false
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

// looksLikeProseNotHeading 识别看似匹配章/节号前缀但实质为正文综述长句的行（如
// "第4 章：校园SNS 系统的实现，展示了..."），避免误报页底孤立标题。
func looksLikeProseNotHeading(text string) bool {
	if strings.ContainsAny(text, "，,；;。！？") {
		return true
	}
	if idx := strings.Index(text, "："); idx >= 0 {
		after := strings.TrimSpace(text[idx+len("："):])
		if len([]rune(after)) > 6 {
			return true
		}
	}
	return false
}

// auditDrawingTextOverflow 基于 PyMuPDF 几何坐标检测流程图/文本框等中等尺寸封闭绘图框内的短文本是否越界裁切。
// 仅在不存在更大外框完整包裹该文本块时上报 warning，防止误报外层分组大框内的子标签。
func auditDrawingTextOverflow(pages []PageLayout, report *LayoutAuditReport) {
	if report == nil {
		return
	}
	const tol = 4.0
	for _, p := range pages {
		if !strings.EqualFold(strings.TrimSpace(p.Extractor), "pymupdf") || len(p.Drawings) == 0 || len(p.Blocks) == 0 {
			continue
		}
		w := p.Width
		if w <= 0 {
			w = 595.28
		}
		h := p.Height
		if h <= 0 {
			h = 841.89
		}
		hCut := h * 0.085
		fCut := h * 0.905

		var boxes []PageRect
		for _, d := range p.Drawings {
			dw := d.X1 - d.X0
			dh := d.Y1 - d.Y0
			if dw < 40 || dw > w*0.85 || dh < 14 || dh > 140 {
				continue
			}
			if d.Y1 <= hCut || d.Y0 >= fCut {
				continue
			}
			boxes = append(boxes, d)
		}
		if len(boxes) == 0 {
			continue
		}

		for _, b := range p.Blocks {
			txt := compactAuditText(b.Text)
			runes := []rune(txt)
			if len(runes) == 0 || len(runes) > 40 || strings.Contains(txt, "。") {
				continue
			}
			if b.Y1 <= hCut || b.Y0 >= fCut {
				continue
			}
			bw := b.X1 - b.X0
			bh := b.Y1 - b.Y0
			if bw <= 0 || bh <= 0 {
				continue
			}
			bcx := (b.X0 + b.X1) / 2.0
			bcy := (b.Y0 + b.Y1) / 2.0

			// 若存在任意中等或大绘图框完整包裹该文本块，则不视为裁切越界
			containedByAny := false
			for _, d := range p.Drawings {
				dw := d.X1 - d.X0
				dh := d.Y1 - d.Y0
				if dw < 40 || dh < 14 || dw > w*0.92 || dh > h*0.85 {
					continue
				}
				if b.X0 >= d.X0-tol && b.X1 <= d.X1+tol && b.Y0 >= d.Y0-tol && b.Y1 <= d.Y1+tol {
					containedByAny = true
					break
				}
			}
			if containedByAny {
				continue
			}

			for _, d := range boxes {
				// 文本中心落在框内，或双向重叠比例 >= 60%
				centerInside := bcx >= d.X0 && bcx <= d.X1 && bcy >= d.Y0 && bcy <= d.Y1
				ovX := min(b.X1, d.X1) - max(b.X0, d.X0)
				ovY := min(b.Y1, d.Y1) - max(b.Y0, d.Y0)
				if !centerInside && (ovX <= 0 || ovY <= 0) {
					continue
				}
				if !centerInside {
					textArea := bw * bh
					boxArea := (d.X1 - d.X0) * (d.Y1 - d.Y0)
					if (ovX*ovY)/textArea < 0.60 && (ovX*ovY)/boxArea < 0.60 {
						continue
					}
				}
				if b.X0 < d.X0-tol || b.X1 > d.X1+tol || b.Y0 < d.Y0-tol || b.Y1 > d.Y1+tol {
					excerpt := txt
					if len(runes) > 24 {
						excerpt = string(runes[:24]) + "…"
					}
					report.Defects = append(report.Defects, LayoutDefect{
						Kind:       "rendered_drawing_text_overflow",
						Severity:   SeverityWarning,
						Page:       p.Page,
						Message:    fmt.Sprintf("第 %d 页绘图框内短文本 %q 疑似越界裁切", p.Page, excerpt),
						AnchorText: excerpt,
					})
					break
				}
			}
		}
	}
}
