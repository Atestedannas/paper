package templateprofile

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

const exemplarMajorityPercentThreshold = 70

var (
	clusterTableBlockPattern   = regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
	clusterTblBordersPattern   = regexp.MustCompile(`(?s)<w:tblBorders\b[^>]*>.*?</w:tblBorders>`)
	clusterRowPattern          = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	clusterTcBordersPattern    = regexp.MustCompile(`(?s)<w:tcBorders\b[^>]*>.*?</w:tcBorders>`)
	clusterBorderSzPattern     = regexp.MustCompile(`\bw:sz="(\d+)"`)
	clusterBorderValPattern    = regexp.MustCompile(`\bw:val="([^"]+)"`)
	clusterCaptionSepDotPat    = regexp.MustCompile(`[图表]\s*\d+[.．]\d+`)
	clusterCaptionSepHyphenPat = regexp.MustCompile(`[图表]\s*\d+[-—–]\d+`)
	clusterSpacedTwoCharTitle  = regexp.MustCompile(`^(?:摘\s+要|目\s+录|目\s+次|致\s+谢|谢\s+辞)$`)
)

// DetectStudentPreferredSample 根据学生原稿的一级标题特征自动判断应匹配范例中的理工(science)还是文科(arts)区间。
func DetectStudentPreferredSample(headingTexts []string) string {
	sciVotes, artsVotes := 0, 0
	for _, raw := range headingTexts {
		t := strings.TrimSpace(raw)
		switch {
		case exemplarArtsH1Pattern.MatchString(t) || exemplarArtsH2Pattern.MatchString(t):
			artsVotes++
		case exemplarSciH1Pattern.MatchString(t) || exemplarSciH2Pattern.MatchString(t):
			sciVotes++
		}
	}
	if artsVotes > sciVotes && artsVotes > 0 {
		return SampleArts
	}
	return SampleScience
}

// ApplyExemplarClusterAndPrecedence 在不改变底层 Extract 原始快照契约的前提下，对用户上传的 .docx 范例/模板执行：
// 1. 按目标学科区间（理工/文科/单一范本/学长纯成稿）隔离采集全篇同类角色段落样本与表格实例；
// 2. 提取动态规则参数（三线表真实线宽、跨页续表要求、双字居中标题空格、一级标题前缀模式、图表题注分隔符）；
// 3. 按四级确定性优先级「用户已确认覆盖 > 批注框/明文条款 > 同类段落多数投票(>=70%) > 样式表继承」自动裁决未决或冲突属性。
func ApplyExemplarClusterAndPrecedence(profile *Profile, templatePath string, preferredSample string) {
	if profile == nil || strings.TrimSpace(templatePath) == "" {
		return
	}
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return
	}
	parts, err := extractTemplateParts(pkg)
	if err != nil || strings.TrimSpace(parts.Document.XML) == "" {
		return
	}

	themeFonts := extractThemeFontResolverFromXML(parts.Theme.XML, parts.Styles.XML)
	docXML := materializeThemeFonts(parts.Document.XML, themeFonts)
	stylesXML := materializeThemeFonts(parts.Styles.XML, themeFonts)
	styleSet := emptyStyleDefinitionSet()
	if stylesXML != "" {
		styleSet = parseStyleDefinitions(stylesXML)
	}
	numbering := parseNumberingPartWithTheme(parts.Numbering, themeFonts)

	targetSample := strings.TrimSpace(preferredSample)
	if targetSample == "" && profile.Scope != nil {
		targetSample = profile.Scope.SelectedSample
	}
	if targetSample == SampleArts && profile.Scope != nil && profile.Scope.ArtsSampleRange[1] > profile.Scope.ArtsSampleRange[0] {
		profile.Scope.SelectedSample = SampleArts
	}

	// 1. 提取浮动批注框绑定
	calloutBindings := ExtractCalloutRoleBindings(docXML, profile.Scope, targetSample)

	// 2. 扫描选定范本区间的所有真实段落样本（含无样式 Direct Formatting 实例）
	rawParas := collectOuterParagraphRawXMLs(docXML)
	startIdx, endIdx := resolveSampleParagraphBounds(len(rawParas), profile.Scope, targetSample)

	roleSamples := map[string][]StyleRule{}
	var inTOC, inRefs, inThanks, inAbsCN, inAbsEN bool
	twoCharSpacedVotes, twoCharCompactVotes := 0, 0
	dotCaptionVotes, hyphenCaptionVotes := 0, 0
	h1PatternVotes := map[string]int{}

	for i := startIdx; i < endIdx && i < len(rawParas); i++ {
		host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		trimmed := strings.TrimSpace(host)
		if trimmed == "" || trimmed == "……" || trimmed == "..." {
			continue
		}
		if IsInstructionCalloutText(trimmed) && len([]rune(trimmed)) < 32 && !exemplarTableCaptionLinePattern.MatchString(trimmed) && !exemplarFigureCaptionLinePattern.MatchString(trimmed) {
			// 跳过纯格式提示伪段落（如“（宋体小四）”）
			if strings.HasPrefix(trimmed, "（") || strings.HasPrefix(trimmed, "(") {
				continue
			}
		}

		cleanParaXML, _ := StripInstructionCalloutsFromXML(rawParas[i].raw)
		compact := strings.Join(strings.Fields(trimmed), "")
		lower := strings.ToLower(compact)

		if !rawParas[i].inTable {
			switch {
			case compact == "摘要" || compact == "中文摘要":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = true, false, false, false, false
			case lower == "abstract":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, true, false, false, false
			case compact == "目录" || compact == "目次":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, true, false, false
			case compact == "参考文献":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, false, true, false
			case compact == "致谢" || compact == "谢辞":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, false, false, true
			case inferExemplarHeadingLevel(trimmed) == 1 && !strings.Contains(trimmed, "……"):
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, false, false, false
			}

			// 观测双字居中标题是否间隔两字符
			if compact == "摘要" || compact == "目录" || compact == "目次" || compact == "致谢" || compact == "谢辞" {
				if clusterSpacedTwoCharTitle.MatchString(trimmed) {
					twoCharSpacedVotes++
				} else {
					twoCharCompactVotes++
				}
			}
		}

		role := inferExemplarHostRole(trimmed, rawParas[i].inTable, inTOC, inRefs, inThanks, inAbsCN, inAbsEN)
		if !rawParas[i].inTable && (strings.HasPrefix(compact, "关键词") || strings.HasPrefix(lower, "keywords")) {
			inAbsCN, inAbsEN = false, false
		}
		if role == "" {
			continue
		}

		// 统计标题与题注编号模式
		if role == "heading_1" {
			if pat := classifyHeading1LiteralPattern(trimmed); pat != "" {
				h1PatternVotes[pat]++
			}
		}
		if role == "table_caption" || role == "figure_caption" {
			if clusterCaptionSepDotPat.MatchString(trimmed) {
				dotCaptionVotes++
			} else if clusterCaptionSepHyphenPat.MatchString(trimmed) {
				hyphenCaptionVotes++
			}
		}

		formattedInput := formattingInputForRole(role, cleanParaXML)
		resolved := resolveEffectiveFormatting(StyleRule{Label: role}, formattedInput, styleSet, numbering)
		resolved.Bold, resolved.BoldSet, resolved.BoldEvidence = resolveParagraphBold(formattedInput, styleSet)
		resolved.Italic, resolved.ItalicSet, resolved.ItalicEvidence = resolveParagraphEmphasis(formattedInput, styleSet, true)
		recoverDominantRunProperties(&resolved)
		roleSamples[role] = append(roleSamples[role], resolved)
	}

	// 3. 动态提取范例表格边框（三线表线宽）与全文明文补充特征
	extractExemplarTableAndNumberingRules(profile, docXML, calloutBindings, twoCharSpacedVotes, twoCharCompactVotes, dotCaptionVotes, hyphenCaptionVotes, h1PatternVotes)

	// 4. 应用浮动批注框的高优显式规则（优先级 2，仅次于 user_reviewed_requirement）
	if profile.Styles == nil {
		profile.Styles = map[string]StyleRule{}
	}
	applyCalloutBindingsToStyles(profile, calloutBindings)

	// 5. 应用同类实例多数投票（>=70%，优先级 3）填补缺失项并消解样本手误冲突
	roles := collectAllClusterRoles(profile.Styles, roleSamples)
	for _, role := range roles {
		samples := roleSamples[role]
		if len(samples) == 0 && role == "body_start" {
			samples = roleSamples["heading_1"]
		} else if len(samples) == 0 && role == "heading_1" {
			samples = roleSamples["body_start"]
		}
		if len(samples) == 0 {
			continue
		}
		current := profile.Styles[role]
		if current.Label == "" {
			current.Label = role
		}
		mergeMajorityConsensusIntoRole(&current, samples)
		profile.Styles[role] = current
	}

	// 同步 heading_1 与 body_start、abstract_cn 与 abstract_title，确保首章与标题角色规则一致
	syncHeading1AndBodyStart(profile.Styles)
}

func classifyHeading1LiteralPattern(trimmed string) string {
	switch {
	case regexp.MustCompile(`^第\s*\d+\s*章`).MatchString(trimmed):
		return "chapter_arabic"
	case regexp.MustCompile(`^第\s*[一二三四五六七八九十]+\s*章`).MatchString(trimmed):
		return "chapter_chinese"
	case regexp.MustCompile(`^\d+\s+\S`).MatchString(trimmed):
		return "decimal_space"
	case regexp.MustCompile(`^[一二三四五六七八九十]+、`).MatchString(trimmed):
		return "chinese_dunhao"
	case regexp.MustCompile(`^[一二三四五六七八九十]+\s+\S`).MatchString(trimmed):
		return "chinese_space"
	default:
		return ""
	}
}

// recoverDominantRunProperties 当单个范例段落因个别标点或局部符号导致字体/字号标为 mixed 时，
// 按段落内适用字符长度统计 >=70% 的主导 Run 属性，避免有效正文/标题样本作废。
func recoverDominantRunProperties(rule *StyleRule) {
	if rule == nil || len(rule.RunStyles) < 2 {
		return
	}
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	v := reflect.ValueOf(rule).Elem()
	for _, fieldName := range []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontSizeHalfPt"} {
		ev := rule.PropertyEvidence[fieldName]
		if ev.State != "mixed" && v.FieldByName(fieldName).String() != "" {
			continue
		}
		weights := map[string]int{}
		totalWeight := 0
		for _, run := range rule.RunStyles {
			val := reflect.ValueOf(run.Style).FieldByName(fieldName).String()
			if val == "" {
				continue
			}
			w := countApplicableRunesForSlot(fieldName, run.Text)
			if w == 0 {
				continue
			}
			weights[val] += w
			totalWeight += w
		}
		if totalWeight == 0 {
			continue
		}
		bestVal, bestWeight := "", 0
		for val, w := range weights {
			if w > bestWeight || (w == bestWeight && val < bestVal) {
				bestVal, bestWeight = val, w
			}
		}
		if bestVal != "" && bestWeight*100 >= totalWeight*exemplarMajorityPercentThreshold {
			v.FieldByName(fieldName).SetString(bestVal)
			rule.PropertyEvidence[fieldName] = PropertyEvidence{
				Value:  bestVal,
				State:  "resolved",
				Source: "dominant_run_chars",
			}
		}
	}

	// 同理恢复段落主导加粗态（跳过局部短强调词干扰）
	if strings.Contains(rule.BoldEvidence, "conflict") || !rule.BoldSet {
		boldW, nonBoldW := 0, 0
		for _, run := range rule.RunStyles {
			if !run.Style.BoldSet {
				continue
			}
			n := len([]rune(strings.TrimSpace(run.Text)))
			if run.Style.Bold {
				boldW += n
			} else {
				nonBoldW += n
			}
		}
		total := boldW + nonBoldW
		if total > 0 {
			if boldW*100 >= total*80 {
				rule.Bold, rule.BoldSet, rule.BoldEvidence = true, true, "dominant_run_bold"
			} else if nonBoldW*100 >= total*80 {
				rule.Bold, rule.BoldSet, rule.BoldEvidence = false, true, "dominant_run_nonbold"
			}
		}
	}
}

func countApplicableRunesForSlot(fieldName, text string) int {
	count := 0
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			continue
		}
		switch fieldName {
		case "FontEastAsia":
			if r > 127 {
				count++
			}
		case "FontASCII", "FontHAnsi":
			if r <= 127 {
				count++
			}
		default:
			count++
		}
	}
	return count
}

func extractExemplarTableAndNumberingRules(
	profile *Profile,
	docXML string,
	callouts []CalloutRoleBinding,
	twoCharSpacedVotes, twoCharCompactVotes int,
	dotCaptionVotes, hyphenCaptionVotes int,
	h1PatternVotes map[string]int,
) {
	// 1. 双字居中标题空格规则
	for _, b := range callouts {
		if b.Parsed.TwoCharCenterTitleSpace {
			profile.RulePack.TwoCharTitleSpaced = true
		}
		if b.Parsed.TableCaptionPosition != "" && profile.RulePack.TableCaptionPosition == "" {
			profile.RulePack.TableCaptionPosition = b.Parsed.TableCaptionPosition
		}
		if b.Parsed.FigureCaptionPosition != "" && profile.RulePack.FigureCaptionPosition == "" {
			profile.RulePack.FigureCaptionPosition = b.Parsed.FigureCaptionPosition
		}
	}
	if !profile.RulePack.TwoCharTitleSpaced && twoCharSpacedVotes > twoCharCompactVotes && twoCharSpacedVotes >= 2 {
		profile.RulePack.TwoCharTitleSpaced = true
	}

	// 2. 图表题注分隔符（严格从模板明文示例或范本实例投票得出）
	plainDoc, _ := StripInstructionCalloutsFromXML(docXML)
	if profile.RulePack.CaptionSeparator == "" {
		allDot := len(clusterCaptionSepDotPat.FindAllString(plainDoc, -1)) + dotCaptionVotes*2
		allHyphen := len(clusterCaptionSepHyphenPat.FindAllString(plainDoc, -1)) + hyphenCaptionVotes*2
		if allDot > allHyphen && allDot > 0 {
			profile.RulePack.CaptionSeparator = "."
		} else if allHyphen > allDot && allHyphen > 0 {
			profile.RulePack.CaptionSeparator = "-"
		}
	}

	// 3. 一级标题前缀样式投票
	if profile.RulePack.Heading1StylePattern == "" && len(h1PatternVotes) > 0 {
		bestPat, bestCnt := "", 0
		for pat, cnt := range h1PatternVotes {
			if cnt > bestCnt || (cnt == bestCnt && pat < bestPat) {
				bestPat, bestCnt = pat, cnt
			}
		}
		profile.RulePack.Heading1StylePattern = bestPat
	}

	// 4. 跨页续表要求识别（从模板明文或示例检测是否规定“续表”）
	if strings.Contains(docXML, "续表") {
		profile.RulePack.TableContinuedCaption = true
		if strings.Contains(docXML, "（续）") || strings.Contains(docXML, "(续)") {
			profile.RulePack.TableContinuedCaptionStyle = "suffix_paren"
		} else {
			profile.RulePack.TableContinuedCaptionStyle = "prefix_xubiao"
		}
	}

	// 5. 从范例真实表格实例提取三线表及顶/表头/底边框磅值
	tables := clusterTableBlockPattern.FindAllString(plainDoc, -1)
	var topSizes, headerSizes, bottomSizes []int
	threeLineCount := 0
	for _, tbl := range tables {
		if strings.Contains(tbl, "<m:oMath") {
			continue
		}
		txt := extractText(tbl)
		if strings.Contains(txt, "指导教师") || (strings.Contains(txt, "学号") && strings.Contains(txt, "姓名")) {
			continue
		}
		topSz, hdrSz, botSz, isThreeLine := inspectExemplarTableBorders(tbl)
		if isThreeLine {
			threeLineCount++
			if topSz > 0 {
				topSizes = append(topSizes, topSz)
			}
			if hdrSz > 0 {
				headerSizes = append(headerSizes, hdrSz)
			}
			if botSz > 0 {
				bottomSizes = append(bottomSizes, botSz)
			}
		}
	}
	if threeLineCount > 0 {
		if profile.RulePack.TableStyle == "" {
			profile.RulePack.TableStyle = "three-line"
		}
		if v := modePositiveInt(topSizes); v > 0 {
			profile.RulePack.TableTopBorderEighthPt = v
		}
		if v := modePositiveInt(headerSizes); v > 0 {
			profile.RulePack.TableHeaderBorderEighthPt = v
		}
		if v := modePositiveInt(bottomSizes); v > 0 {
			profile.RulePack.TableBottomBorderEighthPt = v
		}
	} else if strings.Contains(docXML, "三线表") && profile.RulePack.TableStyle == "" {
		profile.RulePack.TableStyle = "three-line"
	}
}

func inspectExemplarTableBorders(tableXML string) (topSz, headerSz, bottomSz int, isThreeLine bool) {
	tblBorders := clusterTblBordersPattern.FindString(tableXML)
	leftVisible := hasVisibleBorderTag(tblBorders, "left")
	rightVisible := hasVisibleBorderTag(tblBorders, "right")
	insideVVisible := hasVisibleBorderTag(tblBorders, "insideV")
	if leftVisible || rightVisible || insideVVisible {
		return 0, 0, 0, false
	}
	topSz = extractTagBorderSize(tblBorders, "top")
	bottomSz = extractTagBorderSize(tblBorders, "bottom")
	insideHSz := extractTagBorderSize(tblBorders, "insideH")

	rows := clusterRowPattern.FindAllString(tableXML, -1)
	if len(rows) > 0 {
		firstRowTcBorders := clusterTcBordersPattern.FindAllString(rows[0], -1)
		for _, tcB := range firstRowTcBorders {
			if topSz == 0 {
				topSz = extractTagBorderSize(tcB, "top")
			}
			if s := extractTagBorderSize(tcB, "bottom"); s > 0 {
				headerSz = s
				break
			}
		}
		lastRowTcBorders := clusterTcBordersPattern.FindAllString(rows[len(rows)-1], -1)
		for _, tcB := range lastRowTcBorders {
			if bottomSz == 0 {
				bottomSz = extractTagBorderSize(tcB, "bottom")
			}
		}
	}
	if headerSz == 0 && insideHSz > 0 {
		headerSz = insideHSz
	}
	if topSz > 0 || bottomSz > 0 {
		return topSz, headerSz, bottomSz, true
	}
	return 0, 0, 0, false
}

func hasVisibleBorderTag(bordersXML, tagLocal string) bool {
	if bordersXML == "" {
		return false
	}
	pat := regexp.MustCompile(`<w:` + regexp.QuoteMeta(tagLocal) + `\b[^>]*/>`)
	tag := pat.FindString(bordersXML)
	if tag == "" {
		return false
	}
	if m := clusterBorderValPattern.FindStringSubmatch(tag); len(m) == 2 {
		val := strings.ToLower(strings.TrimSpace(m[1]))
		return val != "nil" && val != "none" && val != ""
	}
	return false
}

func extractTagBorderSize(bordersXML, tagLocal string) int {
	if bordersXML == "" {
		return 0
	}
	pat := regexp.MustCompile(`<w:` + regexp.QuoteMeta(tagLocal) + `\b[^>]*/>`)
	tag := pat.FindString(bordersXML)
	if tag == "" || !hasVisibleBorderTag(tag, tagLocal) {
		return 0
	}
	if m := clusterBorderSzPattern.FindStringSubmatch(tag); len(m) == 2 {
		v, _ := strconv.Atoi(m[1])
		return v
	}
	return 0
}

func modePositiveInt(vals []int) int {
	if len(vals) == 0 {
		return 0
	}
	counts := map[int]int{}
	bestVal, bestCnt := 0, 0
	for _, v := range vals {
		if v <= 0 {
			continue
		}
		counts[v]++
		if counts[v] > bestCnt || (counts[v] == bestCnt && v > bestVal) {
			bestVal, bestCnt = v, counts[v]
		}
	}
	return bestVal
}

func applyCalloutBindingsToStyles(profile *Profile, bindings []CalloutRoleBinding) {
	for _, b := range bindings {
		roles := []string{b.Role}
		if b.Role == "heading_1" {
			roles = append(roles, "body_start")
		} else if b.Role == "body_start" {
			roles = append(roles, "heading_1")
		}
		for _, role := range roles {
			rule := profile.Styles[role]
			if rule.Label == "" {
				rule.Label = role
			}
			if rule.PropertyEvidence == nil {
				rule.PropertyEvidence = map[string]PropertyEvidence{}
			}
			src := "callout_requirement:" + b.CalloutText
			setIfHigherPrecedence(&rule, "FontEastAsia", b.Parsed.FontEastAsia, src)
			if b.Parsed.FontASCII != "" {
				setIfHigherPrecedence(&rule, "FontASCII", b.Parsed.FontASCII, src)
				setIfHigherPrecedence(&rule, "FontHAnsi", b.Parsed.FontASCII, src)
			}
			setIfHigherPrecedence(&rule, "FontSizeHalfPt", b.Parsed.FontSizeHalfPt, src)
			setIfHigherPrecedence(&rule, "Alignment", b.Parsed.Alignment, src)
			if b.Parsed.FirstLineChars != "" {
				setIfHigherPrecedence(&rule, "FirstLineChars", b.Parsed.FirstLineChars, src)
			}
			if b.Parsed.HangingChars != "" {
				setIfHigherPrecedence(&rule, "HangingChars", b.Parsed.HangingChars, src)
			}
			if b.Parsed.Line != "" && b.Parsed.LineRule != "" {
				setIfHigherPrecedence(&rule, "Line", b.Parsed.Line, src)
				setIfHigherPrecedence(&rule, "LineRule", b.Parsed.LineRule, src)
			}
			if b.Parsed.BoldSet && !isUserOrExplicitEvidence(rule.PropertyEvidence["Bold"]) {
				rule.Bold = b.Parsed.Bold
				rule.BoldSet = true
				rule.BoldEvidence = src
				rule.PropertyEvidence["Bold"] = PropertyEvidence{
					Value:  strconv.FormatBool(b.Parsed.Bold),
					State:  "resolved",
					Source: src,
				}
			}
			profile.Styles[role] = rule
		}
	}
}

func isUserOrExplicitEvidence(ev PropertyEvidence) bool {
	if ev.State != "resolved" {
		return false
	}
	return strings.HasPrefix(ev.Source, "user_reviewed_requirement:") || strings.HasPrefix(ev.Source, "explicit_requirement:")
}

func setIfHigherPrecedence(rule *StyleRule, fieldName, val, source string) {
	if val == "" {
		return
	}
	ev := rule.PropertyEvidence[fieldName]
	if isUserOrExplicitEvidence(ev) {
		return
	}
	v := reflect.ValueOf(rule).Elem()
	f := v.FieldByName(fieldName)
	if !f.IsValid() || !f.CanSet() {
		return
	}
	f.SetString(val)
	rule.PropertyEvidence[fieldName] = PropertyEvidence{
		Value:  val,
		State:  "resolved",
		Source: source,
	}
}

func collectAllClusterRoles(existing map[string]StyleRule, sampled map[string][]StyleRule) []string {
	seen := map[string]bool{}
	for k := range existing {
		seen[k] = true
	}
	for k := range sampled {
		seen[k] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func mergeMajorityConsensusIntoRole(rule *StyleRule, samples []StyleRule) {
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	if rule.SampleCount < len(samples) {
		rule.SampleCount = len(samples)
	}
	v := reflect.ValueOf(rule).Elem()

	for _, name := range combinationFields {
		curEv := rule.PropertyEvidence[name]
		curVal := v.FieldByName(name).String()
		// 优先级 1 & 2（用户已确认、明文要求、批注框要求）已确定的属性绝不被实例投票覆盖
		if curEv.State == "resolved" && (IsAuthoritativeRequirement(curEv) || curVal != "") {
			continue
		}
		bestVal, bestCnt, validTotal := majorityStringField(samples, name)
		if bestVal == "" || validTotal == 0 || bestCnt*100 < validTotal*exemplarMajorityPercentThreshold {
			continue
		}
		// 若仅 1 个样本，至少允许补全模板实例明确存在的字体/字号/对齐/行距/缩进
		v.FieldByName(name).SetString(bestVal)
		rule.PropertyEvidence[name] = PropertyEvidence{
			Value:  bestVal,
			State:  "resolved",
			Source: fmt.Sprintf("exemplar_majority:%d/%d", bestCnt, validTotal),
		}
	}

	// 确保成对单位属性（如 Line 与 LineRule）协同一致
	if rule.Line != "" && rule.LineRule == "" {
		bestRule, cnt, tot := majorityLineRuleForLine(samples, rule.Line)
		if bestRule != "" && cnt*100 >= tot*exemplarMajorityPercentThreshold {
			rule.LineRule = bestRule
			rule.PropertyEvidence["LineRule"] = PropertyEvidence{
				Value:  bestRule,
				State:  "resolved",
				Source: fmt.Sprintf("exemplar_majority:%d/%d", cnt, tot),
			}
		}
	}
	if rule.FirstLineChars != "" && rule.PropertyEvidence["FirstLineTwips"].State == "conflicting_samples" {
		rule.FirstLineTwips = ""
		rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{
			State:  "observed",
			Source: "superseded_by_FirstLineChars",
		}
	}

	// 多数派加粗裁决（当无明文/批注规定或原样本存在个别手误冲突时）
	boldEv := rule.PropertyEvidence["Bold"]
	if !IsAuthoritativeRequirement(boldEv) && (!rule.BoldSet || strings.Contains(rule.BoldEvidence, "conflict") || strings.HasPrefix(rule.BoldEvidence, "unresolved")) {
		trueCnt, falseCnt := 0, 0
		for _, s := range samples {
			if !s.BoldSet {
				continue
			}
			if s.Bold {
				trueCnt++
			} else {
				falseCnt++
			}
		}
		tot := trueCnt + falseCnt
		if tot > 0 {
			if trueCnt*100 >= tot*exemplarMajorityPercentThreshold {
				rule.Bold = true
				rule.BoldSet = true
				src := fmt.Sprintf("exemplar_majority:%d/%d", trueCnt, tot)
				rule.BoldEvidence = src
				rule.PropertyEvidence["Bold"] = PropertyEvidence{Value: "true", State: "resolved", Source: src}
			} else if falseCnt*100 >= tot*exemplarMajorityPercentThreshold {
				rule.Bold = false
				rule.BoldSet = true
				src := fmt.Sprintf("exemplar_majority:%d/%d", falseCnt, tot)
				rule.BoldEvidence = src
				rule.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: src}
			}
		}
	}

	// 重新核算是否仍有核心阻塞属性，消除已由优先级与多数派解决的虚假 ReviewRequired
	_, blocked := ExecutableStyle(*rule)
	rule.ReviewRequired = len(blocked) > 0
	if !rule.ReviewRequired && rule.Confidence < 0.90 {
		rule.Confidence = 0.92
	}
}

func majorityStringField(samples []StyleRule, fieldName string) (string, int, int) {
	counts := map[string]int{}
	total := 0
	for _, s := range samples {
		ev := s.PropertyEvidence[fieldName]
		if ev.Source == "invalid_or_missing_style" || ev.Source == "unresolved_font_theme" {
			continue
		}
		val := reflect.ValueOf(s).FieldByName(fieldName).String()
		if fieldName == "LineRule" && s.Line != "" && val == "" && ev.State != "unresolved" {
			val = "auto"
		}
		if val == "" {
			continue
		}
		counts[val]++
		total++
	}
	bestVal, bestCnt := "", 0
	for val, cnt := range counts {
		if cnt > bestCnt || (cnt == bestCnt && val < bestVal) {
			bestVal, bestCnt = val, cnt
		}
	}
	return bestVal, bestCnt, total
}

func majorityLineRuleForLine(samples []StyleRule, targetLine string) (string, int, int) {
	counts := map[string]int{}
	total := 0
	for _, s := range samples {
		if s.Line != targetLine {
			continue
		}
		lr := s.LineRule
		if lr == "" {
			lr = "auto"
		}
		counts[lr]++
		total++
	}
	bestVal, bestCnt := "", 0
	for val, cnt := range counts {
		if cnt > bestCnt || (cnt == bestCnt && val < bestVal) {
			bestVal, bestCnt = val, cnt
		}
	}
	return bestVal, bestCnt, total
}

func syncHeading1AndBodyStart(styles map[string]StyleRule) {
	h1, hasH1 := styles["heading_1"]
	bs, hasBS := styles["body_start"]
	if hasH1 && !hasBS {
		cp := h1
		cp.Label = "body_start"
		styles["body_start"] = cp
	} else if hasBS && !hasH1 {
		cp := bs
		cp.Label = "heading_1"
		styles["heading_1"] = cp
	}
	absCN, hasAbsCN := styles["abstract_cn"]
	absTitle, hasAbsTitle := styles["abstract_title"]
	if hasAbsCN && !hasAbsTitle {
		cp := absCN
		cp.Label = "abstract_title"
		styles["abstract_title"] = cp
	} else if hasAbsTitle && !hasAbsCN {
		cp := absTitle
		cp.Label = "abstract_cn"
		styles["abstract_cn"] = cp
	}
}
