package verify

import (
	"context"
	"fmt"
	"html"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const ComplianceMatrixVersion = "compliance-matrix-v1"

const maxMatrixSampleViolations = 8

// DimensionScore 记录单个合规维度（M1~M8）的原子级检查统计。
type DimensionScore struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Passed           int      `json:"passed"`
	Total            int      `json:"total"`
	PassRate         float64  `json:"pass_rate"`
	Required         bool     `json:"required"`
	SampleViolations []string `json:"sample_violations,omitempty"`
}

// ComplianceMatrixReport 是五段闭环统一的生产级量化合规矩阵报告。
type ComplianceMatrixReport struct {
	Version           string           `json:"version"`
	OverallPassRate   float64          `json:"overall_pass_rate"`
	TotalPassed       int              `json:"total_passed"`
	TotalChecks       int              `json:"total_checks"`
	AllRequiredPassed bool             `json:"all_required_passed"`
	Dimensions        []DimensionScore `json:"dimensions"`
}

var (
	cmElemPat             = regexp.MustCompile(`(?s)<w:p\b[^>]*/>|<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	cmTextPat             = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
	cmInstrTextPat        = regexp.MustCompile(`(?s)<w:instrText\b[^>]*>(.*?)</w:instrText>`)
	cmSectPrPat           = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>|<w:sectPr\b[^>]*/>`)
	cmPgSzPat             = regexp.MustCompile(`<w:pgSz\b[^>]*/>`)
	cmPgMarPat            = regexp.MustCompile(`<w:pgMar\b[^>]*/>`)
	cmWAttrPat            = regexp.MustCompile(`\bw:w="(\d+)"`)
	cmHAttrPat            = regexp.MustCompile(`\bw:h="(\d+)"`)
	cmTopAttrPat          = regexp.MustCompile(`\bw:top="(\d+)"`)
	cmBottomAttrPat       = regexp.MustCompile(`\bw:bottom="(\d+)"`)
	cmLeftAttrPat         = regexp.MustCompile(`\bw:left="(\d+)"`)
	cmRightAttrPat        = regexp.MustCompile(`\bw:right="(\d+)"`)
	cmIndTagPat           = regexp.MustCompile(`<w:ind\b[^>]*/>`)
	cmColsNumPat          = regexp.MustCompile(`<w:cols\b[^>]*\bw:num="(\d+)"`)
	cmHeaderRefPat        = regexp.MustCompile(`<w:headerReference\b[^>]*/>`)
	cmFooterRefPat        = regexp.MustCompile(`<w:footerReference\b[^>]*/>`)
	cmRelTagPat           = regexp.MustCompile(`<Relationship\b[^>]*/>`)
	cmRIdAttrPat          = regexp.MustCompile(`\br:id="([^"]+)"`)
	cmTypeAttrPat         = regexp.MustCompile(`\bw:type="([^"]+)"`)
	cmIdAttrPat           = regexp.MustCompile(`\bId="([^"]+)"`)
	cmTargetAttrPat       = regexp.MustCompile(`\bTarget="([^"]+)"`)
	cmTblRowPat           = regexp.MustCompile(`(?s)<w:tr(?:\s[^>]*)?>.*?</w:tr>`)
	cmTblLeftBorderPat    = regexp.MustCompile(`<w:left\b[^>]*\bw:val="([^"]+)"`)
	cmTblRightBorderPat   = regexp.MustCompile(`<w:right\b[^>]*\bw:val="([^"]+)"`)
	cmFigCapPat           = regexp.MustCompile(`(?i)^\s*(?:(?:附)?图\s*\d+(?:[-.．]\d+)?(?:\s|[^\d]|$)|(?:figure|fig\.?)\s*\d+(?:[-.．]\d+)?(?:\s|[:：.]|$))`)
	cmTblCapPat           = regexp.MustCompile(`(?i)^\s*(?:(?:续\s*)?表\s*\d+(?:[-.．]\d+)?\b|(?:continued\s+)?table\s*\d+(?:[-.．]\d+)?\b)`)
	cmRefEntryPat         = regexp.MustCompile(`^\[\s*(\d+)\s*\]\s*\S`)
	cmCitationBracketPat  = regexp.MustCompile(`\[(\d+(?:\s*[-–—,，]\s*\d+)*)\]`)
	cmCitationInlineGuard = regexp.MustCompile(`(?i)(?:参考文献|文献|参见|参考|引自|见|如|第|图|表|公式|式|(?:范围|区间|取值|值域)为?|维度|向量|矩阵|数组|索引|下标|坐标|集合|列表|元素|参数|权重|阈值|属于|∈|=|:|：|references?|refs?\.?|fig\.?|table|eq\.?|\brange|\binterval|\bin)\s*$`)
	cmTabTagPat           = regexp.MustCompile(`<w:tab\b[^>]*/>`)
	cmHeaderBadPlacehold  = []string{"XXX", "××", "202X", "毕业论文（设计）题目", "毕业设计（论文）题目", "论文题目", "双击页眉", "修改此处", "（居中", "小四号）", "小五号）"}
	cmHeadingLineBadChars = regexp.MustCompile(`(?i)^[1-9]\d{0,2}(?:\.\d+)*\s+\S`)
	cmCenterJCPat         = regexp.MustCompile(`<w:jc\b[^>]*\bw:val="center"[^>]*/>`)
	cmZeroFirstLineIndPat = regexp.MustCompile(`<w:ind\b[^>]*\bw:firstLine="0"[^>]*/>`)
	cmShdFillPat          = regexp.MustCompile(`<w:shd\b[^>]*\bw:fill="([^"]+)"`)
)

func (d *DimensionScore) record(ok bool, violation string) {
	d.Total++
	if ok {
		d.Passed++
		return
	}
	if violation != "" && len(d.SampleViolations) < maxMatrixSampleViolations {
		d.SampleViolations = append(d.SampleViolations, violation)
	}
}

func (d *DimensionScore) finalize() {
	if d.Total == 0 {
		d.PassRate = 100.0
		return
	}
	d.PassRate = float64(d.Passed) * 100.0 / float64(d.Total)
}

func cmPlainText(xmlFrag string) string {
	var b strings.Builder
	for _, m := range cmTextPat.FindAllStringSubmatch(xmlFrag, -1) {
		if len(m) == 2 {
			b.WriteString(html.UnescapeString(m[1]))
		}
	}
	return strings.TrimSpace(b.String())
}

func cmBuildRelTargetMap(pkg *ooxmlpkg.DocxPackage) map[string]string {
	out := map[string]string{}
	raw, ok := pkg.Get("word/_rels/document.xml.rels")
	if !ok {
		return out
	}
	for _, tag := range cmRelTagPat.FindAllString(string(raw), -1) {
		idM := cmIdAttrPat.FindStringSubmatch(tag)
		tgtM := cmTargetAttrPat.FindStringSubmatch(tag)
		if len(idM) == 2 && len(tgtM) == 2 {
			out[idM[1]] = path.Clean(path.Join("word", strings.ReplaceAll(tgtM[1], `\`, "/")))
		}
	}
	return out
}

// EvaluateComplianceMatrix 对最终交付 .docx 执行统一的 M1~M8 量化合规矩阵检测。
// 该函数严格只读，绝不修改 docxPath 字节，可直接嵌入线上工作流与离线回归计分卡。
func EvaluateComplianceMatrix(
	ctx context.Context,
	docxPath string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
	renderAudit *renderverify.LayoutAuditReport,
) (*ComplianceMatrixReport, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return nil, err
	}
	docBytes, ok := pkg.Get(documentTarget)
	if !ok {
		return nil, fmt.Errorf("missing %s", documentTarget)
	}
	docXML := string(docBytes)
	elems := cmElemPat.FindAllString(docXML, -1)
	sects := cmSectPrPat.FindAllString(docXML, -1)
	relTargets := cmBuildRelTargetMap(pkg)

	roleByParaIdx := map[int]roleclassify.Assignment{}
	roleByParaID := map[string]string{}
	roleByCompactText := map[string]string{}
	for _, a := range assignments {
		if a.Index >= 0 {
			roleByParaIdx[a.Index] = a
		}
		if strings.HasPrefix(strings.ToUpper(a.NodeID), "P:") {
			roleByParaID[strings.ToUpper(a.NodeID)] = a.Role
		}
		if ct := strings.Join(strings.Fields(a.Text), ""); ct != "" && (a.Role == "heading_1" || a.Role == "heading_2" || a.Role == "heading_3" || a.Role == "toc_title" || a.Role == "references_title" || a.Role == "acknowledgements_title") {
			roleByCompactText[ct] = a.Role
		}
	}
	paraSeq := -1
	elemParaSeq := make([]int, len(elems))
	for i, raw := range elems {
		if strings.HasPrefix(raw, "<w:p") {
			paraSeq++
			elemParaSeq[i] = paraSeq
		} else {
			elemParaSeq[i] = -1
		}
	}
	elemRole := func(i int, raw string) string {
		if pid := ooxmlpkg.ParagraphParaID(raw); pid != "" {
			if r, found := roleByParaID["P:"+strings.ToUpper(pid)]; found {
				return r
			}
			// 若节点带 paraId 但未命中（如新建的目录/空白段），不再用位置索引猜配以免错位
			return ""
		}
		compact := strings.Join(strings.Fields(cmPlainText(raw)), "")
		if pi := elemParaSeq[i]; pi >= 0 {
			if a, ok := roleByParaIdx[pi]; ok {
				aCompact := strings.Join(strings.Fields(a.Text), "")
				if aCompact == "" || aCompact == compact {
					return a.Role
				}
			}
		}
		if compact != "" {
			if r, ok := roleByCompactText[compact]; ok {
				return r
			}
		}
		return ""
	}

	m1 := DimensionScore{ID: "M1_PageSection", Name: "页面与分节拓扑", Required: true}
	m2 := DimensionScore{ID: "M2_HeaderFooterPage", Name: "页眉页脚与页码", Required: true}
	m3 := DimensionScore{ID: "M3_RoleAtomStyles", Name: "角色原子样式", Required: false}
	m4 := DimensionScore{ID: "M4_Tables", Name: "表格结构与边框", Required: true}
	m5 := DimensionScore{ID: "M5_OutlineTOC", Name: "目录与大纲树", Required: true}
	m6 := DimensionScore{ID: "M6_MathFigure", Name: "公式图片与图题", Required: true}
	m7 := DimensionScore{ID: "M7_AcademicMicro", Name: "学术微规范", Required: false}
	m8 := DimensionScore{ID: "M8_VisualRender", Name: "渲染视觉版面", Required: renderAudit != nil}

	// ── M1: 页面尺寸、边距与分节合法性 ──
	m1.record(len(sects) > 0, "document.xml 缺少任何 w:sectPr")
	if profile != nil && len(sects) > 0 {
		lastSect := sects[len(sects)-1]
		if profile.PageSetup.PageWidthTwips != "" && profile.PageSetup.PageHeightTwips != "" {
			pgSz := cmPgSzPat.FindString(lastSect)
			wm := cmWAttrPat.FindStringSubmatch(pgSz)
			hm := cmHAttrPat.FindStringSubmatch(pgSz)
			// 允许尾节为横向页时宽/高对调
			matchDirect := len(wm) == 2 && len(hm) == 2 && wm[1] == profile.PageSetup.PageWidthTwips && hm[1] == profile.PageSetup.PageHeightTwips
			matchLandscape := len(wm) == 2 && len(hm) == 2 && wm[1] == profile.PageSetup.PageHeightTwips && hm[1] == profile.PageSetup.PageWidthTwips && strings.Contains(pgSz, `orient="landscape"`)
			m1.record(matchDirect || matchLandscape, fmt.Sprintf("末节纸张尺寸不匹配模板: got=%s want=%sx%s", pgSz, profile.PageSetup.PageWidthTwips, profile.PageSetup.PageHeightTwips))
		}
		if profile.PageSetup.MarginTopTwips != "" && profile.PageSetup.MarginBottomTwips != "" {
			pgMar := cmPgMarPat.FindString(lastSect)
			tm := cmTopAttrPat.FindStringSubmatch(pgMar)
			bm := cmBottomAttrPat.FindStringSubmatch(pgMar)
			okTop := len(tm) == 2 && tm[1] == profile.PageSetup.MarginTopTwips
			okBot := len(bm) == 2 && bm[1] == profile.PageSetup.MarginBottomTwips
			m1.record(okTop && okBot, fmt.Sprintf("末节上下页边距不匹配模板: got=%s want top=%s bottom=%s", pgMar, profile.PageSetup.MarginTopTwips, profile.PageSetup.MarginBottomTwips))
		}
		if profile.PageSetup.MarginLeftTwips != "" && profile.PageSetup.MarginRightTwips != "" {
			pgMar := cmPgMarPat.FindString(lastSect)
			lm := cmLeftAttrPat.FindStringSubmatch(pgMar)
			rm := cmRightAttrPat.FindStringSubmatch(pgMar)
			okL := len(lm) == 2 && lm[1] == profile.PageSetup.MarginLeftTwips
			okR := len(rm) == 2 && rm[1] == profile.PageSetup.MarginRightTwips
			m1.record(okL && okR, fmt.Sprintf("末节左右页边距不匹配模板: got=%s want left=%s right=%s", pgMar, profile.PageSetup.MarginLeftTwips, profile.PageSetup.MarginRightTwips))
		}
	}
	// 检查是否存在多栏节误吞并正文前部（仅统计非尾节中的双栏节比例；若单节即为双栏不误报）
	if len(sects) >= 3 && cmColsNumPat.MatchString(sects[0]) {
		m := cmColsNumPat.FindStringSubmatch(sects[0])
		if len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 1 {
				m1.record(false, fmt.Sprintf("前置首节出现异常多栏 w:num=%d", n))
			}
		}
	}

	// ── M2: 页眉页脚与页码 ──
	hasPageField := false
	hasSectionPagesField := false
	for _, part := range pkg.Names() {
		if strings.HasPrefix(part, "word/header") && strings.HasSuffix(part, ".xml") {
			raw, ok := pkg.Get(part)
			if !ok {
				continue
			}
			txt := cmPlainText(string(raw))
			if strings.TrimSpace(txt) == "" {
				continue
			}
			badTok := ""
			compactTxt := strings.Join(strings.Fields(txt), "")
			for _, tok := range cmHeaderBadPlacehold {
				if tok == "论文题目" {
					if compactTxt == "论文题目" || compactTxt == "毕业论文题目" || compactTxt == "毕业设计题目" {
						badTok = tok
						break
					}
					continue
				}
				if strings.Contains(txt, tok) {
					badTok = tok
					break
				}
			}
			m2.record(badTok == "", fmt.Sprintf("%s 残留占位符或格式说明 %q: %q", part, badTok, txt))
			if cmCenterJCPat.MatchString(string(raw)) {
				m2.record(cmZeroFirstLineIndPat.MatchString(string(raw)), fmt.Sprintf("%s 居中页眉缺少显式零缩进（可能受 Normal 首行缩进偏移）", part))
			}
		}
		if strings.HasPrefix(part, "word/footer") && strings.HasSuffix(part, ".xml") {
			raw, ok := pkg.Get(part)
			if !ok {
				continue
			}
			s := string(raw)
			if strings.Contains(s, "PAGE") {
				hasPageField = true
			}
			if strings.Contains(s, "SECTIONPAGES") {
				hasSectionPagesField = true
			}
			if cmCenterJCPat.MatchString(s) && (strings.Contains(s, "PAGE") || strings.TrimSpace(cmPlainText(s)) != "") {
				m2.record(cmZeroFirstLineIndPat.MatchString(s), fmt.Sprintf("%s 居中页脚缺少显式零缩进（可能受 Normal 首行缩进偏移）", part))
			}
		}
	}
	if profile != nil && profile.RulePack.HeaderPolicy == "odd_even" && len(sects) > 0 {
		lastSect := sects[len(sects)-1]
		hasDefaultHdr, hasEvenHdr := false, false
		for _, tag := range cmHeaderRefPat.FindAllString(lastSect, -1) {
			tm := cmTypeAttrPat.FindStringSubmatch(tag)
			idM := cmRIdAttrPat.FindStringSubmatch(tag)
			if len(idM) != 2 {
				continue
			}
			partName := relTargets[idM[1]]
			raw, ok := pkg.Get(partName)
			if !ok || strings.TrimSpace(cmPlainText(string(raw))) == "" {
				continue
			}
			if len(tm) == 2 && tm[1] == "even" {
				hasEvenHdr = true
			} else if len(tm) == 1 || tm[1] == "default" {
				hasDefaultHdr = true
			}
		}
		m2.record(hasDefaultHdr && hasEvenHdr, fmt.Sprintf("odd_even 模式末节奇偶页眉不完整: default=%v even=%v", hasDefaultHdr, hasEvenHdr))
	}
	if profile != nil && (profile.RulePack.BodyPageWrapper == "chinese_total" || profile.RulePack.PageNumbering == "chinese_page_total") {
		m2.record(hasPageField && hasSectionPagesField, fmt.Sprintf("chinese_total 页脚缺少动态域: PAGE=%v SECTIONPAGES=%v", hasPageField, hasSectionPagesField))
	} else if profile != nil && (profile.Footer.HasPageField || profile.RulePack.PageNumbering != "") {
		m2.record(hasPageField, "缺少 PAGE 页码域")
	}

	// ── M3: 角色原子样式与无竞争缩进 ──
	if profile != nil && len(assignments) > 0 {
		roleIssues, err := templateapply.ValidateRoleFormatPlan(ctx, docxPath, profile, assignments)
		if err != nil {
			m3.record(false, fmt.Sprintf("ValidateRoleFormatPlan 执行失败: %v", err))
		} else {
			plan := templateapply.BuildRoleFormatPlan(profile, assignments)
			appliedCount := 0
			for _, item := range plan {
				if item.Apply {
					appliedCount++
				}
			}
			if appliedCount > 0 {
				issueCount := len(roleIssues)
				passedCount := appliedCount - issueCount
				if passedCount < 0 {
					passedCount = 0
				}
				m3.Passed += passedCount
				m3.Total += appliedCount
				for _, iss := range roleIssues {
					if len(m3.SampleViolations) < maxMatrixSampleViolations {
						m3.SampleViolations = append(m3.SampleViolations, fmt.Sprintf("%s(%s:want=%s,got=%s)", iss.Role, iss.Property, iss.Expected, iss.Actual))
					}
				}
			}
		}
	}
	// 无竞争缩进检查（w:left 与 w:start、w:right 与 w:end 不应并存）
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		if ind := cmIndTagPat.FindString(el); ind != "" {
			conflictLeft := strings.Contains(ind, `w:left=`) && strings.Contains(ind, `w:start=`)
			conflictRight := strings.Contains(ind, `w:right=`) && strings.Contains(ind, `w:end=`)
			if conflictLeft || conflictRight {
				m3.record(false, fmt.Sprintf("elem[%d] 存在竞争缩进属性: %s", i, ind))
			} else {
				m3.record(true, "")
			}
		}
	}

	// ── M4: 表格规范（三线表无竖线、tblHeader、cantSplit） ──
	wantThreeLine := profile != nil && strings.Contains(strings.ToLower(profile.RulePack.TableStyle), "three")
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:tbl") {
			continue
		}
		rows := cmTblRowPat.FindAllString(el, -1)
		if len(rows) < 2 {
			continue // 跳过单行代码容器/排版框
		}
		// 跳过封面信息表单（含题目/课题名称/学号/指导教师）与代码容器框
		tblTxt := cmPlainText(el)
		if i < 15 && (strings.Contains(tblTxt, "题目") || strings.Contains(tblTxt, "课题名称") || strings.Contains(tblTxt, "学号") || strings.Contains(tblTxt, "指导教师")) {
			continue
		}
		if strings.Contains(tblTxt, "学号") || strings.Contains(tblTxt, "指导教师") || (strings.Contains(tblTxt, "学院") && strings.Contains(tblTxt, "专业")) {
			continue
		}
		if strings.Contains(tblTxt, "<input") || strings.Contains(tblTxt, "<div") || strings.Contains(tblTxt, "<table") || strings.Contains(tblTxt, "public function") {
			continue
		}
		m4.record(strings.Contains(rows[0], "<w:tblHeader"), fmt.Sprintf("table[%d] 首行缺少 w:tblHeader", i))
		hasCantSplit := true
		for _, r := range rows {
			if !strings.Contains(r, "<w:cantSplit") {
				hasCantSplit = false
				break
			}
		}
		m4.record(hasCantSplit, fmt.Sprintf("table[%d] 存在行缺少 w:cantSplit", i))
		if wantThreeLine {
			hasSideLine := false
			for _, m := range cmTblLeftBorderPat.FindAllStringSubmatch(el, -1) {
				if len(m) == 2 && m[1] != "none" && m[1] != "nil" {
					hasSideLine = true
					break
				}
			}
			for _, m := range cmTblRightBorderPat.FindAllStringSubmatch(el, -1) {
				if len(m) == 2 && m[1] != "none" && m[1] != "nil" {
					hasSideLine = true
					break
				}
			}
			m4.record(!hasSideLine, fmt.Sprintf("table[%d] 三线表仍残留竖向边框线", i))
			hasDirtyShd := false
			for _, sm := range cmShdFillPat.FindAllStringSubmatch(el, -1) {
				if len(sm) == 2 {
					fill := strings.ToUpper(strings.TrimSpace(sm[1]))
					if fill != "" && fill != "AUTO" && fill != "FFFFFF" && fill != "CLEAR" {
						hasDirtyShd = true
						break
					}
				}
			}
			m4.record(!hasDirtyShd, fmt.Sprintf("table[%d] 三线表仍残留非白底纹", i))
		}
	}

	// ── M5: 目录与大纲树 ──
	hasTOCTitle := false
	hasNativeTOC := false
	hasDirtyTOC := false
	for _, m := range cmInstrTextPat.FindAllStringSubmatch(docXML, -1) {
		if len(m) == 2 && strings.Contains(strings.ToUpper(m[1]), "TOC") {
			hasNativeTOC = true
			break
		}
	}
	if hasNativeTOC && strings.Contains(docXML, `w:dirty="true"`) {
		hasDirtyTOC = true
	}
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		role := elemRole(i, el)
		txt := cmPlainText(el)
		compact := strings.Join(strings.Fields(txt), "")
		if role == "toc_title" || compact == "目录" || compact == "目次" {
			hasTOCTitle = true
		}
		if strings.TrimSpace(txt) == "" {
			continue
		}
		switch role {
		case "heading_1":
			m5.record(strings.Contains(el, `<w:outlineLvl w:val="0"`), fmt.Sprintf("heading_1[%d] 缺少 outlineLvl=0: %q", i, txt))
		case "heading_2":
			m5.record(strings.Contains(el, `<w:outlineLvl w:val="1"`), fmt.Sprintf("heading_2[%d] 缺少 outlineLvl=1: %q", i, txt))
		case "heading_3":
			m5.record(strings.Contains(el, `<w:outlineLvl w:val="2"`), fmt.Sprintf("heading_3[%d] 缺少 outlineLvl=2: %q", i, txt))
		}
	}
	if hasTOCTitle {
		m5.record(hasNativeTOC, "文档含目录标题但缺少原生 TOC 域")
		if hasNativeTOC {
			m5.record(hasDirtyTOC, "原生 TOC 域未标记 w:dirty=\"true\"")
		}
	}

	// ── M6: 公式、独立图片与图表题 keepNext ──
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		txt := cmPlainText(el)
		if strings.Contains(el, "<m:oMathPara") && strings.Contains(el, "<w:tab") {
			tabs := len(cmTabTagPat.FindAllStringIndex(el, -1))
			m6.record(tabs >= 1, fmt.Sprintf("display formula[%d] 缺少制表位对齐", i))
		}
		if i+1 < len(elems) && strings.HasPrefix(elems[i+1], "<w:tbl") && cmTblCapPat.MatchString(txt) && len([]rune(txt)) <= 120 {
			m6.record(strings.Contains(el, "<w:keepNext"), fmt.Sprintf("表题[%d] 缺少 w:keepNext: %q", i, txt))
		}
		if (strings.Contains(el, "<w:drawing") || strings.Contains(el, "<w:pict")) && len([]rune(strings.Join(strings.Fields(txt), ""))) <= 2 {
			if i+1 < len(elems) && strings.HasPrefix(elems[i+1], "<w:p") {
				nxtTxt := cmPlainText(elems[i+1])
				if cmFigCapPat.MatchString(nxtTxt) && len([]rune(nxtTxt)) <= 120 {
					m6.record(strings.Contains(el, "<w:keepNext"), fmt.Sprintf("图[%d] 与紧邻图题之间缺少 w:keepNext: %q", i, nxtTxt))
				}
			}
		}
	}

	// ── M7: 学术微规范（引用上标与参考文献编号连续性） ──
	var refNums []int
	inRefs := false
	for i, el := range elems {
		if !strings.HasPrefix(el, "<w:p") {
			continue
		}
		txt := cmPlainText(el)
		compact := strings.Join(strings.Fields(txt), "")
		role := elemRole(i, el)
		if role == "references_title" || compact == "参考文献" || strings.EqualFold(compact, "references") {
			inRefs = true
			continue
		}
		if role == "acknowledgements_title" || compact == "致谢" || strings.HasPrefix(compact, "附录") {
			inRefs = false
		}
		if inRefs {
			if m := cmRefEntryPat.FindStringSubmatch(txt); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
					refNums = append(refNums, n)
				}
			}
			continue
		}
		if profile != nil && profile.RulePack.CitationStyle == "superscript_bracket" && role == "body" {
			if !cmHeadingLineBadChars.MatchString(txt) {
				matches := cmCitationBracketPat.FindAllStringIndex(txt, -1)
				for _, m := range matches {
					before := strings.TrimSpace(txt[:m[0]])
					if cmCitationInlineGuard.MatchString(before) {
						continue
					}
					m7.record(strings.Contains(el, `w:val="superscript"`), fmt.Sprintf("body[%d] 引用标注未设为上标: %.40s", i, txt))
					break
				}
			}
		}
	}
	if len(refNums) >= 2 {
		continuous := true
		for i := 1; i < len(refNums); i++ {
			if refNums[i] != refNums[i-1]+1 {
				continuous = false
				break
			}
		}
		m7.record(continuous, fmt.Sprintf("参考文献编号不连续: count=%d", len(refNums)))
	}

	// ── M8: 渲染视觉版面（若提供 LibreOffice + PyMuPDF 审计结果） ──
	if renderAudit != nil {
		defectKinds := map[string][]renderverify.LayoutDefect{}
		for _, d := range renderAudit.Defects {
			defectKinds[d.Kind] = append(defectKinds[d.Kind], d)
		}
		renderChecks := []struct {
			kind  string
			label string
		}{
			{"rendered_blank_page", "无纯空白页"},
			{"rendered_isolated_heading_page", "无孤立标题页"},
			{"rendered_bottom_orphan_heading", "无页底孤立标题"},
			{"rendered_field_error", "无域引用报错"},
			{"rendered_toc_footer_leak", "目录页脚无泄漏页码"},
			{"rendered_cover_footer_leak", "封面页脚无泄漏页码"},
			{"rendered_cover_overflow", "无封面溢出残尾页"},
			{"rendered_header_visual_defect", "页眉视觉正常无偏移"},
			{"rendered_footer_off_center", "页脚居中无裁切"},
			{"rendered_toc_page_mismatch", "目录与正文页码一致"},
			{"rendered_toc_alignment_drift", "目录右端页码对齐"},
			{"rendered_figure_split_or_overflow", "无长图越界或跨页拆断"},
			{"rendered_caption_orphan", "无图表题跨页分离"},
			{"rendered_page_number_discontinuity", "正文页码连续"},
		}
		for _, rc := range renderChecks {
			ds := defectKinds[rc.kind]
			msg := ""
			if len(ds) > 0 {
				msg = fmt.Sprintf("%s: %s", rc.label, ds[0].Message)
			}
			m8.record(len(ds) == 0, msg)
		}
	}

	dims := []DimensionScore{m1, m2, m3, m4, m5, m6, m7}
	if renderAudit != nil {
		dims = append(dims, m8)
	}
	totalPassed, totalChecks := 0, 0
	allReq := true
	for i := range dims {
		dims[i].finalize()
		totalPassed += dims[i].Passed
		totalChecks += dims[i].Total
		if dims[i].Required && dims[i].Passed < dims[i].Total {
			allReq = false
		}
	}
	overall := 100.0
	if totalChecks > 0 {
		overall = float64(totalPassed) * 100.0 / float64(totalChecks)
	}
	return &ComplianceMatrixReport{
		Version:           ComplianceMatrixVersion,
		OverallPassRate:   overall,
		TotalPassed:       totalPassed,
		TotalChecks:       totalChecks,
		AllRequiredPassed: allReq,
		Dimensions:        dims,
	}, nil
}

// FooterReferenceExists 用于检查指定 footer part 是否仍被 document.xml 分节引用。
func FooterReferenceExists(docXML string, relID string) bool {
	if strings.TrimSpace(relID) == "" {
		return false
	}
	for _, tag := range cmFooterRefPat.FindAllString(docXML, -1) {
		if idM := cmRIdAttrPat.FindStringSubmatch(tag); len(idM) == 2 && idM[1] == relID {
			return true
		}
	}
	return false
}
