package templateapply

import (
	"context"
	"fmt"
	"html"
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
	tblElementPattern      = regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
	tblPropertiesPattern   = regexp.MustCompile(`(?s)<w:tblPr\b[^>]*>.*?</w:tblPr>|<w:tblPr\b[^>]*/>`)
	tblBordersBlockPattern = regexp.MustCompile(`(?s)<w:tblBorders\b[^>]*>.*?</w:tblBorders>|<w:tblBorders\b[^>]*/>`)
	tblWidthPattern        = regexp.MustCompile(`<w:tblW\b([^>]*)/>`)
	tblFloatPattern        = regexp.MustCompile(`(?s)<w:tblpPr\b[^>]*>.*?</w:tblpPr>|<w:tblpPr\b[^>]*/>|<w:tblOverlap\b[^>]*/>`)
	tblJCElementPattern    = regexp.MustCompile(`<w:jc\b[^>]*/>`)
	tblGridPattern         = regexp.MustCompile(`(?s)<w:tblGrid\b[^>]*>.*?</w:tblGrid>`)
	tblGridColPattern      = regexp.MustCompile(`<w:gridCol\b([^>]*)/>`)
	tblRowPattern          = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	tblRowPropsPattern     = regexp.MustCompile(`(?s)<w:trPr\b[^>]*>.*?</w:trPr>|<w:trPr\b[^>]*/>`)
	tblCellPattern         = regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	tblCellPropsPattern    = regexp.MustCompile(`(?s)<w:tcPr\b[^>]*>.*?</w:tcPr>|<w:tcPr\b[^>]*/>`)
	tblCellWidthPattern    = regexp.MustCompile(`<w:tcW\b([^>]*)/>`)
	tblCellBordersPattern  = regexp.MustCompile(`(?s)<w:tcBorders\b[^>]*>.*?</w:tcBorders>|<w:tcBorders\b[^>]*/>`)
	tblGridSpanPattern     = regexp.MustCompile(`<w:gridSpan\b[^>]*\bw:val="(\d+)"[^>]*/>`)
	tblParagraphPattern    = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	tblAttrWPattern        = regexp.MustCompile(`\bw:w="(\d+)"`)
	tblAttrTypePattern     = regexp.MustCompile(`\bw:type="([^"]+)"`)
	tblCaptionCheckPattern = regexp.MustCompile(`^\s*表\s*\d+(?:[-.．]\d+)?\b`)
	figCaptionCheckPattern = regexp.MustCompile(`(?i)^\s*(?:图\s*\d+(?:[-.．]\d+)?(?:\s|[^\d]|$)|(?:figure|fig\.?)\s*\d+(?:[-.．]\d+)?(?:\s|[:：.]|$))`)
	tblVMergeRestartPat    = regexp.MustCompile(`<w:vMerge\b[^>]*\bw:val="restart"`)
	tblVMergeContinuePat   = regexp.MustCompile(`<w:vMerge\s*/>|<w:vMerge\b[^>]*\bw:val="continue"`)
	tblShortNumericCellPat = regexp.MustCompile(`^[-+]?\d+(?:[.,]\d+)?%?$`)
	bodyChapterCNPattern   = regexp.MustCompile(`^第[一二三四五六七八九十百零\d]+章`)
	bodyChapterDecPattern  = regexp.MustCompile(`^[1-9]\d*(?:\.\d+)*\s+\S`)
	bodyChapterHanPattern  = regexp.MustCompile(`^[一二三四五六七八九十]+、\S`)
	bodyTOCStylePattern    = regexp.MustCompile(`(?i)<w:pStyle\b[^>]*\bw:val="TOC\d*"`)
)

// ApplyTableFormatting 按模板动态提取规范格式化文档中的表格与图表防断页关系：
// 1. 表格四分类：保护封面/公式布局表、保护 1x1 代码框表（保留边框/底纹/缩进）、保护用例表长文本左对齐、常规数据表刷三线表；
// 2. 三线表跨页拆分：表级 top/bottom + insideH=nil，仅表头行设 tcBorders(top+bottom)，数据行不写 bottom=nil 从而使跨页拆分处上一页底部自动封口底线、下一页自动重复表头与顶线；
// 3. 防断头绑定：表题段自动注入 keepNext 绑定紧邻表格，单图段自动注入 keepNext 绑定下方图题。
func ApplyTableFormatting(ctx context.Context, path string, profile *templateprofile.Profile) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, count := ApplyTableFormattingToDocumentXML(string(content), profile)
	if count == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return count, nil
}

// ApplyTableFormattingToDocumentXML 对 document.xml 中的所有业务表格及紧邻图表题注防断页执行格式化。
func ApplyTableFormattingToDocumentXML(documentXML string, profile *templateprofile.Profile) (string, int) {
	if profile == nil || strings.TrimSpace(documentXML) == "" {
		return documentXML, 0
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
	for _, loc := range tblLocs {
		start, end := loc[0], loc[1]
		out.WriteString(documentXML[cursor:start])
		tableXML := documentXML[start:end]
		inBody := firstBodyOffset >= 0 && start >= firstBodyOffset
		hasCaptionBefore := prevNonBlankTopParaIsTableCaption(documentXML[:start])
		protected := isProtectedFormulaOrApprovalTable(tableXML) || (!hasCaptionBefore && isProtectedCoverOrFormulaTableAt(tableXML, inBody))
		if protected {
			out.WriteString(tableXML)
		} else if isCodeBoxTable(tableXML) {
			// 1x1 代码框/算法框表：仅约束总宽不超出页面版心，100% 保护原有四周边框、底纹与代码缩进左对齐
			fitted := fitCodeBoxTableWidthOnly(tableXML, maxWidth)
			if fitted != tableXML {
				count++
			}
			out.WriteString(fitted)
		} else {
			next := normalizeSingleTableWithSpec(tableXML, maxWidth, threeLine, borderSpec, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
			if next != tableXML {
				count++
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
	return boundXML, count + anchorCount + boundCount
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
		return true
	}
	text := paragraphPlainText(tableXML)
	for _, strong := range []string{"指导教师评语", "评阅教师评语", "答辩委员会", "答辩情况", "课题论证", "开题报告"} {
		if strings.Contains(text, strong) || strings.Contains(tableXML, ">"+strong+"<") {
			return true
		}
	}
	return false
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
	lower := strings.ToLower(tableXML)
	for _, codeFont := range []string{"consolas", "courier", "menlo", "monaco", "fira code"} {
		if strings.Contains(lower, codeFont) {
			return true
		}
	}
	plain := paragraphPlainText(tableXML)
	return strings.Contains(plain, "{") && strings.Contains(plain, "}") || strings.Contains(plain, "function ") || strings.Contains(plain, "public class") || strings.Contains(plain, "def ")
}

func fitCodeBoxTableWidthOnly(tableXML string, maxWidth int) string {
	gridWidths := parseGridWidths(tableXML)
	sum := 0
	for _, w := range gridWidths {
		sum += w
	}
	if sum <= maxWidth && sum > 0 {
		return tableXML
	}
	next, _, _ := normalizeTablePropertiesAndGrid(tableXML, maxWidth)
	return next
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
	next := tableXML
	if threeLine {
		next = applyCrossPageSafeThreeLineTableBorders(next, borderSpec)
	}
	next, targetWidth, colWidths := normalizeTablePropertiesAndGrid(next, maxWidth)
	next = normalizeTableRowsAndCellsWithSpec(next, targetWidth, colWidths, threeLine, borderSpec, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
	return next
}

// applyCrossPageSafeThreeLineTableBorders 在表级设置 top/bottom 实线与 insideH/left/right/insideV 为 nil。
// 当该表在跨页处被 Word/LibreOffice 拆分时，上一页底部会自动闭合 bottom 实线，下一页顶部自动闭合 top 实线。
func applyCrossPageSafeThreeLineTableBorders(tableXML string, spec ooxmlpatch.TableBordersSpec) string {
	tblPr := tblPropertiesPattern.FindString(tableXML)
	if tblPr == "" {
		tblPr = `<w:tblPr/>`
	}
	body := tblBordersBlockPattern.ReplaceAllString(elementInnerBody(tblPr, "w:tblPr"), "")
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
	}
	if len(gridWidths) > 0 {
		gridWidths = scaleWidthsProportionally(gridWidths, targetWidth)
		gridWidths = enforceMinColumnWidths(gridWidths, targetWidth, 860)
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
	cellMargin := `<w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:start w:w="60" w:type="dxa"/><w:bottom w:w="0" w:type="dxa"/><w:end w:w="60" w:type="dxa"/></w:tblCellMar>`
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

	rowIdx := -1
	return tblRowPattern.ReplaceAllStringFunc(tableXML, func(rowXML string) string {
		rowIdx++
		isHeader := rowIdx < headerRows
		isFirstHeader := headerRows > 0 && rowIdx == 0
		isLastHeader := headerRows > 0 && rowIdx == headerRows-1
		repeating := isHeader
		cantSplit := !rowExceedsSafeCantSplitHeight(rowXML)
		nextRow := ensureRowProperties(rowXML, repeating, cantSplit)
		keepRowWithNext := keepSinglePage && rowIdx < len(rows)-1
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
			return normalizeSingleCellWithSpec(cellXML, cellWidth, threeLine, borderSpec, isHeader, headerRows, isFirstHeader, isLastHeader, isUseCase, keepRowWithNext, cellStyle, hasCellStyle, headerStyle, hasHeaderStyle)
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
			// 核心跨页设计：清除旧单元格边框覆盖，仅在表头行显式设置顶线与栏目细底线；
			// 数据行绝不写 <w:bottom w:val="nil"/>，从而使表级 <w:tblBorders><w:bottom/> 在跨页拆分页底自动画封底线！
			body = tblCellBordersPattern.ReplaceAllString(body, "")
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
			if keepRowWithNext {
				pStyle.keepNext = true
				pStyle.keepNextSet = true
			}
			// 保护用例表/长文本单元格左对齐，防止大段文字被强制居中毁版
			if preserveLeftForProse && pStyle.alignment == "center" {
				pStyle.alignment = "left"
			}
			updated := applyParagraphProperties(pXML, pStyle)
			updated = syncTableParagraphMarkRPr(updated, pStyle)
			updated = runPattern.ReplaceAllStringFunc(updated, func(run string) string {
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
				return applyRunProperties(run, rStyle)
			})
			return updated
		})
	}
	return next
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
	isStandaloneImagePara := func(elem, plainText string) bool {
		return strings.HasPrefix(elem, "<w:p") &&
			!strings.Contains(elem, "<w:sectPr") &&
			(strings.Contains(elem, "<w:drawing") || strings.Contains(elem, "<w:pict")) &&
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
			if nxtTxt != "" && !tblCaptionCheckPattern.MatchString(nxtTxt) && !strings.Contains(nxt, "w:beforeLines=") && !strings.Contains(nxt, `w:before="`) {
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
		// 情况 A：当前段为表题（表X.X ...），紧邻下一个块为表格 <w:tbl>
		if strings.HasPrefix(nxt, "<w:tbl") && tblCaptionCheckPattern.MatchString(curTxt) && len([]rune(curTxt)) <= 60 {
			var patched string
			if hasCapStyle {
				patched = applyParagraphStyle(cur, capStyle)
			} else if allowKeepNext {
				patched, _ = ensureParagraphKeepNextXML(cur)
			} else {
				patched = cur
			}
			if patched != cur {
				editsByIdx[i] = patched
			}
			continue
		}
		// 情况 B：当前段为单图段落（含 drawing/pict 且几乎无正文文字），向前扫描最多 12 个元素（可跨连续纯空段、
		// 兄弟子图与短子图标签）直至命中下方中/英文总图题时，将整条防断页链（图片及中间子图标签/空段）均注入 keepNext
		if isStandaloneImagePara(cur, curTxt) {
			blankStreak := 0
			for j := i + 1; j < len(locs) && j <= i+12; j++ {
				cand := documentXML[locs[j][0]:locs[j][1]]
				if strings.HasPrefix(cand, "<w:tbl") || strings.Contains(cand, "<w:sectPr") || !strings.HasPrefix(cand, "<w:p") {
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
					for k := i; k < j; k++ {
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
)

func isSubfigureLabelText(txt string) bool {
	trimmed := strings.TrimSpace(txt)
	if trimmed == "" || strings.ContainsAny(trimmed, "。！？；") || len([]rune(trimmed)) > 80 {
		return false
	}
	if subfigPrefixLabelPattern.MatchString(trimmed) {
		return true
	}
	return len([]rune(trimmed)) <= 16 && !chapterPrefixGuardPattern.MatchString(trimmed) && !figCaptionCheckPattern.MatchString(trimmed) && !tblCaptionCheckPattern.MatchString(trimmed)
}

func isPureBlankImageGapPara(elem string) bool {
	return strings.HasPrefix(elem, "<w:p") &&
		!strings.Contains(elem, "<w:sectPr") &&
		!strings.Contains(elem, "<w:drawing") &&
		!strings.Contains(elem, "<w:pict") &&
		strings.TrimSpace(paragraphPlainText(elem)) == ""
}

func ensureParagraphKeepNextXML(paraXML string) (string, bool) {
	pPrLoc := paragraphPropertiesPattern.FindStringIndex(paraXML)
	if pPrLoc != nil {
		pPr := paraXML[pPrLoc[0]:pPrLoc[1]]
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
