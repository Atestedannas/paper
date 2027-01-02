package templateapply

import (
	"context"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const (
	defaultPageWidthTwips    = 11906
	defaultLeftMarginTwips   = 1800
	defaultRightMarginTwips  = 1800
	minPrintableWidthTwips   = 2880
	tableThreeLineTopSize    = 12 // 1.5pt fallback when template declares three-line in text only
	tableThreeLineHeaderSize = 8  // 1pt
	tableThreeLineBottomSize = 12 // 1.5pt
	longCellProseRunesThresh = 36
	overtallRowRunesThresh   = 220
)

var (
	tblElementPattern        = regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
	tblPropertiesPattern     = regexp.MustCompile(`(?s)<w:tblPr\b[^>]*>.*?</w:tblPr>|<w:tblPr\b[^>]*/>`)
	tblBordersBlockPattern   = regexp.MustCompile(`(?s)<w:tblBorders\b[^>]*>.*?</w:tblBorders>|<w:tblBorders\b[^>]*/>`)
	tblShdPattern            = regexp.MustCompile(`<w:shd\b[^>]*/>`)
	tblStylePattern          = regexp.MustCompile(`<w:tblStyle\b[^>]*/>`)
	tblLookPattern           = regexp.MustCompile(`<w:tblLook\b[^>]*/>`)
	tblRunHyperlinkRStyle    = regexp.MustCompile(`<w:rStyle\b[^>]*/>`)
	tblRunUnderlinePattern   = regexp.MustCompile(`<w:u\b[^>]*/>`)
	tblWidthPattern          = regexp.MustCompile(`<w:tblW\b([^>]*)/>`)
	tblFloatPattern          = regexp.MustCompile(`(?s)<w:tblpPr\b[^>]*>.*?</w:tblpPr>|<w:tblpPr\b[^>]*/>|<w:tblOverlap\b[^>]*/>`)
	tblJCElementPattern      = regexp.MustCompile(`<w:jc\b[^>]*/>`)
	tblGridPattern           = regexp.MustCompile(`(?s)<w:tblGrid\b[^>]*>.*?</w:tblGrid>`)
	tblGridColPattern        = regexp.MustCompile(`<w:gridCol\b([^>]*)/>`)
	tblRowPattern            = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	tblRowPropsPattern       = regexp.MustCompile(`(?s)<w:trPr\b[^>]*>.*?</w:trPr>|<w:trPr\b[^>]*/>`)
	tblCellPattern           = regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	tblCellPropsPattern      = regexp.MustCompile(`(?s)<w:tcPr\b[^>]*>.*?</w:tcPr>|<w:tcPr\b[^>]*/>`)
	tblCellWidthPattern      = regexp.MustCompile(`<w:tcW\b([^>]*)/>`)
	tblCellBordersPattern    = regexp.MustCompile(`(?s)<w:tcBorders\b[^>]*>.*?</w:tcBorders>|<w:tcBorders\b[^>]*/>`)
	tblGridSpanPattern       = regexp.MustCompile(`<w:gridSpan\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	tblParagraphPattern      = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	tblAttrWPattern          = regexp.MustCompile(`\bw:w="(\d+)"`)
	tblAttrTypePattern       = regexp.MustCompile(`\bw:type="([^"]+)"`)
	tblCaptionCheckPattern   = regexp.MustCompile(`(?i)^\s*(?:(?:续\s*)?表\s*\d+(?:[-.．]\d+)?\b|(?:continued\s+)?table\s*\d+(?:[-.．]\d+)?\b)`)
	englishTblCaptionPattern = regexp.MustCompile(`(?i)^\s*(?:continued\s+)?table\s*\d+(?:[-.．]\d+)?\b`)
	keepNextDisabledPattern  = regexp.MustCompile(`<w:keepNext\b[^>]*\bw:val="(?:0|false|off)"[^>]*/>`)
	figCaptionCheckPattern   = regexp.MustCompile(`(?i)^\s*(?:图\s*\d+(?:[-.．]\d+)?(?:\s|[^\d]|$)|(?:figure|fig\.?)\s*\d+(?:[-.．]\d+)?(?:\s|[:：.]|$))`)
	tblVMergeRestartPat      = regexp.MustCompile(`<w:vMerge\b[^>]*\bw:val="restart"`)
	tblVMergeContinuePat     = regexp.MustCompile(`<w:vMerge\s*/>|<w:vMerge\b[^>]*\bw:val="continue"`)
	tblShortNumericCellPat   = regexp.MustCompile(`^[-+]?\d+(?:[.,]\d+)?%?$`)
	bodyChapterCNPattern     = regexp.MustCompile(`^第[一二三四五六七八九十百零\d]+章`)
	bodyChapterDecPattern    = regexp.MustCompile(`^[1-9]\d*(?:\.\d+)*\s+\S`)
	bodyChapterHanPattern    = regexp.MustCompile(`^[一二三四五六七八九十]+、\S`)
	bodyTOCStylePattern      = regexp.MustCompile(`(?i)<w:pStyle\b[^>]*\bw:val="TOC\d*"`)
)

// WideTableShrinkRecord 记录某表格因物理宽度溢出而执行的合法降档字号凭证。
type WideTableShrinkRecord struct {
	TableIndex     int    // 0-based 文档内表格序号
	ColumnCount    int    // 列数
	ApprovedHalfPt string // 核准降档字号（如 "21" / "18"）
	Reason         string
}

// TableFormatReport 汇总表格格式化修改数与宽表降档授权记录。
type TableFormatReport struct {
	Changed          int
	WideTableShrinks []WideTableShrinkRecord
}

// ApplyTableFormatting 按模板动态提取规范格式化文档中的表格与图表防断页关系：
// 1. 表格四分类：保护封面/公式布局表、保护 1x1 代码框表（保留边框/底纹/缩进）、保护用例表长文本左对齐、常规数据表刷三线表；
// 2. 三线表跨页拆分：表级 top/bottom + insideH=nil，仅表头行设 tcBorders(top+bottom)，数据行不写 bottom=nil 从而使跨页拆分处上一页底部自动封口底线、下一页自动重复表头与顶线；
// 3. 防断头绑定：表题段自动注入 keepNext 绑定紧邻表格，单图段自动注入 keepNext 绑定下方图题。
func ApplyTableFormatting(ctx context.Context, path string, profile *templateprofile.Profile) (int, error) {
	rep, err := ApplyTableFormattingWithReport(ctx, path, profile)
	return rep.Changed, err
}

// ApplyTableFormattingWithReport 执行表格格式化并返回宽表降档授权凭证清单。
func ApplyTableFormattingWithReport(ctx context.Context, path string, profile *templateprofile.Profile) (TableFormatReport, error) {
	var report TableFormatReport
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if profile == nil {
		return report, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return report, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return report, fmt.Errorf("missing %s", documentTarget)
	}
	updated, rep := ApplyTableFormattingToDocumentXMLWithReport(string(content), profile)
	if rep.Changed == 0 || updated == string(content) {
		return rep, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return TableFormatReport{}, err
	}
	if err := pkg.Write(path); err != nil {
		return TableFormatReport{}, err
	}
	return rep, nil
}

// ApplyTableFormattingToDocumentXML 对 document.xml 中的所有业务表格及紧邻图表题注防断页执行格式化。
func ApplyTableFormattingToDocumentXML(documentXML string, profile *templateprofile.Profile) (string, int) {
	out, rep := ApplyTableFormattingToDocumentXMLWithReport(documentXML, profile)
	return out, rep.Changed
}

// ApplyTableFormattingToDocumentXMLWithReport 对 document.xml 执行表格格式化并返回宽表降档报告。
func ApplyTableFormattingToDocumentXMLWithReport(documentXML string, profile *templateprofile.Profile) (string, TableFormatReport) {
	var report TableFormatReport
	if profile == nil || strings.TrimSpace(documentXML) == "" {
		return documentXML, report
	}
	maxWidth := tablePrintableWidthTwips(profile.PageSetup)
	threeLine := strings.EqualFold(strings.TrimSpace(profile.RulePack.TableStyle), "three-line")
	borderSpec := resolveTemplateTableBordersSpec(profile.RulePack)
	cellStyle, hasCellStyle := resolveTableCellParagraphStyle(profile)
	headerStyle, hasHeaderStyle := resolveTableHeaderParagraphStyle(profile, cellStyle, hasCellStyle)

	firstBodyOffset := findFirstBodyHeadingOffset(documentXML)
	tblLocs := tblElementPattern.FindAllStringIndex(documentXML, -1)
	count := 0
	var out strings.Builder
	out.Grow(len(documentXML))
	cursor := 0
	for tblIdx, loc := range tblLocs {
		start, end := loc[0], loc[1]
		out.WriteString(documentXML[cursor:start])
		tableXML := documentXML[start:end]
		inBody := firstBodyOffset >= 0 && start >= firstBodyOffset
		hasCaptionBefore := prevNonBlankTopParaIsTableCaption(documentXML[:start])
		protected := isProtectedFormulaOrApprovalTable(tableXML) || (!hasCaptionBefore && isProtectedCoverOrFormulaTableAt(tableXML, inBody))
		if protected {
			out.WriteString(tableXML)
		} else if isCodeBoxTable(tableXML) {
			// 1x1 代码框/算法框表：约束总宽不超出页面版心，并显式锁定非居中代码段落左对齐，保护四周边框、底纹与原有左缩进
			fitted := fitCodeBoxTableWidthOnly(tableXML, maxWidth)
			if fitted != tableXML {
				count++
			}
			out.WriteString(fitted)
		} else {
			next, shrink := normalizeSingleTableWithSpecAndPackReport(tableXML, tblIdx, maxWidth, threeLine, borderSpec, profile.RulePack, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
			if next != tableXML {
				count++
			}
			if shrink != nil {
				report.WideTableShrinks = append(report.WideTableShrinks, *shrink)
			}
			out.WriteString(next)
		}
		cursor = end
	}
	out.WriteString(documentXML[cursor:])
	updated := out.String()

	// 将正文纯位图浮动锚点安全归一化为嵌入式，再绑定图表与题注防断页属性
	inlinedXML, anchorCount := normalizeBodyFloatingBitmapAnchors(updated)
	boundXML, boundCount := bindCaptionAndFigureKeepNext(inlinedXML, profile)
	report.Changed = count + anchorCount + boundCount
	return boundXML, report
}

func resolveTemplateTableBordersSpec(rp templateprofile.RulePack) ooxmlpatch.TableBordersSpec {
	spec := ooxmlpatch.TableBordersSpec{
		TopSize:    tableThreeLineTopSize,
		HeaderSize: tableThreeLineHeaderSize,
		BottomSize: tableThreeLineBottomSize,
	}
	if rp.TableTopBorderEighthPt > 0 {
		spec.TopSize = rp.TableTopBorderEighthPt
	}
	if rp.TableHeaderBorderEighthPt > 0 {
		spec.HeaderSize = rp.TableHeaderBorderEighthPt
	}
	if rp.TableBottomBorderEighthPt > 0 {
		spec.BottomSize = rp.TableBottomBorderEighthPt
	}
	return spec
}

func tablePrintableWidthTwips(page templateprofile.PageSetupRule) int {
	pageWidth := parseTemplateProfileTwips(page.PageWidthTwips)
	if pageWidth <= 0 {
		pageWidth = defaultPageWidthTwips
	}
	left := parseTemplateProfileTwips(page.MarginLeftTwips)
	if left <= 0 {
		left = defaultLeftMarginTwips
	}
	right := parseTemplateProfileTwips(page.MarginRightTwips)
	if right <= 0 {
		right = defaultRightMarginTwips
	}
	available := pageWidth - left - right
	if available < minPrintableWidthTwips {
		return minPrintableWidthTwips
	}
	return available
}

// findFirstBodyHeadingOffset 定位正文首个非目录章标题段落的起始字节偏移；无章标题时返回 -1。
func findFirstBodyHeadingOffset(documentXML string) int {
	locs := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	for _, loc := range locs {
		elem := documentXML[loc[0]:loc[1]]
		if !strings.HasPrefix(elem, "<w:p") {
			continue
		}
		if strings.Contains(elem, "<w:sectPr") && !strings.Contains(elem, "<w:t") {
			continue
		}
		if strings.Contains(elem, "PAGEREF") || strings.Contains(elem, "TOC ") || bodyTOCStylePattern.MatchString(elem) {
			continue
		}
		txt := strings.TrimSpace(paragraphPlainText(elem))
		if txt == "" || strings.Contains(txt, "……") || strings.Contains(txt, "...") {
			continue
		}
		compact := strings.Join(strings.Fields(txt), "")
		runes := len([]rune(txt))
		if bodyChapterCNPattern.MatchString(txt) && runes <= 60 && !strings.HasSuffix(txt, "。") {
			return loc[0]
		}
		if bodyChapterDecPattern.MatchString(txt) && runes <= 60 && !strings.HasSuffix(txt, "。") {
			return loc[0]
		}
		if bodyChapterHanPattern.MatchString(txt) && runes <= 40 && !strings.HasSuffix(txt, "。") {
			return loc[0]
		}
		if compact == "绪论" || compact == "引言" || compact == "概述" {
			return loc[0]
		}
	}
	return -1
}

func prevNonBlankTopParaIsTableCaption(prefixXML string) bool {
	locs := templateProfileDocElementPattern.FindAllStringIndex(prefixXML, -1)
	for i := len(locs) - 1; i >= 0; i-- {
		elem := prefixXML[locs[i][0]:locs[i][1]]
		if !strings.HasPrefix(elem, "<w:p") {
			return false
		}
		txt := strings.TrimSpace(paragraphPlainText(elem))
		if txt == "" {
			continue
		}
		return tblCaptionCheckPattern.MatchString(txt) && len([]rune(txt)) <= 80
	}
	return false
}

func isProtectedFormulaOrApprovalTable(tableXML string) bool {
	if strings.Contains(tableXML, "<m:oMath") || strings.Contains(tableXML, "<m:oMathPara") {
		if isPureFormulaLayoutTable(tableXML) {
			return true
		}
	}
	text := paragraphPlainText(tableXML)
	for _, strong := range []string{"指导教师评语", "评阅教师评语", "答辩委员会", "答辩情况", "课题论证", "开题报告"} {
		if strings.Contains(text, strong) || strings.Contains(tableXML, ">"+strong+"<") {
			return true
		}
	}
	return false
}

// isPureFormulaLayoutTable 精准区分“无边框纯公式排版表”（如 1 行 2~3 列 [公式 | (1-1)]）
// 与“表头/单元格内夹杂数学符号（如 α、x²）的多行普通数据三线表”。
func isPureFormulaLayoutTable(tableXML string) bool {
	rows := tblRowPattern.FindAllString(tableXML, -1)
	if len(rows) == 0 {
		return true
	}
	// 单行且列数 <= 3 的含公式表直接视为公式布局表
	if len(rows) == 1 {
		cells := tblCellPattern.FindAllString(rows[0], -1)
		return len(cells) <= 3
	}
	// 多行表：只有每一行都含公式（或为空）且列数 <= 3 时才视作多行公式组表；
	// 只要存在普通文字表头行（如“符号 | 含义 | 单位”），即视为常规数据三线表正常格式化。
	for _, row := range rows {
		cells := tblCellPattern.FindAllString(row, -1)
		if len(cells) > 3 {
			return false
		}
		if !strings.Contains(row, "<m:oMath") && !strings.Contains(row, "<m:oMathPara") {
			if strings.TrimSpace(paragraphPlainText(row)) != "" {
				return false
			}
		}
	}
	return true
}

func isProtectedCoverOrFormulaTable(tableXML string) bool {
	return isProtectedCoverOrFormulaTableAt(tableXML, false)
}

func isProtectedCoverOrFormulaTableAt(tableXML string, inBodySection bool) bool {
	if isProtectedFormulaOrApprovalTable(tableXML) {
		return true
	}
	text := paragraphPlainText(tableXML)
	containsMarker := func(marker string) bool {
		return strings.Contains(text, marker) || strings.Contains(tableXML, ">"+marker+"<")
	}
	if inBodySection {
		// 正文区避免因“姓名/专业/学号”或“Author/Title”等常规业务表头误判为封面表；
		// 仅当同时包含封面强组合（导师 + 学号 + 学院）时视为误置入正文的封面审批表。
		hasAdvisor := containsMarker("指导教师") || containsMarker("导师")
		hasStudentID := containsMarker("学号")
		hasCollege := containsMarker("学院") || containsMarker("院系") || containsMarker("系别")
		return hasAdvisor && hasStudentID && hasCollege
	}
	if containsMarker("题目") {
		return true
	}
	matches := 0
	for _, marker := range []string{"学院", "院系", "系别", "专业", "班级", "学号", "姓名", "作者", "指导教师", "导师", "签名", "评阅教师", "Title", "College", "Major", "Author", "Student ID"} {
		if containsMarker(marker) {
			matches++
		}
	}
	return matches >= 2
}

// isCodeBoxTable 识别计算机/软件类论文常见的 1x1 代码框或单列带底纹算法框，避免将其刷成无竖线居中三线表。
func isCodeBoxTable(tableXML string) bool {
	rows := tblRowPattern.FindAllString(tableXML, -1)
	if len(rows) == 0 {
		return false
	}
	colsInFirst := len(tblCellPattern.FindAllString(rows[0], -1))
	if colsInFirst != 1 {
		return false
	}
	if len(rows) == 1 {
		return true
	}
	// 多行表必须每一行均只有 1 列，防止首行 gridSpan 合并的多列业务表误判为代码框
	for _, r := range rows[1:] {
		if len(tblCellPattern.FindAllString(r, -1)) != 1 {
			return false
		}
	}
	lower := strings.ToLower(tableXML)
	for _, codeFont := range []string{"consolas", "courier", "menlo", "monaco", "fira code"} {
		if strings.Contains(lower, codeFont) {
			return true
		}
	}
	plain := html.UnescapeString(paragraphPlainText(tableXML))
	lowerPlain := strings.ToLower(plain)
	return (strings.Contains(plain, "{") && strings.Contains(plain, "}")) ||
		strings.Contains(plain, "function ") ||
		strings.Contains(plain, "public class") ||
		strings.Contains(plain, "def ") ||
		strings.Contains(lowerPlain, "<div") ||
		strings.Contains(lowerPlain, "<input") ||
		strings.Contains(lowerPlain, "</") ||
		strings.Contains(lowerPlain, "<?php") ||
		strings.Contains(lowerPlain, `class="`)
}

func fitCodeBoxTableWidthOnly(tableXML string, maxWidth int) string {
	next := tableXML
	gridWidths := parseGridWidths(tableXML)
	sum := 0
	for _, w := range gridWidths {
		sum += w
	}
	if sum > maxWidth || sum == 0 {
		next, _, _ = normalizeTablePropertiesAndGrid(tableXML, maxWidth)
	}
	// 代码框段落若未显式声明 w:jc，会从 styles.xml 继承正文 w:jc="both"（两端对齐），
	// 导致折行 HTML/源码被拉出大空格沟壑；此处仅将非显式居中/右对齐的代码段落锁定为左对齐。
	next = tblParagraphPattern.ReplaceAllStringFunc(next, ensureCodeBoxParagraphLeftAligned)
	return next
}

var codeBoxJCAttrValPattern = regexp.MustCompile(`\bw:val="([^"]*)"`)

func ensureCodeBoxParagraphLeftAligned(paraXML string) string {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		if jcLoc := tblJCElementPattern.FindStringIndex(pPr); jcLoc != nil {
			jcTag := pPr[jcLoc[0]:jcLoc[1]]
			if m := codeBoxJCAttrValPattern.FindStringSubmatch(jcTag); len(m) == 2 {
				val := strings.ToLower(strings.TrimSpace(m[1]))
				// 显式左对齐已满足要求（幂等）；显式居中/右对齐予以保留
				if val == "left" || val == "start" || val == "center" || val == "right" || val == "end" {
					return paraXML
				}
			}
			updatedPPr := pPr[:jcLoc[0]] + `<w:jc w:val="left"/>` + pPr[jcLoc[1]:]
			return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:]
		}
		trimmedPPr := strings.TrimSpace(pPr)
		if strings.HasSuffix(trimmedPPr, "/>") {
			updatedPPr := `<w:pPr><w:jc w:val="left"/></w:pPr>`
			return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:]
		}
		// 按 OOXML 合法顺序插在 rPr / sectPr / pPrChange 中最靠前者之前
		insertPos := -1
		for _, marker := range []string{"<w:rPr", "<w:sectPr", "<w:pPrChange"} {
			if idx := strings.Index(pPr, marker); idx >= 0 && (insertPos < 0 || idx < insertPos) {
				insertPos = idx
			}
		}
		if insertPos < 0 {
			insertPos = strings.LastIndex(pPr, "</w:pPr>")
		}
		if insertPos < 0 {
			return paraXML
		}
		updatedPPr := pPr[:insertPos] + `<w:jc w:val="left"/>` + pPr[insertPos:]
		return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:]
	}
	if strings.HasSuffix(strings.TrimSpace(paraXML), "/>") {
		trimEnd := strings.LastIndex(paraXML, "/>")
		if trimEnd >= 0 {
			return paraXML[:trimEnd] + `><w:pPr><w:jc w:val="left"/></w:pPr></w:p>`
		}
	}
	openEnd := strings.Index(paraXML, ">")
	if openEnd < 0 {
		return paraXML
	}
	return paraXML[:openEnd+1] + `<w:pPr><w:jc w:val="left"/></w:pPr>` + paraXML[openEnd+1:]
}

func resolveTableCellParagraphStyle(profile *templateprofile.Profile) (paragraphStyle, bool) {
	if profile == nil || len(profile.Styles) == 0 {
		return paragraphStyle{}, false
	}
	for _, key := range []string{"table_body", "table_content", "table"} {
		if rule, ok := profile.Styles[key]; ok {
			executable, _ := templateprofile.ExecutableStyle(rule)
			if style, valid := paragraphStyleFromTemplateProfile(executable); valid {
				return style, true
			}
		}
	}
	return paragraphStyle{}, false
}

func resolveTableHeaderParagraphStyle(profile *templateprofile.Profile, baseStyle paragraphStyle, hasBase bool) (paragraphStyle, bool) {
	if profile == nil || len(profile.Styles) == 0 {
		return paragraphStyle{}, false
	}
	rule, ok := profile.Styles["table_header"]
	if !ok {
		return paragraphStyle{}, false
	}
	executable, _ := templateprofile.ExecutableStyle(rule)
	merged := paragraphStyle{}
	if hasBase {
		merged = baseStyle
	}
	if style, valid := paragraphStyleFromTemplateProfile(executable); valid {
		if style.eastAsiaFont != "" {
			merged.eastAsiaFont = style.eastAsiaFont
		}
		if style.asciiFont != "" {
			merged.asciiFont = style.asciiFont
			merged.hAnsiFont = style.hAnsiFont
		}
		if style.fontSize != "" {
			merged.fontSize = style.fontSize
			merged.complexSize = style.fontSize
		}
		if style.alignment != "" {
			merged.alignment = style.alignment
		}
		if style.line != "" {
			merged.line = style.line
			merged.lineRule = style.lineRule
		}
	}
	if executable.BoldSet {
		merged.bold = executable.Bold
		merged.boldSet = true
	}
	if merged.eastAsiaFont == "" && merged.asciiFont == "" && merged.fontSize == "" && merged.alignment == "" && merged.line == "" && !merged.boldSet {
		return paragraphStyle{}, false
	}
	return merged, true
}

func normalizeSingleTable(tableXML string, maxWidth int, threeLine bool, cellStyle paragraphStyle, hasCellStyle bool) string {
	return normalizeSingleTableWithSpec(tableXML, maxWidth, threeLine, ooxmlpatch.TableBordersSpec{
		TopSize:    tableThreeLineTopSize,
		HeaderSize: tableThreeLineHeaderSize,
		BottomSize: tableThreeLineBottomSize,
	}, cellStyle, hasCellStyle, paragraphStyle{}, false)
}

func normalizeSingleTableWithSpec(
	tableXML string,
	maxWidth int,
	threeLine bool,
	borderSpec ooxmlpatch.TableBordersSpec,
	cellStyle paragraphStyle,
	hasCellStyle bool,
	headerStyle paragraphStyle,
	hasHeaderStyle bool,
) string {
	return normalizeSingleTableWithSpecAndPack(tableXML, maxWidth, threeLine, borderSpec, templateprofile.RulePack{}, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
}

func normalizeSingleTableWithSpecAndPack(
	tableXML string,
	maxWidth int,
	threeLine bool,
	borderSpec ooxmlpatch.TableBordersSpec,
	rulePack templateprofile.RulePack,
	cellStyle paragraphStyle,
	hasCellStyle bool,
	headerStyle paragraphStyle,
	hasHeaderStyle bool,
) string {
	next, _ := normalizeSingleTableWithSpecAndPackReport(tableXML, 0, maxWidth, threeLine, borderSpec, rulePack, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
	return next
}

func normalizeSingleTableWithSpecAndPackReport(
	tableXML string,
	tableIdx int,
	maxWidth int,
	threeLine bool,
	borderSpec ooxmlpatch.TableBordersSpec,
	rulePack templateprofile.RulePack,
	cellStyle paragraphStyle,
	hasCellStyle bool,
	headerStyle paragraphStyle,
	hasHeaderStyle bool,
) (string, *WideTableShrinkRecord) {
	next := tableXML
	if threeLine {
		next = applyCrossPageSafeThreeLineTableBorders(next, borderSpec)
	}
	next, targetWidth, colWidths := normalizeTablePropertiesAndGridWithRulePackAndStyle(next, maxWidth, rulePack, threeLine)
	overflowClampHalfPt := ""
	if len(colWidths) >= 6 && targetWidth > 0 {
		marLeft, marRight := 80, 80
		if rulePack.TableCellMarginSet {
			marLeft = rulePack.TableCellMarginLeftTwips
			marRight = rulePack.TableCellMarginRightTwips
		} else if targetWidth/len(colWidths) < 1250 {
			marLeft = 40
			marRight = 40
		}
		marH := marLeft + marRight
		effFont := detectTableDominantFontHalfPt(next)
		if hasCellStyle && strings.TrimSpace(cellStyle.fontSize) != "" {
			if v, err := strconv.Atoi(strings.TrimSpace(cellStyle.fontSize)); err == nil && v >= 14 && v <= 32 {
				effFont = v
			}
		}
		atomicUnits := computeTableColumnAtomicUnits(next, len(colWidths))
		minWidths := computePerColumnMinWidths(atomicUnits, effFont, marH)
		sumMin := 0
		for _, mw := range minWidths {
			sumMin += mw
		}
		// 仅当当前真实字号下各列最小不可拆宽度之和超出可用版心时，才向下收敛字号（最多降到小五 18）
		if sumMin > targetWidth {
			for _, cand := range []int{21, 18} {
				if effFont <= cand {
					continue
				}
				effFont = cand
				overflowClampHalfPt = strconv.Itoa(cand)
				minWidths = computePerColumnMinWidths(atomicUnits, effFont, marH)
				sumMin = 0
				for _, mw := range minWidths {
					sumMin += mw
				}
				if sumMin <= targetWidth {
					break
				}
			}
		}
		colWidths = enforcePerColumnMinWidths(colWidths, minWidths, targetWidth)
		if tblGridPattern.MatchString(next) {
			var gridBuilder strings.Builder
			gridBuilder.WriteString(`<w:tblGrid>`)
			for _, w := range colWidths {
				gridBuilder.WriteString(fmt.Sprintf(`<w:gridCol w:w="%d"/>`, w))
			}
			gridBuilder.WriteString(`</w:tblGrid>`)
			next = replaceFirstMatch(next, tblGridPattern, gridBuilder.String())
		}
	}
	next = normalizeTableRowsAndCellsWithSpec(next, targetWidth, colWidths, threeLine, borderSpec, overflowClampHalfPt, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
	var shrink *WideTableShrinkRecord
	if overflowClampHalfPt != "" {
		shrink = &WideTableShrinkRecord{
			TableIndex:     tableIdx,
			ColumnCount:    len(colWidths),
			ApprovedHalfPt: overflowClampHalfPt,
			Reason:         fmt.Sprintf("wide_table_%d_cols_overflow_clamp", len(colWidths)),
		}
	}
	return next, shrink
}

var tblAtomicTokenPattern = regexp.MustCompile(`[<>≤≥+\-±]?\d+(?:[.,:/\-]\d+)*(?:\(\d+(?:\.\d+)?%?\))?%?|[\p{Han}]{1,5}`)

// detectTableDominantFontHalfPt 统计数据行中非公式 run 的众数字号（半磅），缺省返回 24（小四 12pt）。
func detectTableDominantFontHalfPt(tableXML string) int {
	rows := tblRowPattern.FindAllString(tableXML, -1)
	if len(rows) == 0 {
		return 24
	}
	startRow := detectTableHeaderRowCount(rows)
	if startRow >= len(rows) {
		startRow = 0
	}
	counts := map[int]int{}
	for ri := startRow; ri < len(rows); ri++ {
		for _, run := range runPattern.FindAllString(rows[ri], -1) {
			if strings.Contains(run, "<m:oMath") {
				continue
			}
			if m := tblSzTagPat.FindStringSubmatch(run); len(m) == 2 {
				if v, err := strconv.Atoi(m[1]); err == nil && v >= 14 && v <= 32 {
					counts[v]++
				}
			}
		}
	}
	bestSz, bestCnt := 24, 0
	for sz, cnt := range counts {
		if cnt > bestCnt || (cnt == bestCnt && sz > bestSz) {
			bestSz = sz
			bestCnt = cnt
		}
	}
	return bestSz
}

// computeTableColumnAtomicUnits 按各列不可拆短原子（如 109、11.133、<0.001、57(46.72) 或 <=5 字短词）
// 统计视觉宽度上限（单位：半角字符），上限封顶 11 防止长字段撑爆单列。
func computeTableColumnAtomicUnits(tableXML string, numCols int) []int {
	atomic := make([]int, numCols)
	if numCols <= 0 {
		return atomic
	}
	rows := tblRowPattern.FindAllString(tableXML, -1)
	for _, row := range rows {
		cells := tblCellPattern.FindAllString(row, -1)
		if len(cells) == 0 {
			continue
		}
		spans := make([]int, len(cells))
		totalSpan := 0
		for ci, cell := range cells {
			sp := 1
			if m := tblGridSpanPattern.FindStringSubmatch(cell); len(m) == 2 {
				if parsed, _ := strconv.Atoi(m[1]); parsed > 1 {
					sp = parsed
				}
			}
			spans[ci] = sp
			totalSpan += sp
		}
		if totalSpan != numCols {
			continue
		}
		cursor := 0
		for ci, cell := range cells {
			sp := spans[ci]
			if sp == 1 && cursor < numCols {
				txt := strings.TrimSpace(paragraphPlainText(cell))
				if txt != "" {
					// 优先对紧凑短单元格（<=12 字符无标点句号）按整体不折行估算，避免把 "57(46.72)" 或 "家庭月收入" 拆碎
					units := 0
					if len([]rune(txt)) <= 12 && !strings.ContainsAny(txt, "。！？；") {
						units = visualCellTextUnits(txt)
					} else {
						for _, tok := range tblAtomicTokenPattern.FindAllString(txt, -1) {
							if u := visualCellTextUnits(tok); u > units {
								units = u
							}
						}
					}
					if units > 11 {
						units = 11
					}
					if units > atomic[cursor] {
						atomic[cursor] = units
					}
				}
			}
			cursor += sp
		}
	}
	return atomic
}

// computePerColumnMinWidths 依据不可拆视觉宽度与当前真实生效字号（半磅）计算每列物理最小宽度（twips）。
func computePerColumnMinWidths(atomicUnits []int, fontHalfPt, marH int) []int {
	minW := make([]int, len(atomicUnits))
	if fontHalfPt <= 0 {
		fontHalfPt = 24
	}
	for c, u := range atomicUnits {
		if u <= 0 {
			minW[c] = 480
			continue
		}
		need := int(math.Ceil(float64(u)*float64(fontHalfPt)*5.8)) + marH + 60
		if need < 480 {
			need = 480
		}
		minW[c] = need
	}
	return minW
}

// enforcePerColumnMinWidths 在确保总宽恒等于 targetWidth 的前提下尽量满足每列物理最小宽度 minWidths。
func enforcePerColumnMinWidths(widths, minWidths []int, targetWidth int) []int {
	n := len(widths)
	if n == 0 || len(minWidths) != n || targetWidth <= 0 {
		return widths
	}
	sumMin := 0
	for _, mw := range minWidths {
		sumMin += mw
	}
	if sumMin >= targetWidth {
		return scaleWidthsProportionally(minWidths, targetWidth)
	}
	res := make([]int, n)
	surplusWeights := make([]int, n)
	totalWeight := 0
	for i := 0; i < n; i++ {
		res[i] = minWidths[i]
		if widths[i] > minWidths[i] {
			surplusWeights[i] = widths[i] - minWidths[i]
			totalWeight += surplusWeights[i]
		}
	}
	remaining := targetWidth - sumMin
	if remaining <= 0 {
		return res
	}
	if totalWeight == 0 {
		for i := 0; i < n; i++ {
			surplusWeights[i] = 1
		}
		totalWeight = n
	}
	allocated := 0
	for i := 0; i < n-1; i++ {
		add := remaining * surplusWeights[i] / totalWeight
		res[i] += add
		allocated += add
	}
	res[n-1] += remaining - allocated
	return res
}

// applyCrossPageSafeThreeLineTableBorders 在表级设置 top/bottom 实线与 insideH/left/right/insideV 为 nil。
// 当该表在跨页处被 Word/LibreOffice 拆分时，上一页底部会自动闭合 bottom 实线，下一页顶部自动闭合 top 实线。
func applyCrossPageSafeThreeLineTableBorders(tableXML string, spec ooxmlpatch.TableBordersSpec) string {
	tblPr := tblPropertiesPattern.FindString(tableXML)
	if tblPr == "" {
		tblPr = `<w:tblPr/>`
	}
	body := tblBordersBlockPattern.ReplaceAllString(elementInnerBody(tblPr, "w:tblPr"), "")
	body = tblShdPattern.ReplaceAllString(body, "")
	body = tblStylePattern.ReplaceAllString(body, "")
	body = tblLookPattern.ReplaceAllString(body, "")
	borders := fmt.Sprintf(
		`<w:tblBorders>`+
			`<w:top w:val="single" w:sz="%d" w:space="0" w:color="000000"/>`+
			`<w:left w:val="nil"/>`+
			`<w:bottom w:val="single" w:sz="%d" w:space="0" w:color="000000"/>`+
			`<w:right w:val="nil"/>`+
			`<w:insideH w:val="nil"/>`+
			`<w:insideV w:val="nil"/>`+
			`</w:tblBorders>`,
		spec.TopSize, spec.BottomSize,
	)
	updatedTblPr := `<w:tblPr>` + body + borders + `</w:tblPr>`
	if tblPropertiesPattern.MatchString(tableXML) {
		return replaceFirstMatch(tableXML, tblPropertiesPattern, updatedTblPr)
	}
	if idx := strings.Index(tableXML, ">"); idx >= 0 {
		return tableXML[:idx+1] + updatedTblPr + tableXML[idx+1:]
	}
	return tableXML
}

func normalizeTablePropertiesAndGrid(tableXML string, maxWidth int) (string, int, []int) {
	return normalizeTablePropertiesAndGridWithRulePack(tableXML, maxWidth, templateprofile.RulePack{})
}

func normalizeTablePropertiesAndGridWithRulePack(tableXML string, maxWidth int, rulePack templateprofile.RulePack) (string, int, []int) {
	return normalizeTablePropertiesAndGridWithRulePackAndStyle(tableXML, maxWidth, rulePack, false)
}

func normalizeTablePropertiesAndGridWithRulePackAndStyle(tableXML string, maxWidth int, rulePack templateprofile.RulePack, threeLine bool) (string, int, []int) {
	gridWidths := parseGridWidths(tableXML)
	currentTotal := 0
	for _, w := range gridWidths {
		currentTotal += w
	}
	if tblW := tblWidthPattern.FindStringSubmatch(tablePropertiesBody(tableXML)); len(tblW) == 2 {
		if !strings.Contains(tblW[1], `w:type="pct"`) && !strings.Contains(tblW[1], `w:type="auto"`) {
			if m := tblAttrWPattern.FindStringSubmatch(tblW[1]); len(m) == 2 {
				if parsed, _ := strconv.Atoi(m[1]); parsed > 0 && currentTotal == 0 {
					currentTotal = parsed
				}
			}
		}
	}

	targetWidth := currentTotal
	if targetWidth <= 0 || targetWidth > maxWidth {
		targetWidth = maxWidth
	} else if threeLine && len(gridWidths) >= 3 && targetWidth < maxWidth*78/100 {
		// 过窄的多列数据三线表按比例齐平版心，消除同篇表格宽窄参差不齐
		if len(gridWidths) >= 4 {
			targetWidth = maxWidth
		} else {
			targetWidth = maxWidth * 92 / 100
		}
	}
	if len(gridWidths) > 0 {
		gridWidths = scaleWidthsProportionally(gridWidths, targetWidth)
		gridWidths = rebalanceColumnWidthsByContent(tableXML, gridWidths, targetWidth)
		minCol := 860
		if len(gridWidths) >= 6 {
			minCol = 540
		}
		gridWidths = enforceMinColumnWidths(gridWidths, targetWidth, minCol)
	}

	tblPr := tblPropertiesPattern.FindString(tableXML)
	if tblPr == "" {
		tblPr = `<w:tblPr/>`
	}
	body := elementInnerBody(tblPr, "w:tblPr")
	body = tblFloatPattern.ReplaceAllString(body, "")
	body = tblJCElementPattern.ReplaceAllString(body, "")
	body = tblWidthPattern.ReplaceAllString(body, "")
	body = regexp.MustCompile(`(?s)<w:tblCellMar\b[^>]*>.*?</w:tblCellMar>`).ReplaceAllString(body, "")
	marTop, marBottom, marLeft, marRight := 40, 40, 80, 80
	if rulePack.TableCellMarginSet {
		marTop = rulePack.TableCellMarginTopTwips
		marBottom = rulePack.TableCellMarginBottomTwips
		marLeft = rulePack.TableCellMarginLeftTwips
		marRight = rulePack.TableCellMarginRightTwips
	} else if len(gridWidths) >= 6 && targetWidth/len(gridWidths) < 1250 {
		// 紧凑多列宽表收紧水平单元格内边距，为数据列留出呼吸空间，防止括号/小数被挤成孤字折行
		marLeft = 40
		marRight = 40
	}
	cellMargin := fmt.Sprintf(`<w:tblCellMar><w:top w:w="%d" w:type="dxa"/><w:start w:w="%d" w:type="dxa"/><w:bottom w:w="%d" w:type="dxa"/><w:end w:w="%d" w:type="dxa"/></w:tblCellMar>`, marTop, marLeft, marBottom, marRight)
	headerInsert := fmt.Sprintf(`<w:tblW w:w="%d" w:type="dxa"/><w:jc w:val="center"/>`, targetWidth)
	updatedTblPr := `<w:tblPr>` + headerInsert + body + cellMargin + `</w:tblPr>`
	if tblPropertiesPattern.MatchString(tableXML) {
		tableXML = replaceFirstMatch(tableXML, tblPropertiesPattern, updatedTblPr)
	} else if idx := strings.Index(tableXML, ">"); idx >= 0 {
		tableXML = tableXML[:idx+1] + updatedTblPr + tableXML[idx+1:]
	}

	if len(gridWidths) > 0 && tblGridPattern.MatchString(tableXML) {
		var gridBuilder strings.Builder
		gridBuilder.WriteString(`<w:tblGrid>`)
		for _, w := range gridWidths {
			gridBuilder.WriteString(fmt.Sprintf(`<w:gridCol w:w="%d"/>`, w))
		}
		gridBuilder.WriteString(`</w:tblGrid>`)
		tableXML = replaceFirstMatch(tableXML, tblGridPattern, gridBuilder.String())
	}
	return tableXML, targetWidth, gridWidths
}

// rebalanceColumnWidthsByContent 对列数 >= 2 的常规数据表（含带跨列表头的统计表）执行内容感知列宽微调：
// 对 span==1 的单元格统计视觉宽度上限，当某短列占用空间远超内容所需而另一长列被挤压时，
// 按 50% 原宽 + 50% 内容加权宽平滑再平衡，防止窄列单字/括号竖排折行或短列留白过大，
// 同时保持表格总宽恒等于 targetWidth。
func rebalanceColumnWidthsByContent(tableXML string, colWidths []int, targetWidth int) []int {
	numCols := len(colWidths)
	if numCols < 2 || targetWidth <= 0 {
		return colWidths
	}
	rows := tblRowPattern.FindAllString(tableXML, -1)
	if len(rows) < 2 {
		return colWidths
	}
	maxVisual := make([]int, numCols)
	colHits := make([]int, numCols)
	validRows := 0
	for _, row := range rows {
		cells := tblCellPattern.FindAllString(row, -1)
		if len(cells) == 0 {
			continue
		}
		spans := make([]int, len(cells))
		totalSpan := 0
		for ci, cell := range cells {
			sp := 1
			if m := tblGridSpanPattern.FindStringSubmatch(cell); len(m) == 2 {
				if parsed, _ := strconv.Atoi(m[1]); parsed > 1 {
					sp = parsed
				}
			}
			spans[ci] = sp
			totalSpan += sp
		}
		if totalSpan != numCols {
			continue
		}
		validRows++
		cursor := 0
		for ci, cell := range cells {
			sp := spans[ci]
			if sp == 1 && cursor < numCols {
				w := visualCellTextUnits(strings.TrimSpace(paragraphPlainText(cell)))
				if w > maxVisual[cursor] {
					maxVisual[cursor] = w
				}
				colHits[cursor]++
			}
			cursor += sp
		}
	}
	anyHit := false
	for _, h := range colHits {
		if h > 0 {
			anyHit = true
			break
		}
	}
	if validRows < 2 || !anyHit {
		return colWidths
	}
	weights := make([]float64, numCols)
	totalWeight := 0.0
	for c, w := range maxVisual {
		if w < 4 {
			w = 4
		}
		// 上限封顶防止单个极端长句把其余列压死
		if w > 56 {
			w = 56
		}
		weights[c] = float64(w)
		totalWeight += float64(w)
	}
	if totalWeight <= 0 {
		return colWidths
	}
	ideal := make([]float64, numCols)
	imbalanced := false
	for c := 0; c < numCols; c++ {
		ideal[c] = float64(targetWidth) * weights[c] / totalWeight
		cur := float64(colWidths[c])
		if cur > 0 && (cur < ideal[c]*0.68 || cur > ideal[c]*1.9) {
			imbalanced = true
		}
	}
	if !imbalanced {
		return colWidths
	}
	blended := make([]int, numCols)
	allocated := 0
	for c := 0; c < numCols; c++ {
		if c == numCols-1 {
			rem := targetWidth - allocated
			if rem < 480 {
				rem = 480
			}
			blended[c] = rem
			break
		}
		val := int(float64(colWidths[c])*0.5 + ideal[c]*0.5)
		if val < 480 {
			val = 480
		}
		blended[c] = val
		allocated += val
	}
	return scaleWidthsProportionally(blended, targetWidth)
}

func visualCellTextUnits(s string) int {
	units := 0
	for _, r := range s {
		if r > 0x7f {
			units += 2
		} else {
			units++
		}
	}
	return units
}

func parseGridWidths(tableXML string) []int {
	grid := tblGridPattern.FindString(tableXML)
	if grid == "" {
		return nil
	}
	cols := tblGridColPattern.FindAllStringSubmatch(grid, -1)
	widths := make([]int, 0, len(cols))
	for _, col := range cols {
		w := 0
		if m := tblAttrWPattern.FindStringSubmatch(col[1]); len(m) == 2 {
			w, _ = strconv.Atoi(m[1])
		}
		if w <= 0 {
			w = 1200
		}
		widths = append(widths, w)
	}
	return widths
}

func scaleWidthsProportionally(widths []int, target int) []int {
	if len(widths) == 0 || target <= 0 {
		return widths
	}
	sum := 0
	for _, w := range widths {
		sum += w
	}
	if sum <= 0 {
		each := target / len(widths)
		out := make([]int, len(widths))
		for i := range out {
			out[i] = each
		}
		out[len(out)-1] += target - each*len(out)
		return out
	}
	out := make([]int, len(widths))
	allocated := 0
	for i, w := range widths {
		if i == len(widths)-1 {
			rem := target - allocated
			if rem < 240 {
				rem = 240
			}
			out[i] = rem
			break
		}
		scaled := int(float64(w) * float64(target) / float64(sum))
		if scaled < 240 {
			scaled = 240
		}
		out[i] = scaled
		allocated += scaled
	}
	return out
}

func enforceMinColumnWidths(widths []int, targetWidth, minColWidth int) []int {
	if len(widths) < 4 || targetWidth <= len(widths)*minColWidth {
		return widths
	}
	out := append([]int(nil), widths...)
	deficit := 0
	for i, w := range out {
		if w < minColWidth {
			deficit += minColWidth - w
			out[i] = minColWidth
		}
	}
	for deficit > 0 {
		maxIdx, maxVal := -1, minColWidth
		for i, w := range out {
			if w > maxVal {
				maxVal = w
				maxIdx = i
			}
		}
		if maxIdx < 0 {
			break
		}
		take := deficit
		if out[maxIdx]-minColWidth < take {
			take = out[maxIdx] - minColWidth
		}
		if take <= 0 {
			break
		}
		out[maxIdx] -= take
		deficit -= take
	}
	return out
}

func detectTableHeaderRowCount(rows []string) int {
	if len(rows) <= 1 {
		return 0
	}
	headerRows := 1
	// 情况 A：首行发起纵向合并（vMerge restart），向后追踪续接的 continue 行（最多 4 行表头：首行 + 最多 3 行 continue）
	if tblVMergeRestartPat.MatchString(rows[0]) {
		limit := len(rows) - 1
		if limit > 3 {
			limit = 3
		}
		for r := 1; r <= limit; r++ {
			if tblVMergeContinuePat.MatchString(rows[r]) {
				headerRows = r + 1
			} else {
				break
			}
		}
	}
	// 情况 B：首行横向 gridSpan 分组大类表头，第 2 行列数更多且全为短列名（非纯数字/句子）
	if headerRows == 1 && len(rows) >= 3 && strings.Contains(rows[0], "<w:gridSpan") {
		cells0 := tblCellPattern.FindAllString(rows[0], -1)
		cells1 := tblCellPattern.FindAllString(rows[1], -1)
		if len(cells0) > 0 && len(cells0) < len(cells1) {
			allShortHeaders := true
			nonEmpty := 0
			for _, cell := range cells1 {
				txt := strings.TrimSpace(paragraphPlainText(cell))
				if txt == "" {
					continue
				}
				nonEmpty++
				if len([]rune(txt)) > 12 || strings.ContainsAny(txt, "。！？；") || tblShortNumericCellPat.MatchString(txt) {
					allShortHeaders = false
					break
				}
			}
			if allShortHeaders && nonEmpty > 0 {
				headerRows = 2
			}
		}
	}
	if headerRows >= len(rows) {
		return 1
	}
	return headerRows
}

func isUseCaseOrLongTextTable(rows []string, headerRows int) bool {
	if len(rows) < 2 {
		return false
	}
	start := headerRows
	if start < 1 {
		start = 1
	}
	for i := start; i < len(rows); i++ {
		if strings.Contains(rows[i], "<w:vMerge") {
			return true
		}
		for _, cell := range tblCellPattern.FindAllString(rows[i], -1) {
			txt := strings.TrimSpace(paragraphPlainText(cell))
			if len([]rune(txt)) >= longCellProseRunesThresh {
				return true
			}
		}
	}
	return false
}

func rowExceedsSafeCantSplitHeight(rowXML string) bool {
	for _, cell := range tblCellPattern.FindAllString(rowXML, -1) {
		if len([]rune(strings.TrimSpace(paragraphPlainText(cell)))) >= overtallRowRunesThresh {
			return true
		}
		if len(tblParagraphPattern.FindAllString(cell, -1)) >= 8 {
			return true
		}
	}
	return false
}

func normalizeTableRowsAndCellsWithSpec(
	tableXML string,
	tableWidth int,
	colWidths []int,
	threeLine bool,
	borderSpec ooxmlpatch.TableBordersSpec,
	overflowClampHalfPt string,
	cellStyle paragraphStyle,
	hasCellStyle bool,
	headerStyle paragraphStyle,
	hasHeaderStyle bool,
) string {
	rows := tblRowPattern.FindAllString(tableXML, -1)
	if len(rows) == 0 {
		return tableXML
	}
	multiRow := len(rows) > 1
	headerRows := detectTableHeaderRowCount(rows)
	isUseCase := isUseCaseOrLongTextTable(rows, headerRows)
	keepSinglePage := multiRow && len(rows) <= 15 && !isUseCase

	stripDirtyDataBold := false
	if !hasCellStyle && multiRow {
		boldCells, nonBoldCells := 0, 0
		for ri := headerRows; ri < len(rows); ri++ {
			for _, cell := range tblCellPattern.FindAllString(rows[ri], -1) {
				if strings.TrimSpace(paragraphPlainText(cell)) == "" {
					continue
				}
				if tblExplicitBoldTagPat.MatchString(cell) {
					boldCells++
				} else {
					nonBoldCells++
				}
			}
		}
		if boldCells > 0 && nonBoldCells > 0 {
			stripDirtyDataBold = true
		}
	}

	wideFallbackMaxHalfPt := overflowClampHalfPt
	if !hasCellStyle && len(colWidths) >= 6 && tableWidth > 0 {
		avgCol := tableWidth / len(colWidths)
		if avgCol < 1200 {
			cand := "21"
			if len(colWidths) >= 8 && avgCol < 1100 {
				cand = "18"
			}
			if wideFallbackMaxHalfPt == "" {
				wideFallbackMaxHalfPt = cand
			} else if curV, err1 := strconv.Atoi(wideFallbackMaxHalfPt); err1 == nil {
				if candV, err2 := strconv.Atoi(cand); err2 == nil && candV < curV {
					wideFallbackMaxHalfPt = cand
				}
			}
		}
	}

	rowIdx := -1
	return tblRowPattern.ReplaceAllStringFunc(tableXML, func(rowXML string) string {
		rowIdx++
		isHeader := rowIdx < headerRows
		isFirstHeader := headerRows > 0 && rowIdx == 0
		isLastHeader := headerRows > 0 && rowIdx == headerRows-1
		repeating := isHeader
		cantSplit := !rowExceedsSafeCantSplitHeight(rowXML)
		nextRow := ensureRowProperties(rowXML, repeating, cantSplit)
		keepRowWithNext := (keepSinglePage || isHeader) && rowIdx < len(rows)-1
		colCursor := 0
		nextRow = tblCellPattern.ReplaceAllStringFunc(nextRow, func(cellXML string) string {
			span := 1
			if m := tblGridSpanPattern.FindStringSubmatch(cellXML); len(m) == 2 {
				if parsed, _ := strconv.Atoi(m[1]); parsed > 1 {
					span = parsed
				}
			}
			cellWidth := 0
			if len(colWidths) > 0 && colCursor < len(colWidths) {
				end := colCursor + span
				if end > len(colWidths) {
					end = len(colWidths)
				}
				for i := colCursor; i < end; i++ {
					cellWidth += colWidths[i]
				}
			}
			colCursor += span
			return normalizeSingleCellWithSpec(cellXML, cellWidth, threeLine, borderSpec, isHeader, headerRows, isFirstHeader, isLastHeader, isUseCase, keepRowWithNext, stripDirtyDataBold, wideFallbackMaxHalfPt, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
		})
		return nextRow
	})
}

func ensureRowProperties(rowXML string, repeatingHeader, cantSplit bool) string {
	trPr := tblRowPropsPattern.FindString(rowXML)
	body := ""
	if trPr != "" {
		body = elementInnerBody(trPr, "w:trPr")
	}
	if repeatingHeader && !strings.Contains(body, "<w:tblHeader") {
		body += `<w:tblHeader/>`
	}
	if cantSplit && !strings.Contains(body, "<w:cantSplit") {
		body += `<w:cantSplit/>`
	}
	if trPr == "" && body == "" {
		return rowXML
	}
	updatedTrPr := `<w:trPr>` + body + `</w:trPr>`
	if tblRowPropsPattern.MatchString(rowXML) {
		return replaceFirstMatch(rowXML, tblRowPropsPattern, updatedTrPr)
	}
	if idx := strings.Index(rowXML, ">"); idx >= 0 {
		return rowXML[:idx+1] + updatedTrPr + rowXML[idx+1:]
	}
	return rowXML
}

func normalizeSingleCellWithSpec(
	cellXML string,
	widthTwips int,
	threeLine bool,
	borderSpec ooxmlpatch.TableBordersSpec,
	isHeaderRow bool,
	headerRows int,
	isFirstHeader bool,
	isLastHeader bool,
	isUseCaseTable bool,
	keepRowWithNext bool,
	stripDirtyDataBold bool,
	wideFallbackMaxHalfPt string,
	cellStyle paragraphStyle,
	hasCellStyle bool,
	headerStyle paragraphStyle,
	hasHeaderStyle bool,
) string {
	next := cellXML
	if widthTwips > 0 || threeLine {
		tcPr := tblCellPropsPattern.FindString(next)
		if tcPr == "" {
			tcPr = `<w:tcPr/>`
		}
		body := elementInnerBody(tcPr, "w:tcPr")
		if widthTwips > 0 {
			body = tblCellWidthPattern.ReplaceAllString(body, "")
			body = fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, widthTwips) + body
		}
		if !strings.Contains(body, "<w:vAlign") {
			body += `<w:vAlign w:val="center"/>`
		}
		if threeLine {
			// 核心跨页设计：清除旧单元格边框覆盖与底纹，仅在表头行显式设置顶线与栏目细底线；
			// 数据行绝不写 <w:bottom w:val="nil"/>，从而使表级 <w:tblBorders><w:bottom/> 在跨页拆分页底自动画封底线！
			body = tblCellBordersPattern.ReplaceAllString(body, "")
			body = tblShdPattern.ReplaceAllString(body, "")
			if isHeaderRow {
				if headerRows <= 1 {
					body += fmt.Sprintf(
						`<w:tcBorders>`+
							`<w:top w:val="single" w:sz="%d" w:space="0" w:color="000000"/>`+
							`<w:left w:val="nil"/>`+
							`<w:bottom w:val="single" w:sz="%d" w:space="0" w:color="000000"/>`+
							`<w:right w:val="nil"/>`+
							`</w:tcBorders>`,
						borderSpec.TopSize, borderSpec.HeaderSize,
					)
				} else {
					var bdr strings.Builder
					bdr.WriteString(`<w:tcBorders>`)
					if isFirstHeader {
						fmt.Fprintf(&bdr, `<w:top w:val="single" w:sz="%d" w:space="0" w:color="000000"/>`, borderSpec.TopSize)
					}
					bdr.WriteString(`<w:left w:val="nil"/>`)
					if isLastHeader {
						fmt.Fprintf(&bdr, `<w:bottom w:val="single" w:sz="%d" w:space="0" w:color="000000"/>`, borderSpec.HeaderSize)
					} else if !strings.Contains(body, "<w:vMerge") {
						bdr.WriteString(`<w:bottom w:val="single" w:sz="4" w:space="0" w:color="000000"/>`)
					}
					bdr.WriteString(`<w:right w:val="nil"/>`)
					bdr.WriteString(`</w:tcBorders>`)
					body += bdr.String()
				}
			}
		}
		updatedTcPr := `<w:tcPr>` + body + `</w:tcPr>`
		if tblCellPropsPattern.MatchString(next) {
			next = replaceFirstMatch(next, tblCellPropsPattern, updatedTcPr)
		} else if idx := strings.Index(next, ">"); idx >= 0 {
			next = next[:idx+1] + updatedTcPr + next[idx+1:]
		}
	}
	activeStyle, applyActiveStyle := cellStyle, hasCellStyle
	if isHeaderRow && hasHeaderStyle {
		activeStyle, applyActiveStyle = headerStyle, true
	}
	if applyActiveStyle {
		cellTextLen := len([]rune(strings.TrimSpace(paragraphPlainText(next))))
		multiParaInCell := len(tblParagraphPattern.FindAllString(next, -1)) > 1
		preserveLeftForProse := !isHeaderRow && (cellTextLen >= longCellProseRunesThresh || (isUseCaseTable && (multiParaInCell || cellTextLen >= 16)))

		next = tblParagraphPattern.ReplaceAllStringFunc(next, func(pXML string) string {
			pStyle := activeStyle
			zero := 0
			pStyle.firstLineChars = &zero
			pStyle.firstLineTwips = &zero
			pStyle.leftChars = &zero
			pStyle.leftTwips = &zero
			pStyle.beforeTwips = &zero
			pStyle.afterTwips = &zero
			pStyle.beforeLines = &zero
			pStyle.afterLines = &zero
			if pStyle.line == "" {
				pStyle.line = "240"
				pStyle.lineRule = "auto"
			} else if pStyle.lineRule == "" {
				pStyle.lineRule = "auto"
			}
			pStyle.italicSet = false
			if isHeaderRow {
				if !hasHeaderStyle || !headerStyle.boldSet {
					pStyle.boldSet = false
				}
			} else {
				if cellStyle.boldSet {
					pStyle.bold = cellStyle.bold
				} else {
					pStyle.bold = false
				}
				pStyle.boldSet = true
			}
			if pStyle.fontSize != "" && pStyle.complexSize == "" {
				pStyle.complexSize = pStyle.fontSize
			}
			if wideFallbackMaxHalfPt != "" {
				if maxV, err := strconv.Atoi(wideFallbackMaxHalfPt); err == nil && maxV > 0 {
					if curV, err2 := strconv.Atoi(strings.TrimSpace(pStyle.fontSize)); err2 == nil && curV > maxV {
						pStyle.fontSize = wideFallbackMaxHalfPt
					} else if strings.TrimSpace(pStyle.fontSize) == "" {
						pStyle.fontSize = wideFallbackMaxHalfPt
					}
					if curCV, err2 := strconv.Atoi(strings.TrimSpace(pStyle.complexSize)); err2 == nil && curCV > maxV {
						pStyle.complexSize = wideFallbackMaxHalfPt
					} else if strings.TrimSpace(pStyle.complexSize) == "" {
						pStyle.complexSize = wideFallbackMaxHalfPt
					}
				}
			}
			if keepRowWithNext {
				pStyle.keepNext = true
				pStyle.keepNextSet = true
			}
			// 保护用例表/长文本单元格左对齐，防止大段文字被强制居中毁版
			if preserveLeftForProse && pStyle.alignment == "center" {
				pStyle.alignment = "left"
			}
			updated := applyParagraphProperties(pXML, pStyle)
			if threeLine {
				updated, _ = applyLegacyParagraphSpec(updated, ooxmlpatch.ParagraphPropertiesSpec{SnapToGridOff: true})
			}
			updated = syncTableParagraphMarkRPr(updated, pStyle)
			updated = runPattern.ReplaceAllStringFunc(updated, func(run string) string {
				if strings.Contains(run, "<m:oMath") {
					return run
				}
				rStyle := pStyle
				txt := paragraphPlainText(run)
				if !templateprofile.FontSlotApplies("FontASCII", txt) {
					rStyle.asciiFont = ""
				}
				if !templateprofile.FontSlotApplies("FontHAnsi", txt) {
					rStyle.hAnsiFont = ""
				}
				if !templateprofile.FontSlotApplies("FontEastAsia", txt) {
					rStyle.eastAsiaFont = ""
				}
				styledRun := applyRunProperties(run, rStyle)
				if threeLine {
					styledRun = cleanTableRunVisualArtifacts(styledRun)
				}
				return styledRun
			})
			return updated
		})
	} else {
		next = tblParagraphPattern.ReplaceAllStringFunc(next, func(pXML string) string {
			patched, _ := clearTableCellParagraphIndentXML(pXML)
			patched = normalizeFallbackTableCellSpacingAndAlignXML(patched, isHeaderRow)
			if !isHeaderRow && stripDirtyDataBold {
				patched = stripExplicitBoldInTableCellParagraphXML(patched)
			}
			if wideFallbackMaxHalfPt != "" {
				patched = clampTableCellParagraphFontSizeXML(patched, wideFallbackMaxHalfPt)
			}
			if keepRowWithNext {
				patched, _ = ensureParagraphKeepNextXML(patched)
			}
			return patched
		})
	}
	return next
}

var (
	tblSzTagPat   = regexp.MustCompile(`<w:sz\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	tblSzCsTagPat = regexp.MustCompile(`<w:szCs\b[^>]*\bw:val="(\d+)"[^>]*/>`)
)

func clampRPrFontSizeHalfPt(rPr, maxHalfPtStr string, maxHalfPt int) string {
	updated := rPr
	hasSz := false
	updated = tblSzTagPat.ReplaceAllStringFunc(updated, func(tag string) string {
		hasSz = true
		if m := tblSzTagPat.FindStringSubmatch(tag); len(m) == 2 {
			if v, err := strconv.Atoi(m[1]); err == nil && v > maxHalfPt {
				return fmt.Sprintf(`<w:sz w:val="%s"/>`, maxHalfPtStr)
			}
		}
		return tag
	})
	hasSzCs := false
	updated = tblSzCsTagPat.ReplaceAllStringFunc(updated, func(tag string) string {
		hasSzCs = true
		if m := tblSzCsTagPat.FindStringSubmatch(tag); len(m) == 2 {
			if v, err := strconv.Atoi(m[1]); err == nil && v > maxHalfPt {
				return fmt.Sprintf(`<w:szCs w:val="%s"/>`, maxHalfPtStr)
			}
		}
		return tag
	})
	if !hasSz || !hasSzCs {
		insert := ""
		if !hasSz {
			insert += fmt.Sprintf(`<w:sz w:val="%s"/>`, maxHalfPtStr)
		}
		if !hasSzCs {
			insert += fmt.Sprintf(`<w:szCs w:val="%s"/>`, maxHalfPtStr)
		}
		if strings.HasSuffix(updated, "/>") {
			updated = `<w:rPr>` + insert + `</w:rPr>`
		} else if closeIdx := strings.LastIndex(updated, "</w:rPr>"); closeIdx >= 0 {
			updated = updated[:closeIdx] + insert + updated[closeIdx:]
		}
	}
	return updated
}

// clampTableCellParagraphFontSizeXML 将紧凑多列宽表的单元格字号向下收敛至 maxHalfPtStr（绝不放大原本更小的字号，
// 绝不修改 <m:oMath> 内公式字号或任何 <w:t> 文本）。
func clampTableCellParagraphFontSizeXML(paraXML, maxHalfPtStr string) string {
	maxVal, err := strconv.Atoi(strings.TrimSpace(maxHalfPtStr))
	if err != nil || maxVal <= 0 {
		return paraXML
	}
	next := paraXML
	if pPrLoc := paragraphPropertiesPattern.FindStringIndex(next); pPrLoc != nil {
		pPr := next[pPrLoc[0]:pPrLoc[1]]
		if rPrLoc := tblPPrRPrPattern.FindStringIndex(pPr); rPrLoc != nil {
			oldRPr := pPr[rPrLoc[0]:rPrLoc[1]]
			newRPr := clampRPrFontSizeHalfPt(oldRPr, maxHalfPtStr, maxVal)
			if newRPr != oldRPr {
				nextPPr := pPr[:rPrLoc[0]] + newRPr + pPr[rPrLoc[1]:]
				next = next[:pPrLoc[0]] + nextPPr + next[pPrLoc[1]:]
			}
		}
	}
	next = runPattern.ReplaceAllStringFunc(next, func(run string) string {
		if strings.Contains(run, "<m:oMath") {
			return run
		}
		if loc := dirtyRPrBlockPattern.FindStringIndex(run); loc != nil {
			oldRPr := run[loc[0]:loc[1]]
			newRPr := clampRPrFontSizeHalfPt(oldRPr, maxHalfPtStr, maxVal)
			if newRPr != oldRPr {
				return run[:loc[0]] + newRPr + run[loc[1]:]
			}
			return run
		}
		if openEnd := strings.Index(run, ">"); openEnd >= 0 && !strings.HasSuffix(run[:openEnd+1], "/>") {
			insert := fmt.Sprintf(`<w:rPr><w:sz w:val="%s"/><w:szCs w:val="%s"/></w:rPr>`, maxHalfPtStr, maxHalfPtStr)
			return run[:openEnd+1] + insert + run[openEnd+1:]
		}
		return run
	})
	return next
}

var (
	tblExplicitBoldTagPat = regexp.MustCompile(`<w:b(?:Cs)?(?:\s*/>|\s+w:val="(?:1|true)"\s*/>)`)
	tblSpacingTagPat      = regexp.MustCompile(`<w:spacing\b[^>]*/>`)
	tblJcBothTagPat       = regexp.MustCompile(`<w:jc\b[^>]*\bw:val="both"[^>]*/>`)
	tblSimpleNumCellPat   = regexp.MustCompile(`^[<>≤≥+\-±]?\d+(?:[.,]\d+)?%?$`)
)

func normalizeFallbackTableCellSpacingAndAlignXML(paraXML string, isHeaderRow bool) string {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc == nil {
		return paraXML
	}
	pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
	nextPPr := pPr
	// 1. 仅当段落已声明松散行距（w:line > 260）或非零段前/段后时，收敛为紧凑单倍行距
	if spTag := tblSpacingTagPat.FindString(nextPPr); spTag != "" {
		needCompact := false
		if v, ok := parseXMLIntAttr(spTag, "w:line"); ok && v > 260 {
			needCompact = true
		}
		if v, ok := parseXMLIntAttr(spTag, "w:before"); ok && v > 0 {
			needCompact = true
		}
		if v, ok := parseXMLIntAttr(spTag, "w:after"); ok && v > 0 {
			needCompact = true
		}
		if needCompact {
			nextPPr = tblSpacingTagPat.ReplaceAllString(nextPPr, `<w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/>`)
		}
	}
	// 2. 短文本/数值单元格的 w:jc="both" 改为居中（表头或纯数字/百分比）或左对齐，避免字距拉伸
	if tblJcBothTagPat.MatchString(nextPPr) {
		txt := strings.TrimSpace(paragraphPlainText(paraXML))
		if len([]rune(txt)) <= 12 && !strings.ContainsAny(txt, "。！？；") {
			if isHeaderRow || tblSimpleNumCellPat.MatchString(txt) {
				nextPPr = tblJcBothTagPat.ReplaceAllString(nextPPr, `<w:jc w:val="center"/>`)
			} else {
				nextPPr = tblJcBothTagPat.ReplaceAllString(nextPPr, `<w:jc w:val="left"/>`)
			}
		}
	}
	if nextPPr == pPr {
		return paraXML
	}
	return paraXML[:pPrLoc[0]] + nextPPr + paraXML[pPrLoc[1]:]
}

func stripExplicitBoldInTableCellParagraphXML(paraXML string) string {
	// 仅在 <w:pPr><w:rPr> 与非 <m:oMath> 的 <w:r><w:rPr> 中剥离脏加粗标签
	next := paraXML
	if pPrLoc := paragraphPropertiesPattern.FindStringIndex(next); pPrLoc != nil {
		pPr := next[pPrLoc[0]:pPrLoc[1]]
		cleanedPPr := tblPPrRPrPattern.ReplaceAllStringFunc(pPr, func(rPr string) string {
			return tblExplicitBoldTagPat.ReplaceAllString(rPr, "")
		})
		if cleanedPPr != pPr {
			next = next[:pPrLoc[0]] + cleanedPPr + next[pPrLoc[1]:]
		}
	}
	next = runPattern.ReplaceAllStringFunc(next, func(run string) string {
		if strings.Contains(run, "<m:oMath") {
			return run
		}
		return dirtyRPrBlockPattern.ReplaceAllStringFunc(run, func(rPr string) string {
			return tblExplicitBoldTagPat.ReplaceAllString(rPr, "")
		})
	})
	return next
}

func cleanTableRunVisualArtifacts(run string) string {
	loc := dirtyRPrBlockPattern.FindStringIndex(run)
	if loc == nil {
		return run
	}
	rPr := run[loc[0]:loc[1]]
	updated := stripRunCharSpacingAndStrike(rPr)
	updated = dirtyHighlightPattern.ReplaceAllString(updated, "")
	updated = tblShdPattern.ReplaceAllString(updated, "")
	updated = tblRunHyperlinkRStyle.ReplaceAllString(updated, "")
	updated = tblRunUnderlinePattern.ReplaceAllStringFunc(updated, func(tag string) string {
		if strings.Contains(tag, `w:val="none"`) {
			return tag
		}
		return `<w:u w:val="none"/>`
	})
	updated = dirtyColorPattern.ReplaceAllStringFunc(updated, func(tag string) string {
		m := dirtyColorValAttrPattern.FindStringSubmatch(tag)
		if len(m) == 2 {
			hex := strings.ToUpper(strings.TrimSpace(m[1]))
			if dirtyPasteDarkGrayColors[hex] || dirtyReferenceWebBlueColors[hex] {
				return `<w:color w:val="000000"/>`
			}
		}
		return tag
	})
	if updated == rPr {
		return run
	}
	return run[:loc[0]] + updated + run[loc[1]:]
}

var tblPPrRPrPattern = regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>|<w:rPr\b[^>]*/>`)

func syncTableParagraphMarkRPr(paraXML string, style paragraphStyle) string {
	loc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if loc == nil {
		return paraXML
	}
	pPr := paraXML[loc[0]:loc[1]]
	rPrLoc := tblPPrRPrPattern.FindStringIndex(pPr)
	if rPrLoc == nil {
		return paraXML
	}
	styledRun := applyRunProperties(`<w:r>`+pPr[rPrLoc[0]:rPrLoc[1]]+`</w:r>`, style)
	newRPr := tblPPrRPrPattern.FindString(styledRun)
	if newRPr == "" {
		return paraXML
	}
	newPPr := pPr[:rPrLoc[0]] + newRPr + pPr[rPrLoc[1]:]
	return paraXML[:loc[0]] + newPPr + paraXML[loc[1]:]
}

// bindCaptionAndFigureKeepNext 自动为紧邻表格上方的表题段注入 <w:keepNext/>（仅应用模板显式声明的 table_caption 属性，
// 不硬编码未声明的字体、字号、对齐或段前段后间距）、为紧邻图题上方的单图段补齐 <w:keepNext/>、
// 并为紧随业务表之后的首个正文段补齐段前 1 行空距，确保图表与前后正文空 1 行。
var shortSubitemGuidePattern = regexp.MustCompile(`^(?:[①②③④⑤⑥⑦⑧⑨⑩]|[（(][1-9][）)]|[1-9][）)])`)

func bindCaptionAndFigureKeepNext(documentXML string, profile *templateprofile.Profile) (string, int) {
	elemPattern := regexp.MustCompile(`(?s)<w:p\b[^>]*/>|<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	locs := elemPattern.FindAllStringIndex(documentXML, -1)
	if len(locs) < 2 {
		return documentXML, 0
	}
	firstBodyOffset := findFirstBodyHeadingOffset(documentXML)
	var capStyle paragraphStyle
	hasCapStyle := false
	allowKeepNext := true
	if profile != nil {
		if r, ok := profile.Styles["table_caption"]; ok {
			if r.KeepNextSet && !r.KeepNext {
				allowKeepNext = false
			}
			executable, _ := templateprofile.ExecutableStyle(r)
			if st, valid := paragraphStyleFromTemplateProfile(executable); valid {
				capStyle = st
				hasCapStyle = true
			}
		}
	}
	if allowKeepNext {
		capStyle.keepNext = true
		capStyle.keepNextSet = true
	}

	editsByIdx := map[int]string{}
	markKeepNext := func(idx int) {
		base := documentXML[locs[idx][0]:locs[idx][1]]
		if edited, ok := editsByIdx[idx]; ok {
			base = edited
		}
		if patched, changed := ensureParagraphKeepNextXML(base); changed {
			editsByIdx[idx] = patched
		}
	}
	hasEmbeddedGraphicObject := func(elem string) bool {
		if !strings.Contains(elem, "<w:object") {
			return false
		}
		lower := strings.ToLower(elem)
		if strings.Contains(lower, "equation") || strings.Contains(lower, "mathtype") || strings.Contains(lower, "dsmt") {
			return false
		}
		return strings.Contains(lower, "<v:imagedata") || strings.Contains(lower, "visio.drawing")
	}
	isStandaloneImagePara := func(elem, plainText string) bool {
		return strings.HasPrefix(elem, "<w:p") &&
			!strings.Contains(elem, "<w:sectPr") &&
			(strings.Contains(elem, "<w:drawing") || strings.Contains(elem, "<w:pict") || hasEmbeddedGraphicObject(elem)) &&
			len([]rune(plainText)) <= 4
	}
	nextContentElemIndex := func(start, maxBlankGap int) (int, string, bool) {
		blanks := 0
		for j := start; j < len(locs); j++ {
			cand := documentXML[locs[j][0]:locs[j][1]]
			if isPureBlankImageGapPara(cand) {
				blanks++
				if blanks > maxBlankGap {
					return -1, "", false
				}
				continue
			}
			return j, cand, true
		}
		return -1, "", false
	}

	for i := 0; i+1 < len(locs); i++ {
		cur := documentXML[locs[i][0]:locs[i][1]]
		nxt := documentXML[locs[i+1][0]:locs[i+1][1]]
		if strings.HasPrefix(cur, "<w:tbl") && !isProtectedCoverOrFormulaTableAt(cur, firstBodyOffset >= 0 && locs[i][0] >= firstBodyOffset) && strings.HasPrefix(nxt, "<w:p") && !strings.Contains(nxt, "<w:sectPr") {
			nxtTxt := strings.TrimSpace(paragraphPlainText(nxt))
			if isTableNoteParagraph(nxtTxt) {
				// 表注紧贴表格底线：不加段前空 1 行，统一为表体字号/左对齐/单倍行距/零缩进，并把表格末行绑定 keepNext 防表注孤立
				baseTbl := cur
				if edited, ok := editsByIdx[i]; ok {
					baseTbl = edited
				}
				if pinnedTbl, changed := keepTableLastRowWithNext(baseTbl); changed {
					editsByIdx[i] = pinnedTbl
				}
				noteStyle := buildTableNoteStyle(profile)
				styledNote := applyParagraphProperties(nxt, noteStyle)
				styledNote = runPattern.ReplaceAllStringFunc(styledNote, func(run string) string {
					if strings.Contains(run, "<m:oMath") || strings.Contains(run, "<w:fldChar") {
						return run
					}
					rStyle := noteStyle
					txt := paragraphPlainText(run)
					if !templateprofile.FontSlotApplies("FontASCII", txt) {
						rStyle.asciiFont = ""
					}
					if !templateprofile.FontSlotApplies("FontHAnsi", txt) {
						rStyle.hAnsiFont = ""
					}
					if !templateprofile.FontSlotApplies("FontEastAsia", txt) {
						rStyle.eastAsiaFont = ""
					}
					return applyRunProperties(run, rStyle)
				})
				if styledNote != nxt {
					editsByIdx[i+1] = styledNote
				}
			} else if nxtTxt != "" && !tblCaptionCheckPattern.MatchString(nxtTxt) && !strings.Contains(nxt, "w:beforeLines=") && !strings.Contains(nxt, `w:before="`) {
				patchedAfterTbl, _ := applyLegacyParagraphSpec(nxt, ooxmlpatch.ParagraphPropertiesSpec{BeforeLines: 100, BeforeLinesSet: true})
				if patchedAfterTbl != nxt {
					editsByIdx[i+1] = patchedAfterTbl
				}
			}
			continue
		}
		if !strings.HasPrefix(cur, "<w:p") || strings.Contains(cur, "<w:sectPr") {
			continue
		}
		curTxt := strings.TrimSpace(paragraphPlainText(cur))
		// 情况 A：当前段为表题（表X.X ...），紧邻下方（可跨纯空段及紧随的英文副表题）为表格 <w:tbl> 或截图形式表格
		if tblCaptionCheckPattern.MatchString(curTxt) && len([]rune(curTxt)) <= 120 {
			targetIdx := -1
			for j := i + 1; j < len(locs) && j <= i+4; j++ {
				cand := documentXML[locs[j][0]:locs[j][1]]
				if strings.HasPrefix(cand, "<w:tbl") {
					targetIdx = j
					break
				}
				if !strings.HasPrefix(cand, "<w:p") || strings.Contains(cand, "<w:sectPr") {
					break
				}
				candTxt := strings.TrimSpace(paragraphPlainText(cand))
				if isStandaloneImagePara(cand, candTxt) {
					targetIdx = j
					break
				}
				if candTxt == "" || (!englishTblCaptionPattern.MatchString(curTxt) && englishTblCaptionPattern.MatchString(candTxt) && len([]rune(candTxt)) <= 120) {
					continue
				}
				break
			}
			if targetIdx > i {
				var patched string
				if hasCapStyle && !englishTblCaptionPattern.MatchString(curTxt) {
					patched = applyParagraphStyle(cur, capStyle)
				} else {
					patched = cur
				}
				if allowKeepNext {
					patched, _ = ensureParagraphKeepNextXML(patched)
				}
				if patched != cur {
					editsByIdx[i] = patched
				}
				if allowKeepNext {
					for k := i + 1; k < targetIdx; k++ {
						markKeepNext(k)
					}
				}
				continue
			}
		}
		// 情况 B：当前段为单图段落（含 drawing/pict 且几乎无正文文字），向前扫描最多 12 个元素（可跨连续纯空段、
		// 兄弟子图与短子图标签）直至命中下方中/英文总图题时，将整条防断页链（图片及中间子图标签/空段）均注入 keepNext；
		// 同时检查紧邻上方短子项导引行（如「① 实现界面」或紧跟 keepNext 标题的短行），绑定 keepNext 防标题与大图分离。
		if isStandaloneImagePara(cur, curTxt) {
			if i > 0 {
				prevIdx := i - 1
				if prevIdx >= 0 && isPureBlankImageGapPara(documentXML[locs[prevIdx][0]:locs[prevIdx][1]]) && prevIdx > 0 {
					prevIdx--
				}
				prevElem := documentXML[locs[prevIdx][0]:locs[prevIdx][1]]
				if strings.HasPrefix(prevElem, "<w:p") && !strings.Contains(prevElem, "<w:sectPr") && !isStandaloneImagePara(prevElem, strings.TrimSpace(paragraphPlainText(prevElem))) {
					prevTxt := strings.TrimSpace(paragraphPlainText(prevElem))
					prevLen := len([]rune(prevTxt))
					if prevLen >= 2 && prevLen <= 20 &&
						!strings.ContainsAny(prevTxt, "。！？；") &&
						!figCaptionCheckPattern.MatchString(prevTxt) &&
						!tblCaptionCheckPattern.MatchString(prevTxt) {
						isSubitemGuide := shortSubitemGuidePattern.MatchString(prevTxt) || strings.HasSuffix(prevTxt, "：")
						followsKeepNextHeading := false
						if !isSubitemGuide && prevIdx > 0 {
							gpIdx := prevIdx - 1
							gpElem := documentXML[locs[gpIdx][0]:locs[gpIdx][1]]
							if edited, ok := editsByIdx[gpIdx]; ok {
								gpElem = edited
							}
							if strings.Contains(gpElem, "<w:keepNext/>") || strings.Contains(gpElem, `<w:keepNext w:val="true"/>`) || strings.Contains(gpElem, `<w:keepNext w:val="1"/>`) {
								followsKeepNextHeading = true
							}
						}
						if isSubitemGuide || followsKeepNextHeading {
							for k := prevIdx; k < i; k++ {
								markKeepNext(k)
							}
						}
					}
				}
			}
			blankStreak := 0
			for j := i + 1; j < len(locs) && j <= i+12; j++ {
				cand := documentXML[locs[j][0]:locs[j][1]]
				if strings.HasPrefix(cand, "<w:tbl") || !strings.HasPrefix(cand, "<w:p") {
					break
				}
				if strings.Contains(cand, "<w:sectPr") {
					// 连续分节符段落若本身即为下方图题（如双栏英文综述 Figure 10），仍需将上方图片与子图标签绑定 keepNext；
					// 绝不给携带 sectPr 的图题自身写入 keepNext，避免破坏分节。
					if strings.Contains(cand, `w:val="continuous"`) {
						jTxt := strings.TrimSpace(paragraphPlainText(cand))
						if figCaptionCheckPattern.MatchString(jTxt) && len([]rune(jTxt)) <= 180 {
							for k := i; k < j; k++ {
								markKeepNext(k)
							}
						}
					}
					break
				}
				if isPureBlankImageGapPara(cand) {
					blankStreak++
					if blankStreak > 6 {
						break
					}
					continue
				}
				blankStreak = 0
				jTxt := strings.TrimSpace(paragraphPlainText(cand))
				if figCaptionCheckPattern.MatchString(jTxt) && len([]rune(jTxt)) <= 120 {
					captionEnd := j
					baseKey := extractFigureCaptionNumberKey(jTxt)
					// 双语图题保护：命中图题后仅当紧随其后的是同图号互补双语图题（如 图2-9 + Figure 2-9）时，才并入防断页链
					if baseKey != "" {
						nextNonEmpty := 0
						blankAfterCap := 0
						for m := j + 1; m < len(locs) && nextNonEmpty < 2; m++ {
							mc := documentXML[locs[m][0]:locs[m][1]]
							if strings.HasPrefix(mc, "<w:tbl") || strings.Contains(mc, "<w:sectPr") || !strings.HasPrefix(mc, "<w:p") {
								break
							}
							if isPureBlankImageGapPara(mc) {
								blankAfterCap++
								if blankAfterCap > 2 {
									break
								}
								continue
							}
							blankAfterCap = 0
							nextNonEmpty++
							mTxt := strings.TrimSpace(paragraphPlainText(mc))
							if figCaptionCheckPattern.MatchString(mTxt) && len([]rune(mTxt)) <= 160 && extractFigureCaptionNumberKey(mTxt) == baseKey {
								captionEnd = m
								continue
							}
							break
						}
					}
					for k := i; k < captionEnd; k++ {
						markKeepNext(k)
					}
					break
				}
				if isStandaloneImagePara(cand, jTxt) || isSubfigureLabelText(jTxt) {
					continue
				}
				break
			}
			continue
		}
		// 情况 C1：同段图文防拆（如 Visio <w:object> 与 <w:br/> 图题在同一段落内）：注入 <w:keepLines/>，
		// 若紧随其后存在同图号英文副图题（如 Figure 3-19 ...），同步注入 <w:keepNext/> 确保图+中英双题同页。
		if !strings.Contains(cur, "<w:sectPr") &&
			(strings.Contains(cur, "<w:drawing") || strings.Contains(cur, "<w:pict") || hasEmbeddedGraphicObject(cur)) &&
			figCaptionCheckPattern.MatchString(curTxt) && len([]rune(curTxt)) <= 160 {
			baseCur := cur
			if edited, ok := editsByIdx[i]; ok {
				baseCur = edited
			}
			patched, changed := ensureParagraphKeepLinesXML(baseCur)
			if baseKey := extractFigureCaptionNumberKey(curTxt); baseKey != "" {
				if j, cand, ok := nextContentElemIndex(i+1, 2); ok && strings.HasPrefix(cand, "<w:p") && !strings.Contains(cand, "<w:sectPr") {
					jTxt := strings.TrimSpace(paragraphPlainText(cand))
					if figCaptionCheckPattern.MatchString(jTxt) && len([]rune(jTxt)) <= 160 && extractFigureCaptionNumberKey(jTxt) == baseKey {
						if knPatched, knChanged := ensureParagraphKeepNextXML(patched); knChanged {
							patched = knPatched
							changed = true
						}
						for k := i + 1; k < j; k++ {
							markKeepNext(k)
						}
					}
				}
			}
			if changed && patched != cur {
				editsByIdx[i] = patched
			}
			continue
		}
		// 情况 C：当前段为上方图题，跳过最多 3 个纯空段找到独立图片段（且该图片之后并非另有下方图题）时，给上方图题及中间空段注入 keepNext
		if figCaptionCheckPattern.MatchString(curTxt) && len([]rune(curTxt)) <= 120 {
			if j, cand, ok := nextContentElemIndex(i+1, 3); ok {
				jTxt := strings.TrimSpace(paragraphPlainText(cand))
				if isStandaloneImagePara(cand, jTxt) {
					hasBelowCap := false
					if j2, cand2, ok2 := nextContentElemIndex(j+1, 6); ok2 && j2 > j && strings.HasPrefix(cand2, "<w:p") && !strings.Contains(cand2, "<w:sectPr") {
						j2Txt := strings.TrimSpace(paragraphPlainText(cand2))
						hasBelowCap = figCaptionCheckPattern.MatchString(j2Txt) && len([]rune(j2Txt)) <= 120
					}
					if !hasBelowCap {
						for k := i; k < j; k++ {
							markKeepNext(k)
						}
					}
				}
			}
		}
	}
	if len(editsByIdx) == 0 {
		return documentXML, 0
	}
	var out strings.Builder
	out.Grow(len(documentXML) + len(editsByIdx)*16)
	cursor := 0
	for i := 0; i < len(locs); i++ {
		val, ok := editsByIdx[i]
		if !ok {
			continue
		}
		start, end := locs[i][0], locs[i][1]
		if start < cursor {
			continue
		}
		out.WriteString(documentXML[cursor:start])
		out.WriteString(val)
		cursor = end
	}
	out.WriteString(documentXML[cursor:])
	return out.String(), len(editsByIdx)
}

var (
	subfigPrefixLabelPattern  = regexp.MustCompile(`(?i)^[\(（]?[a-z][\)）\.]`)
	chapterPrefixGuardPattern = regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|\d+(?:\.\d+)*\s*\S+)`)
	tableNotePrefixPattern    = regexp.MustCompile(`(?i)^(?:注|表注|资料来源|数据来源|来源|note|source)\s*[:：]`)
)

func isTableNoteParagraph(txt string) bool {
	trimmed := strings.TrimSpace(txt)
	if trimmed == "" || len([]rune(trimmed)) > 160 {
		return false
	}
	return tableNotePrefixPattern.MatchString(trimmed)
}

func keepTableLastRowWithNext(tableXML string) (string, bool) {
	rowLocs := tblRowPattern.FindAllStringIndex(tableXML, -1)
	if len(rowLocs) == 0 {
		return tableXML, false
	}
	last := rowLocs[len(rowLocs)-1]
	lastRow := tableXML[last[0]:last[1]]
	changed := false
	updatedRow := tblParagraphPattern.ReplaceAllStringFunc(lastRow, func(pXML string) string {
		if patched, ok := ensureParagraphKeepNextXML(pXML); ok {
			changed = true
			return patched
		}
		return pXML
	})
	if !changed {
		return tableXML, false
	}
	return tableXML[:last[0]] + updatedRow + tableXML[last[1]:], true
}

func buildTableNoteStyle(profile *templateprofile.Profile) paragraphStyle {
	zero := 0
	style := paragraphStyle{
		eastAsiaFont:   "宋体",
		asciiFont:      "Times New Roman",
		hAnsiFont:      "Times New Roman",
		fontSize:       "18", // 小五号兜底
		complexSize:    "18",
		alignment:      "left",
		line:           "240",
		lineRule:       "auto",
		firstLineChars: &zero,
		firstLineTwips: &zero,
		leftChars:      &zero,
		leftTwips:      &zero,
		beforeTwips:    &zero,
		afterTwips:     &zero,
		beforeLines:    &zero,
		afterLines:     &zero,
		boldSet:        false,
		italicSet:      false,
	}
	if cellStyle, ok := resolveTableCellParagraphStyle(profile); ok {
		if cellStyle.eastAsiaFont != "" {
			style.eastAsiaFont = cellStyle.eastAsiaFont
		}
		if cellStyle.asciiFont != "" {
			style.asciiFont = cellStyle.asciiFont
			style.hAnsiFont = cellStyle.hAnsiFont
		}
		if cellStyle.fontSize != "" {
			style.fontSize = cellStyle.fontSize
			style.complexSize = cellStyle.fontSize
		}
	}
	return style
}

var (
	shortEnglishSubfigWordPat = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9\-/]*$`)
	figureCaptionNumKeyPat    = regexp.MustCompile(`(?i)^(?:(?:附)?图\s*|(?:figure|fig\.?)\s*)([A-Za-z]?\s*\d+(?:[-.．]\d+)*)`)
)

func extractFigureCaptionNumberKey(txt string) string {
	m := figureCaptionNumKeyPat.FindStringSubmatch(strings.TrimSpace(txt))
	if len(m) != 2 {
		return ""
	}
	norm := strings.Join(strings.Fields(m[1]), "")
	norm = strings.NewReplacer(".", "-", "．", "-").Replace(norm)
	return strings.ToLower(norm)
}

func isSubfigureLabelText(txt string) bool {
	trimmed := strings.TrimSpace(txt)
	if trimmed == "" || strings.ContainsAny(trimmed, "。！？；") || len([]rune(trimmed)) > 80 {
		return false
	}
	if subfigPrefixLabelPattern.MatchString(trimmed) {
		return true
	}
	if len([]rune(trimmed)) <= 16 && !chapterPrefixGuardPattern.MatchString(trimmed) && !figCaptionCheckPattern.MatchString(trimmed) && !tblCaptionCheckPattern.MatchString(trimmed) {
		return true
	}
	// 短英文子图注（如 "Negative  order component"、"Dc voltage controller"）：<= 48 字符且 <= 6 个词
	if len([]rune(trimmed)) <= 48 && !strings.HasSuffix(trimmed, ".") &&
		!chapterPrefixGuardPattern.MatchString(trimmed) && !figCaptionCheckPattern.MatchString(trimmed) && !tblCaptionCheckPattern.MatchString(trimmed) {
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && len(fields) <= 6 {
			allASCIIWord := true
			for _, f := range fields {
				if !shortEnglishSubfigWordPat.MatchString(f) {
					allASCIIWord = false
					break
				}
			}
			if allASCIIWord {
				return true
			}
		}
	}
	return false
}

func isPureBlankImageGapPara(elem string) bool {
	return strings.HasPrefix(elem, "<w:p") &&
		!strings.Contains(elem, "<w:sectPr") &&
		!strings.Contains(elem, "<w:drawing") &&
		!strings.Contains(elem, "<w:pict") &&
		strings.TrimSpace(paragraphPlainText(elem)) == ""
}

func clearTableCellParagraphIndentXML(paraXML string) (string, bool) {
	zeroInd := `<w:ind w:firstLine="0" w:firstLineChars="0" w:hanging="0" w:hangingChars="0"/>`
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		if indLoc := physTOCIndTagPattern.FindStringIndex(pPr); indLoc != nil {
			indTag := pPr[indLoc[0]:indLoc[1]]
			nextInd := indTag
			for _, attr := range []string{"w:firstLine", "w:firstLineChars", "w:hanging", "w:hangingChars"} {
				if strings.Contains(nextInd, attr+`=`) {
					nextInd = setOrInsertXMLAttr(nextInd, attr, "0")
				}
			}
			if !strings.Contains(nextInd, `w:firstLine=`) {
				nextInd = setOrInsertXMLAttr(nextInd, "w:firstLine", "0")
			}
			if !strings.Contains(nextInd, `w:firstLineChars=`) {
				nextInd = setOrInsertXMLAttr(nextInd, "w:firstLineChars", "0")
			}
			if nextInd == indTag {
				return paraXML, false
			}
			updatedPPr := pPr[:indLoc[0]] + nextInd + pPr[indLoc[1]:]
			return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:], true
		}
		inner := elementInnerBody(pPr, "w:pPr")
		updatedPPr := `<w:pPr>` + inner + zeroInd + `</w:pPr>`
		return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:], true
	}
	if strings.HasSuffix(strings.TrimSpace(paraXML), "/>") {
		trimEnd := strings.LastIndex(paraXML, "/>")
		if trimEnd >= 0 {
			return paraXML[:trimEnd] + `><w:pPr>` + zeroInd + `</w:pPr></w:p>`, true
		}
	}
	openEnd := strings.Index(paraXML, ">")
	if openEnd < 0 {
		return paraXML, false
	}
	return paraXML[:openEnd+1] + `<w:pPr>` + zeroInd + `</w:pPr>` + paraXML[openEnd+1:], true
}

func ensureParagraphKeepLinesXML(paraXML string) (string, bool) {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		if strings.Contains(pPr, `<w:keepLines w:val="0"/>`) || strings.Contains(pPr, `<w:keepLines w:val="false"/>`) {
			re := regexp.MustCompile(`<w:keepLines\b[^>]*/>`)
			updatedPPr := re.ReplaceAllString(pPr, `<w:keepLines/>`)
			return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:], true
		}
		if strings.Contains(pPr, "<w:keepLines") {
			return paraXML, false
		}
		inner := elementInnerBody(pPr, "w:pPr")
		updatedPPr := `<w:pPr>` + inner + `<w:keepLines/></w:pPr>`
		return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:], true
	}
	if strings.HasSuffix(strings.TrimSpace(paraXML), "/>") {
		trimEnd := strings.LastIndex(paraXML, "/>")
		if trimEnd >= 0 {
			return paraXML[:trimEnd] + `><w:pPr><w:keepLines/></w:pPr></w:p>`, true
		}
	}
	openEnd := strings.Index(paraXML, ">")
	if openEnd < 0 {
		return paraXML, false
	}
	return paraXML[:openEnd+1] + `<w:pPr><w:keepLines/></w:pPr>` + paraXML[openEnd+1:], true
}

func ensureParagraphKeepNextXML(paraXML string) (string, bool) {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
		if keepNextDisabledPattern.MatchString(pPr) {
			updatedPPr := keepNextDisabledPattern.ReplaceAllString(pPr, `<w:keepNext/>`)
			return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:], true
		}
		if strings.Contains(pPr, "<w:keepNext") {
			return paraXML, false
		}
		inner := elementInnerBody(pPr, "w:pPr")
		updatedPPr := `<w:pPr>` + inner + `<w:keepNext/></w:pPr>`
		return paraXML[:pPrLoc[0]] + updatedPPr + paraXML[pPrLoc[1]:], true
	}
	if strings.HasSuffix(strings.TrimSpace(paraXML), "/>") {
		trimEnd := strings.LastIndex(paraXML, "/>")
		if trimEnd >= 0 {
			return paraXML[:trimEnd] + `><w:pPr><w:keepNext/></w:pPr></w:p>`, true
		}
	}
	openEnd := strings.Index(paraXML, ">")
	if openEnd < 0 {
		return paraXML, false
	}
	return paraXML[:openEnd+1] + `<w:pPr><w:keepNext/></w:pPr>` + paraXML[openEnd+1:], true
}

// SplitCrossPageTableWithContinuedCaption 当模板明文要求跨页表格标注“续表 X.X”且渲染分页定位到第 splitRowIdx 行跨入下一页时，
// 安全地将原表在 splitRowIdx 处拆分为上下两张闭合三线表，并在第二张表上方插入携带表头重复的“续表”题注段落。
func SplitCrossPageTableWithContinuedCaption(
	documentXML string,
	targetTableOrdinal int,
	splitRowIdx int,
	continuedCaption string,
	captionAlign string,
	fontEastAsia string,
	fontASCII string,
	fontSizeHalfPt string,
) (string, bool) {
	if strings.TrimSpace(continuedCaption) == "" || splitRowIdx < 1 {
		return documentXML, false
	}
	tblLocs := tblElementPattern.FindAllStringIndex(documentXML, -1)
	if targetTableOrdinal < 0 || targetTableOrdinal >= len(tblLocs) {
		return documentXML, false
	}
	loc := tblLocs[targetTableOrdinal]
	tblXML := documentXML[loc[0]:loc[1]]
	if strings.Contains(tblXML, "<w:vMerge") {
		// 含跨行纵向合并单元格的表格不强行硬拆物理表结构，依赖原生 tblHeader + tblBorders 跨页封线保护拓扑
		return documentXML, false
	}
	rowLocs := tblRowPattern.FindAllStringIndex(tblXML, -1)
	if splitRowIdx >= len(rowLocs) || len(rowLocs) < 3 {
		return documentXML, false
	}
	headerAndGridPrefix := tblXML[:rowLocs[0][0]]
	headerRow := tblXML[rowLocs[0][0]:rowLocs[0][1]]
	firstPartRows := tblXML[rowLocs[0][0]:rowLocs[splitRowIdx-1][1]]
	secondPartRows := tblXML[rowLocs[splitRowIdx][0]:rowLocs[len(rowLocs)-1][1]]
	tableSuffix := tblXML[rowLocs[len(rowLocs)-1][1]:]

	if captionAlign == "" {
		captionAlign = "center"
	}
	if fontEastAsia == "" {
		fontEastAsia = "宋体"
	}
	if fontASCII == "" {
		fontASCII = "Times New Roman"
	}
	if fontSizeHalfPt == "" {
		fontSizeHalfPt = "21"
	}
	contCapPara := fmt.Sprintf(
		`<w:p><w:pPr><w:keepNext/><w:jc w:val="%s"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="%s"/><w:sz w:val="%s"/><w:szCs w:val="%s"/></w:rPr><w:t>%s</w:t></w:r></w:p>`,
		html.EscapeString(captionAlign),
		html.EscapeString(fontASCII),
		html.EscapeString(fontASCII),
		html.EscapeString(fontEastAsia),
		html.EscapeString(fontSizeHalfPt),
		html.EscapeString(fontSizeHalfPt),
		html.EscapeString(continuedCaption),
	)

	table1 := headerAndGridPrefix + firstPartRows + tableSuffix
	table2 := headerAndGridPrefix + headerRow + secondPartRows + tableSuffix
	combined := table1 + contCapPara + table2
	return documentXML[:loc[0]] + combined + documentXML[loc[1]:], true
}

func tablePropertiesBody(tableXML string) string {
	return elementInnerBody(tblPropertiesPattern.FindString(tableXML), "w:tblPr")
}

func elementInnerBody(raw, tag string) string {
	if raw == "" || strings.HasSuffix(raw, "/>") {
		return ""
	}
	openIdx := strings.Index(raw, ">")
	closeTag := "</" + tag + ">"
	closeIdx := strings.LastIndex(raw, closeTag)
	if openIdx < 0 || closeIdx <= openIdx {
		return ""
	}
	return raw[openIdx+1 : closeIdx]
}

func replaceFirstMatch(text string, pattern *regexp.Regexp, replacement string) string {
	loc := pattern.FindStringIndex(text)
	if loc == nil {
		return text
	}
	return text[:loc[0]] + replacement + text[loc[1]:]
}
