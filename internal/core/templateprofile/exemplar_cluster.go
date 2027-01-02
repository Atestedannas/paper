package templateprofile

import (
	"fmt"
	"html"
	"maps"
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
	clusterDecimalH2ScanPat    = regexp.MustCompile(`^\d+\.\d+(?:\s*\S|$)`)
	clusterDecimalSingleDotPat = regexp.MustCompile(`^\d+[、.．]\s*[^\d\s.]`)
	clusterBareDecimalDotPat   = regexp.MustCompile(`^\d+[.．]\s*$`)
	clusterTrailingParenPat    = regexp.MustCompile(`^(.*?)\s*[（(]([^（）()]{3,80})[）)]\s*$`)
	clusterBodyPlaceholderPat  = regexp.MustCompile(`(?:正文|论文内容|内容文字|××××|xxxx|XXXX)`)
	clusterCompactDecimalH1Pat = regexp.MustCompile(`^[1-9]\d*[\p{Han}]{2,24}$`)
	clusterDuplexThresholdPat  = regexp.MustCompile(`(\d+)\s*页以上的?用双面`)
	clusterDynamicHeaderReqPat = regexp.MustCompile(`(?:右对齐为各章章名|页眉为(?:一级标题|各章章名|各章标题|本章标题|章节标题)|(?:奇|右)页(?:页眉)?(?:居中|右对齐|左对齐)?为(?:各章章名|各章标题|本章标题|章标题|一级标题|论文各章标题)|奇数页页眉(?:为|写|标注)?(?:各章|本章|当前)?(?:章名|标题|一级标题)|单数页(?:页眉)?(?:为|写)?(?:各章|本章)?(?:章名|标题))`)
	clusterEvenHeaderTextPat   = regexp.MustCompile(`(?:偶(?:数)?页(?:页眉)?(?:居中|左对齐)?|双数页(?:页眉)?)(?:为|写|标注)?[“"]([^”"]+)[”"]`)
	clusterStyleRefH1Pat       = regexp.MustCompile(`(?i)STYLEREF\s+(?:\\[a-z]\s+)*"?(?:1|Heading\s*1|标题\s*1)"?`)
	clusterInstrTextTagPat     = regexp.MustCompile(`(?s)<w:instrText\b[^>]*>(.*?)</w:instrText>`)
	clusterFldSimpleInstrPat   = regexp.MustCompile(`\bw:instr="([^"]*)"`)
	clusterFieldBlockPat       = regexp.MustCompile(`(?s)<w:fldSimple\b[^>]*>.*?</w:fldSimple>|<w:r\b[^>]*>\s*<w:fldChar\b[^>]*w:fldCharType="begin".*?<w:fldChar\b[^>]*w:fldCharType="end"[^>]*/>\s*</w:r>`)
	clusterSupBracketCitePat   = regexp.MustCompile(`^\[\d{1,3}(?:\s*[-–—,，]\s*\d{1,3})*\]$`)
	clusterRefLineStartPat     = regexp.MustCompile(`^\s*\[\d+`)
	clusterChapterHeaderSegPat = regexp.MustCompile(`^第[一二三四五六七八九十\d]+章`)
	clusterHdrRunTagPat        = regexp.MustCompile(`(?s)<w:r(?:\s[^>]*)?>.*?</w:r>`)
	clusterHdrTextTagPat       = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
	clusterHdrParaTagPat       = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>`)
)

// DetectStudentPreferredSample 根据学生原稿的一级标题特征自动判断应匹配范例中的理工(science)还是文科(arts)区间。
func DetectStudentPreferredSample(headingTexts []string) string {
	return DetectStudentPreferredSampleWithMajor("", headingTexts)
}

// DetectStudentPreferredSampleWithMajor 结合专业名称与标题序号体系判断应匹配的范本分科（理工/文科）。
func DetectStudentPreferredSampleWithMajor(major string, headingTexts []string) string {
	sciVotes, artsVotes := 0, 0
	for _, raw := range headingTexts {
		t := strings.TrimSpace(raw)
		switch {
		case exemplarArtsH1Pattern.MatchString(t) || exemplarArtsH2Pattern.MatchString(t):
			artsVotes++
		case exemplarSciH1Pattern.MatchString(t) || exemplarSciH2Pattern.MatchString(t) || clusterCompactDecimalH1Pat.MatchString(t):
			sciVotes++
		}
	}
	if artsVotes > sciVotes && artsVotes > 0 {
		return SampleArts
	}
	if sciVotes > artsVotes && sciVotes > 0 {
		return SampleScience
	}
	m := strings.TrimSpace(major)
	if m != "" {
		hasArtsMajor := false
		for _, kw := range []string{"文科", "汉语言", "法学", "工商", "经管", "会计", "英语", "新闻", "中文", "旅游", "市场营销", "财务", "行政", "人力资源"} {
			if strings.Contains(m, kw) {
				hasArtsMajor = true
				break
			}
		}
		hasSciMajor := false
		for _, kw := range []string{"软件", "计算机", "工程", "医学", "护理", "电子", "机械", "土木", "信息", "自动化", "数学", "物理", "化学", "生物"} {
			if strings.Contains(m, kw) {
				hasSciMajor = true
				break
			}
		}
		if hasArtsMajor && !hasSciMajor {
			return SampleArts
		}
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

	// 1. 提取浮动批注框与 Word 审阅批注绑定（comments.xml）
	commentsRaw, _ := pkg.Get("word/comments.xml")
	calloutBindings := ExtractCalloutAndCommentRoleBindings(docXML, string(commentsRaw), profile.Scope, targetSample)

	// 2. 扫描选定范本区间的所有真实段落样本（含无样式 Direct Formatting 实例）
	rawParas := collectOuterParagraphRawXMLs(docXML)
	startIdx, endIdx := resolveSampleParagraphBoundsWithGuide(rawParas, profile.Scope, targetSample)
	styleRoleByID := buildExemplarStyleRoleMap(styleSet)

	// 预扫描选定范本区间的二级十进制编号（1.1 ...），用于精确区分 "1、/1." 是一级章还是文科三级条
	hasDecimalH2 := false
	for i := startIdx; i < endIdx && i < len(rawParas); i++ {
		if rawParas[i].inTable {
			continue
		}
		h, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		ht := strings.TrimSpace(h)
		if ht == "" || strings.Contains(ht, "……") || strings.Contains(ht, "...") {
			continue
		}
		if clusterDecimalH2ScanPat.MatchString(ht) && len([]rune(ht)) <= 48 && !strings.HasSuffix(ht, "。") {
			hasDecimalH2 = true
			break
		}
	}

	roleSamples := map[string][]StyleRule{}
	var inTOC, inRefs, inThanks, inAbsCN, inAbsEN, inBody bool
	var tocSawArtsHierarchy, tocSawDecimalH2 bool
	twoCharSpacedVotes, twoCharCompactVotes := 0, 0
	dotCaptionVotes, hyphenCaptionVotes := 0, 0
	h1PatternVotes := map[string]int{}

	for i := startIdx; i < endIdx && i < len(rawParas); i++ {
		host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		trimmed := strings.TrimSpace(host)
		if trimmed == "" || trimmed == "……" || trimmed == "..." {
			continue
		}

		// 检查行内括号批注（如 "摘 要（黑体小3，居中）"、"（节的标题----小三号仿宋加黑）"）
		inlineRole, hostWithoutNote, inlineNote := splitInlineInstructionNote(trimmed)
		if inlineRole == "" && IsInstructionCalloutText(trimmed) && len([]rune(trimmed)) < 32 &&
			!isExemplarCaptionText(trimmed, true) && !isExemplarCaptionText(trimmed, false) {
			if strings.HasPrefix(trimmed, "（") || strings.HasPrefix(trimmed, "(") {
				continue
			}
		}

		effectiveText := trimmed
		if hostWithoutNote != "" {
			effectiveText = hostWithoutNote
		}
		cleanParaXML, _ := StripInstructionCalloutsFromXML(rawParas[i].raw)
		if hostWithoutNote != "" && inlineNote != "" {
			cleanParaXML = stripTrailingNoteRunsFromParaXML(cleanParaXML, hostWithoutNote)
			if parsed := ParseCalloutFormatRule(inlineNote); parsed.FontEastAsia != "" || parsed.FontASCII != "" || parsed.FontSizeHalfPt != "" || parsed.BoldSet || parsed.Alignment != "" || parsed.Line != "" || parsed.FirstLineChars != "" {
				targetRole := inlineRole
				if targetRole == "" {
					targetRole = inferExemplarHostRoleWithContext(effectiveText, rawParas[i].inTable, inTOC, inRefs, inThanks, inAbsCN, inAbsEN, inBody, extractParaStyleIDFromXML(cleanParaXML), styleRoleByID, hasDecimalH2)
				}
				if targetRole != "" && targetRole != "body" {
					calloutBindings = append(calloutBindings, CalloutRoleBinding{
						Role:           targetRole,
						ParagraphIndex: i,
						HostText:       effectiveText,
						CalloutText:    inlineNote,
						Parsed:         parsed,
						InTable:        rawParas[i].inTable,
					})
				}
			}
		}

		compact := strings.Join(strings.Fields(effectiveText), "")
		lower := strings.ToLower(compact)
		pStyleID := extractParaStyleIDFromXML(cleanParaXML)
		isTOCLine := hasTOCLeader(effectiveText) ||
			strings.Contains(effectiveText, "……") ||
			strings.Contains(effectiveText, "...") ||
			strings.HasPrefix(styleRoleByID[pStyleID], "toc_") ||
			strings.Contains(cleanParaXML, "PAGEREF")

		if !rawParas[i].inTable {
			switch {
			case compact == "摘要" || compact == "中文摘要":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = true, false, false, false, false, false
			case lower == "abstract":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = false, true, false, false, false, false
			case compact == "目录" || compact == "目次":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = false, false, true, false, false, false
				tocSawArtsHierarchy, tocSawDecimalH2 = false, false
			case compact == "参考文献" || compact == "主要参考文献":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = false, false, false, true, false, false
			case compact == "致谢" || compact == "谢辞":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = false, false, false, false, true, false
			case isBackmatterHeading(compact):
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = false, false, false, false, false, false
			case !isTOCLine && (inferExemplarHeadingLevelWithContext(effectiveText, pStyleID, styleRoleByID, hasDecimalH2) == 1 || inlineRole == "heading_1"):
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, inBody = false, false, false, false, false, true
			}
			if inTOC && !isTOCLine && inferExemplarHeadingLevelWithContext(effectiveText, pStyleID, styleRoleByID, hasDecimalH2) >= 2 {
				inTOC, inBody = false, true
			}

			// 观测双字居中标题是否间隔两字符
			if compact == "摘要" || compact == "目录" || compact == "目次" || compact == "致谢" || compact == "谢辞" {
				if clusterSpacedTwoCharTitle.MatchString(effectiveText) {
					twoCharSpacedVotes++
				} else {
					twoCharCompactVotes++
				}
			}
		}

		if inTOC && isTOCLine {
			cleanTOC := stripTOCLeaderSuffix(effectiveText)
			if exemplarArtsH1Pattern.MatchString(cleanTOC) || exemplarArtsH2Pattern.MatchString(cleanTOC) {
				tocSawArtsHierarchy = true
			}
			if exemplarSciH2Pattern.MatchString(cleanTOC) {
				tocSawDecimalH2 = true
			}
		}
		effectiveHasDecimalH2 := hasDecimalH2
		if inTOC && tocSawArtsHierarchy && !tocSawDecimalH2 {
			effectiveHasDecimalH2 = false
		}
		role := inlineRole
		if role == "" {
			role = inferExemplarHostRoleWithContext(effectiveText, rawParas[i].inTable, inTOC, inRefs, inThanks, inAbsCN, inAbsEN, inBody, pStyleID, styleRoleByID, effectiveHasDecimalH2)
		}
		if rawParas[i].inTable && role == "table_body" && !inBody && !inRefs && !inThanks && looksLikeCoverInfoTableCell(effectiveText) {
			continue
		}
		if !rawParas[i].inTable && (strings.HasPrefix(compact, "关键词") || strings.HasPrefix(lower, "keywords")) {
			inAbsCN, inAbsEN = false, false
		}
		if role == "" {
			continue
		}
		if role == "heading_1" && !inTOC && !rawParas[i].inTable {
			inBody = true
		}

		// 统计标题与题注编号模式
		if role == "heading_1" {
			if pat := classifyHeading1LiteralPattern(effectiveText); pat != "" {
				h1PatternVotes[pat]++
			}
		}
		if role == "table_caption" || role == "figure_caption" {
			if clusterCaptionSepDotPat.MatchString(effectiveText) {
				dotCaptionVotes++
			} else if clusterCaptionSepHyphenPat.MatchString(effectiveText) {
				hyphenCaptionVotes++
			}
		}

		formattedInput := formattingInputForRole(role, cleanParaXML)
		resolved := resolveEffectiveFormatting(StyleRule{Label: role}, formattedInput, styleSet, numbering)
		resolved.Bold, resolved.BoldSet, resolved.BoldEvidence = resolveParagraphBold(formattedInput, styleSet)
		resolved.Italic, resolved.ItalicSet, resolved.ItalicEvidence = resolveParagraphEmphasis(formattedInput, styleSet, true)
		recoverDominantRunProperties(&resolved)

		// 正文候选严格剔除居中/右对齐伪正文（如未识别为图注的图片标题、公式说明、排版指南句子）以及原生编号列表段（避免列表左缩进/悬挂缩进污染正文）
		if role == "body" {
			if resolved.Alignment == "center" || resolved.Alignment == "right" {
				continue
			}
			if strings.Contains(cleanParaXML, "<w:numPr") {
				continue
			}
			if isGuideSentenceNotBody(effectiveText) {
				continue
			}
		}

		if strings.HasPrefix(role, "toc_") {
			roleSamples[role] = append(roleSamples[role], resolved)
			switch role {
			case "toc_1":
				roleSamples["toc_entry"] = append(roleSamples["toc_entry"], resolved)
			case "toc_2":
				roleSamples["toc_entry_2"] = append(roleSamples["toc_entry_2"], resolved)
			case "toc_3":
				roleSamples["toc_entry_3"] = append(roleSamples["toc_entry_3"], resolved)
			}
		} else {
			roleSamples[role] = append(roleSamples[role], resolved)
		}
	}

	// 3. 动态提取范例表格边框（三线表线宽）及数据表首行/表体样式，与全文明文补充特征
	extractExemplarTableAndNumberingRules(profile, docXML, parts.Headers, rawParas, startIdx, endIdx, calloutBindings, twoCharSpacedVotes, twoCharCompactVotes, dotCaptionVotes, hyphenCaptionVotes, h1PatternVotes, styleSet, numbering)

	// 4. 应用浮动批注框的高优显式规则（优先级 2，仅次于 user_reviewed_requirement）
	if profile.Styles == nil {
		profile.Styles = map[string]StyleRule{}
	}
	applyCalloutBindingsToStyles(profile, calloutBindings)
	syncUniformTOCCalloutToExistingLevels(profile, calloutBindings, roleSamples)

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

	// 6. 规范条文句法兜底与 styles.xml 声明式标题样式兜底，补齐缺失核心角色
	supplementMissingRolesFromGuideAndStyleDefs(profile, rawParas, styleSet, numbering)

	// 6.5 精细化对齐：居中标题/题注清首行缩进、缺失西文字体回填、参考文献悬挂缩进、人文科技类规范防污染收敛
	finalizeClusterRoleRefinements(profile, styleSet, calloutBindings, rawParas)

	// 6.8 提取侧双源交叉校验：以显式气泡/审阅批注规范与范例聚类规则比对，拦截冲突脏样本并记入 Conflicts
	CrossCheckExplicitRulesAgainstSamples(profile, calloutBindings)

	// 7. 同步 heading_1 与 body_start、abstract_cn 与 abstract_title，确保首章与标题角色规则一致
	syncHeading1AndBodyStart(profile.Styles)

	// 7.5 清理被具体字体覆盖的 Theme 幽灵阻塞，并依据 ExecutableStyle 精确同步 ReviewRequired
	reconcileClusterReviewFlags(profile.Styles)

	// 8. 规范化复合字体名（如 "宋体;SimSun" -> "宋体"），防止样式比对因拼音别名后缀失配
	normalizeCompositeFontNamesInProfile(profile)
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
	for _, fieldName := range []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS", "FontSizeHalfPt", "ComplexSizeHalfPt"} {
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
			clearSupersededFontThemeEvidence(rule, fieldName)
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
				rule.PropertyEvidence["Bold"] = PropertyEvidence{Value: "true", State: "resolved", Source: rule.BoldEvidence}
			} else if nonBoldW*100 >= total*80 {
				rule.Bold, rule.BoldSet, rule.BoldEvidence = false, true, "dominant_run_nonbold"
				rule.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: rule.BoldEvidence}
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
	headers []templatePart,
	rawParas []outerParagraphSpan,
	startIdx, endIdx int,
	callouts []CalloutRoleBinding,
	twoCharSpacedVotes, twoCharCompactVotes int,
	dotCaptionVotes, hyphenCaptionVotes int,
	h1PatternVotes map[string]int,
	styleSet styleDefinitionSet,
	numbering *NumberingProfile,
) {
	// 1. 双字居中标题空格规则、图表位置、章标题前后空一行及关键词加粗标志
	chapterBlankCalloutHits := 0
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
		if b.Parsed.BlankLineHint && (b.Role == "heading_1" || b.Role == "body_start" || b.Role == "abstract_cn" || b.Role == "abstract_title" || b.Role == "toc_title" || b.Role == "references_title" || b.Role == "acknowledgements_title") {
			chapterBlankCalloutHits += strings.Count(b.CalloutText, "空一行")
			if strings.Count(b.CalloutText, "空一行") >= 2 {
				profile.RulePack.ChapterBlankLineBefore = true
				profile.RulePack.ChapterBlankLineAfter = true
			}
		}
		if (b.Role == "keywords_cn" || b.Role == "keywords_en") && b.Parsed.BoldSet && b.Parsed.Bold {
			profile.RulePack.KeywordsPrefixBold = true
		}
	}
	if !profile.RulePack.TwoCharTitleSpaced && twoCharSpacedVotes > twoCharCompactVotes && twoCharSpacedVotes >= 2 {
		profile.RulePack.TwoCharTitleSpaced = true
	}
	if profile.RulePack.TwoCharTitleSpaced && profile.RulePack.TwoCharTitleSpaces == 0 {
		profile.RulePack.TwoCharTitleSpaces = 2
	}
	if chapterBlankCalloutHits >= 2 && !profile.RulePack.ChapterBlankLineBefore {
		profile.RulePack.ChapterBlankLineBefore = true
		profile.RulePack.ChapterBlankLineAfter = true
	}

	// 检测明文规范中的双面打印页数阈值、动态章名页眉策略、页眉起始范围、目录无页脚、双字空6格、第X页共Y页、关键词加粗与参考文献悬挂缩进
	var headerReqPrefix string
	chineseTotalPat := regexp.MustCompile(`第[×xX0-9\s]*页\s*共[×xX0-9\s]*页`)
	for _, rp := range rawParas {
		host, rpCallouts := ExtractParagraphHostAndCallouts(rp.raw)
		fullText := host
		if len(rpCallouts) > 0 {
			fullText += " " + strings.Join(rpCallouts, " ")
		}
		compact := strings.Join(strings.Fields(fullText), "")
		if compact == "" {
			continue
		}
		if strings.Contains(compact, "页眉从摘要") {
			profile.RulePack.HeaderStartsAtAbstract = true
		}
		if strings.Contains(compact, "目录页不设") || strings.Contains(compact, "目录不设") || strings.Contains(compact, "目录无页脚") {
			profile.RulePack.TOCNoFooter = true
		}
		if strings.Contains(compact, "字间空6格") || strings.Contains(compact, "空6个空格") || strings.Contains(compact, "两字间空6") {
			profile.RulePack.TwoCharTitleSpaced = true
			profile.RulePack.TwoCharTitleSpaces = 6
		}
		if chineseTotalPat.MatchString(compact) && profile.RulePack.BodyPageWrapper == "" {
			profile.RulePack.BodyPageWrapper = "chinese_total"
		}
		if strings.Contains(compact, "页脚") && strings.Contains(compact, "小五号") && profile.RulePack.FooterFontSizeHalfPt == "" {
			profile.RulePack.FooterFontSizeHalfPt = "18"
		}
		if strings.Contains(compact, "页眉") && (strings.Contains(compact, "双线") || strings.Contains(compact, "0.5磅双线")) {
			if profile.RulePack.HeaderLine == "" {
				profile.RulePack.HeaderLine = "double"
			}
			if strings.Contains(compact, "小五号") && profile.Header.FontSizeHalfPt == "" {
				profile.Header.FontSizeHalfPt = "18"
			}
		}
		if rp.inTable {
			continue
		}
		if m := clusterDuplexThresholdPat.FindStringSubmatch(compact); len(m) == 2 && profile.RulePack.DuplexPageThreshold == 0 {
			if v, err := strconv.Atoi(m[1]); err == nil && v >= 10 && v <= 500 {
				profile.RulePack.DuplexPageThreshold = v
			}
		}
		if clusterDynamicHeaderReqPat.MatchString(compact) {
			profile.RulePack.DynamicChapterHeader = true
			if m := regexp.MustCompile(`左(?:对齐|页居中)为[“"]([^”"]+)[”"]`).FindStringSubmatch(compact); len(m) == 2 {
				headerReqPrefix = strings.TrimSpace(m[1])
			}
		}
		if em := clusterEvenHeaderTextPat.FindStringSubmatch(compact); len(em) == 2 {
			evenVal := strings.TrimSpace(em[1])
			if evenVal != "" && evenVal != "论文题目" && evenVal != "毕业论文题目" && evenVal != "题目" {
				if headerReqPrefix == "" {
					headerReqPrefix = evenVal
				}
				if profile.HeaderEven.Text == "" {
					profile.HeaderEven.Exists = true
					profile.HeaderEven.Text = evenVal
				}
			}
		}
	}
	if headerReqPrefix != "" && profile.RulePack.HeaderLeftText == "" {
		profile.RulePack.HeaderLeftText = headerReqPrefix
	}
	detectDynamicChapterHeaderFromParts(profile, headers)
	isOddEvenWithText := profile.RulePack.HeaderPolicy == "odd_even" &&
		(strings.TrimSpace(profile.RulePack.OddHeaderText) != "" || strings.TrimSpace(profile.RulePack.EvenHeaderText) != "")
	if !profile.RulePack.DynamicChapterHeader && !isOddEvenWithText && profile.RulePack.StaticHeaderText == "" {
		bestStaticHdr := ""
		for _, h := range headers {
			cleanHdrXML, _ := StripInstructionCalloutsFromXML(h.XML)
			extracted, _ := stripInlineHeaderFormatAnnotation(extractText(cleanHdrXML))
			if strings.Contains(extracted, "双击页眉") || strings.Contains(extracted, "修改此处") || strings.Contains(extracted, "此处输入") {
				continue
			}
			txt := strings.Join(strings.Fields(extracted), "")
			if len([]rune(txt)) >= 6 {
				if len([]rune(txt)) > len([]rune(bestStaticHdr)) {
					bestStaticHdr = strings.TrimSpace(strings.Join(strings.Fields(extracted), " "))
				}
			}
		}
		if bestStaticHdr != "" {
			profile.RulePack.StaticHeaderText = bestStaticHdr
			if profile.Header.Text == "" {
				profile.Header.Exists = true
				profile.Header.Text = bestStaticHdr
			}
		}
	}
	if profile.RulePack.CitationStyle == "" {
		detectSuperscriptCitationFromExemplars(profile, docXML, rawParas, startIdx, endIdx)
	}
	// 从范本关键实例如 `关键词：` / `Keywords:` 检测前缀加粗特征
	if !profile.RulePack.KeywordsPrefixBold {
		for i := startIdx; i < endIdx && i < len(rawParas); i++ {
			host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
			compact := strings.Join(strings.Fields(host), "")
			if strings.HasPrefix(compact, "关键词：") || strings.HasPrefix(strings.ToLower(compact), "keywords:") {
				if strings.Contains(rawParas[i].raw, "黑体") || strings.Contains(rawParas[i].raw, "<w:b/>") || strings.Contains(rawParas[i].raw, `<w:b w:val="1"`) {
					profile.RulePack.KeywordsPrefixBold = true
					break
				}
			}
		}
	}
	extractKeywordFormatFromExemplars(profile, rawParas, startIdx, endIdx)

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

	// 4.5. 从范例分节属性提取前置罗马页码与正文阿拉伯页码起始规则
	extractSectionPageNumberingFromExemplar(rawParas, startIdx, endIdx, docXML, profile)

	// 5. 从范例真实表格实例提取三线表及顶/表头/底边框磅值，并提取多行多列数据表的首行(table_header)与表体(table_body)样式特征
	tables := clusterTableBlockPattern.FindAllString(plainDoc, -1)
	cellPat := regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	paraPat := regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	var topSizes, headerSizes, bottomSizes []int
	var tableHeaderSamples, tableBodySamples []StyleRule
	var coverFieldLabelSamples, coverFieldValueSamples []StyleRule
	threeLineCount := 0
	for _, tbl := range tables {
		if strings.Contains(tbl, "<m:oMath") {
			continue
		}
		txt := extractText(tbl)
		if isCoverInfoExemplarTable(txt) {
			if len(profile.RulePack.CoverRequiredFields) == 0 && (strings.Contains(txt, "指导教师") || (strings.Contains(txt, "学号") && strings.Contains(txt, "姓名"))) {
				profile.RulePack.CoverRequiredFields = extractCoverFieldLabelsFromTable(tbl)
			}
			// 从 2 列且行数 >= 2 的封面信息表中提取左列标签与右列填值样式样本
			if strings.Contains(txt, "指导教师") || strings.Contains(txt, "导师") || (strings.Contains(txt, "学号") && strings.Contains(txt, "姓名")) || (strings.Contains(txt, "学院") && strings.Contains(txt, "专业")) {
				rows := clusterRowPattern.FindAllString(tbl, -1)
				if len(rows) >= 2 {
					var emptyValueParas []string
					tableValSamplesBefore := len(coverFieldValueSamples)
					for _, rowXML := range rows {
						cells := cellPat.FindAllString(rowXML, -1)
						if len(cells) != 2 {
							continue
						}
						for _, pXML := range paraPat.FindAllString(cells[0], -1) {
							cellTxt := strings.TrimSpace(extractText(pXML))
							if cellTxt == "" || IsInstructionCalloutText(cellTxt) {
								continue
							}
							eff := extractEffectiveParagraphStyle("cover_field_label", pXML, styleSet, numbering)
							eff.Bold, eff.BoldSet, eff.BoldEvidence = resolveParagraphBold(pXML, styleSet)
							recoverDominantRunProperties(&eff)
							coverFieldLabelSamples = append(coverFieldLabelSamples, eff)
						}
						for _, pXML := range paraPat.FindAllString(cells[1], -1) {
							cellTxt := strings.TrimSpace(extractText(pXML))
							if cellTxt == "" {
								if strings.Contains(pXML, "<w:pPr") && (strings.Contains(pXML, "<w:rFonts") || strings.Contains(pXML, "<w:sz")) {
									emptyValueParas = append(emptyValueParas, pXML)
								}
								continue
							}
							if IsInstructionCalloutText(cellTxt) {
								continue
							}
							eff := extractEffectiveParagraphStyle("cover_field", pXML, styleSet, numbering)
							eff.Bold, eff.BoldSet, eff.BoldEvidence = resolveParagraphBold(pXML, styleSet)
							recoverDominantRunProperties(&eff)
							coverFieldValueSamples = append(coverFieldValueSamples, eff)
						}
					}
					// 若该封面信息表右列全为留白填值格（如 CQIE 模板），仅在内存中用占位 run 测量其 pPr/rPr 默认字号、字体与字重
					if len(coverFieldValueSamples) == tableValSamplesBefore && len(emptyValueParas) > 0 {
						for _, pXML := range emptyValueParas {
							closeIdx := strings.LastIndex(pXML, "</w:p>")
							if closeIdx < 0 {
								continue
							}
							syntheticValP := pXML[:closeIdx] + `<w:r><w:t>示例</w:t></w:r>` + pXML[closeIdx:]
							eff := extractEffectiveParagraphStyle("cover_field", syntheticValP, styleSet, numbering)
							eff.Bold, eff.BoldSet, eff.BoldEvidence = resolveParagraphBold(syntheticValP, styleSet)
							recoverDominantRunProperties(&eff)
							coverFieldValueSamples = append(coverFieldValueSamples, eff)
						}
					}
				}
			}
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
		rows := clusterRowPattern.FindAllString(tbl, -1)
		if len(rows) < 2 {
			continue
		}
		row0Cells := cellPat.FindAllString(rows[0], -1)
		row1Cells := cellPat.FindAllString(rows[1], -1)
		if len(row0Cells) < 2 || len(row1Cells) < 2 {
			continue
		}
		for rIdx, rowXML := range rows {
			targetRole := "table_body"
			if rIdx == 0 {
				targetRole = "table_header"
			}
			for _, cellXML := range cellPat.FindAllString(rowXML, -1) {
				for _, pXML := range paraPat.FindAllString(cellXML, -1) {
					cellTxt := strings.TrimSpace(extractText(pXML))
					if cellTxt == "" || looksLikeCoverInfoTableCell(cellTxt) || IsInstructionCalloutText(cellTxt) {
						continue
					}
					eff := extractEffectiveParagraphStyle(targetRole, pXML, styleSet, numbering)
					recoverDominantRunProperties(&eff)
					if rIdx == 0 {
						tableHeaderSamples = append(tableHeaderSamples, eff)
					} else {
						tableBodySamples = append(tableBodySamples, eff)
					}
				}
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
	if len(tableHeaderSamples) > 0 {
		if profile.Styles == nil {
			profile.Styles = map[string]StyleRule{}
		}
		th := profile.Styles["table_header"]
		if th.Label == "" {
			th.Label = "table_header"
		}
		mergeMajorityConsensusIntoRole(&th, tableHeaderSamples)
		profile.Styles["table_header"] = th
	}
	if len(tableBodySamples) > 0 {
		if profile.Styles == nil {
			profile.Styles = map[string]StyleRule{}
		}
		tb := profile.Styles["table_body"]
		if tb.Label == "" {
			tb.Label = "table_body"
		}
		mergeMajorityConsensusIntoRole(&tb, tableBodySamples)
		profile.Styles["table_body"] = tb
	}
	if len(coverFieldLabelSamples) > 0 {
		if profile.Styles == nil {
			profile.Styles = map[string]StyleRule{}
		}
		lbl := profile.Styles["cover_field_label"]
		if lbl.Label == "" {
			lbl.Label = "cover_field_label"
		}
		var agg StyleRule
		mergeMajorityConsensusIntoRole(&agg, coverFieldLabelSamples)
		backfillMissingCoverFieldRule(&lbl, agg)
		profile.Styles["cover_field_label"] = lbl
	}
	if len(coverFieldValueSamples) > 0 {
		if profile.Styles == nil {
			profile.Styles = map[string]StyleRule{}
		}
		val := profile.Styles["cover_field"]
		if val.Label == "" {
			val.Label = "cover_field"
		}
		var agg StyleRule
		mergeMajorityConsensusIntoRole(&agg, coverFieldValueSamples)
		backfillMissingCoverFieldRule(&val, agg)
		profile.Styles["cover_field"] = val
	}
}

// backfillMissingCoverFieldRule 仅在目标样式缺失对应字段时回填范例表格聚合值，绝不覆盖批注/明文提取出的显式要求。
func backfillMissingCoverFieldRule(dst *StyleRule, src StyleRule) {
	if dst.FontEastAsia == "" && src.FontEastAsia != "" {
		dst.FontEastAsia = src.FontEastAsia
	}
	if dst.FontASCII == "" && src.FontASCII != "" {
		dst.FontASCII = src.FontASCII
	}
	if dst.FontSizeHalfPt == "" && src.FontSizeHalfPt != "" {
		dst.FontSizeHalfPt = src.FontSizeHalfPt
	}
	if !dst.BoldSet && src.BoldSet {
		dst.Bold = src.Bold
		dst.BoldSet = true
	}
	if dst.Alignment == "" && src.Alignment != "" {
		dst.Alignment = src.Alignment
	}
	if dst.SampleCount < src.SampleCount {
		dst.SampleCount = src.SampleCount
	}
}

func isCoverInfoExemplarTable(txt string) bool {
	for _, marker := range []string{
		"指导教师", "题目", "课题论证", "进度计划", "开题报告", "任务书",
		"教研室", "答辩委员会", "评阅教师", "指导教师意见", "外文文献资料", "国内外研究现状",
	} {
		if strings.Contains(txt, marker) {
			return true
		}
	}
	hits := 0
	for _, k := range []string{"学号", "姓名", "学院", "专业", "班级", "年级", "作者", "导师", "职称", "研究方向"} {
		if strings.Contains(txt, k) {
			hits++
		}
	}
	return hits >= 2
}

var clusterPgNumTypePattern = regexp.MustCompile(`<w:pgNumType\b[^>]*/>`)

// extractSectionPageNumberingFromExemplar 从范例区间的 <w:sectPr> 中提取前置罗马页码与正文起始页码规则。
// 仅当模板显式出现 upperRoman/lowerRoman 分节页码声明时填充 FrontPageFormat，绝不对无声明模板猜测。
func extractSectionPageNumberingFromExemplar(rawParas []outerParagraphSpan, startIdx, endIdx int, docXML string, profile *Profile) {
	if profile == nil {
		return
	}
	collectSections := func(spans []outerParagraphSpan) []string {
		var secs []string
		for _, sp := range spans {
			if !strings.Contains(sp.raw, "<w:sectPr") {
				continue
			}
			secs = append(secs, sectPrPattern.FindAllString(sp.raw, -1)...)
		}
		return secs
	}
	var sections []string
	if startIdx >= 0 && startIdx < endIdx && endIdx <= len(rawParas) {
		sections = collectSections(rawParas[startIdx:endIdx])
	}
	hasAnyPgNum := false
	for _, sec := range sections {
		if strings.Contains(sec, "<w:pgNumType") {
			hasAnyPgNum = true
			break
		}
	}
	if !hasAnyPgNum && strings.TrimSpace(docXML) != "" {
		sections = sectPrPattern.FindAllString(docXML, -1)
	}
	seenRoman := profile.RulePack.FrontPageFormat != ""
	for _, sec := range sections {
		for _, tag := range clusterPgNumTypePattern.FindAllString(sec, -1) {
			tagAttrs := attrs(tag)
			fmtVal := strings.TrimSpace(tagAttrs["w:fmt"])
			startVal := strings.TrimSpace(tagAttrs["w:start"])
			if fmtVal == "upperRoman" || fmtVal == "lowerRoman" {
				if profile.RulePack.FrontPageFormat == "" {
					profile.RulePack.FrontPageFormat = fmtVal
				}
				seenRoman = true
				continue
			}
			if seenRoman && startVal == "1" && (fmtVal == "" || fmtVal == "decimal") {
				if profile.RulePack.BodyPageFormat == "" {
					profile.RulePack.BodyPageFormat = "decimal"
				}
				if profile.RulePack.BodyPageStart == 0 {
					profile.RulePack.BodyPageStart = 1
				}
			}
		}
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
		if b.Role == "body" {
			compactCallout := strings.Join(strings.Fields(b.CalloutText), "")
			if (strings.Contains(compactCallout, "正标题") || strings.Contains(compactCallout, "副标题")) && !strings.Contains(compactCallout, "正文") {
				continue
			}
		}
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
			setIfHigherPrecedence(&rule, "ComplexSizeHalfPt", b.Parsed.FontSizeHalfPt, src)
			setIfHigherPrecedence(&rule, "Alignment", b.Parsed.Alignment, src)
			setIfHigherPrecedence(&rule, "BeforeLines", b.Parsed.BeforeLines, src)
			if b.Parsed.BeforeLines == "0" {
				setIfHigherPrecedence(&rule, "BeforeTwips", "0", src)
			} else if b.Parsed.BeforeLines != "" {
				clearSupersededPartnerEvidence(&rule, "BeforeLines", "BeforeTwips")
			}
			setIfHigherPrecedence(&rule, "AfterLines", b.Parsed.AfterLines, src)
			if b.Parsed.AfterLines == "0" {
				setIfHigherPrecedence(&rule, "AfterTwips", "0", src)
			} else if b.Parsed.AfterLines != "" {
				clearSupersededPartnerEvidence(&rule, "AfterLines", "AfterTwips")
			}
			if b.Parsed.FirstLineChars != "" {
				setIfHigherPrecedence(&rule, "FirstLineChars", b.Parsed.FirstLineChars, src)
				clearSupersededPartnerEvidence(&rule, "FirstLineChars", "FirstLineTwips")
				if b.Parsed.FirstLineChars == "0" {
					clearContradictoryPartnerIndent(&rule, "FirstLineChars", "FirstLineTwips")
				}
			}
			if b.Parsed.LeftChars != "" {
				setIfHigherPrecedence(&rule, "LeftChars", b.Parsed.LeftChars, src)
				clearSupersededPartnerEvidence(&rule, "LeftChars", "LeftTwips")
				if b.Parsed.LeftChars == "0" {
					clearContradictoryPartnerIndent(&rule, "LeftChars", "LeftTwips")
				}
				if !isUserOrExplicitEvidence(rule.PropertyEvidence["FirstLineChars"]) {
					rule.FirstLineChars = ""
					rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{
						Value: "", State: "resolved", Source: "callout_left_indent:" + src,
					}
				}
				if !isUserOrExplicitEvidence(rule.PropertyEvidence["FirstLineTwips"]) {
					rule.FirstLineTwips = ""
					rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{
						Value: "", State: "resolved", Source: "callout_left_indent:" + src,
					}
				}
			}
			if b.Parsed.HangingChars != "" {
				setIfHigherPrecedence(&rule, "HangingChars", b.Parsed.HangingChars, src)
				clearSupersededPartnerEvidence(&rule, "HangingChars", "HangingTwips")
				if b.Parsed.HangingChars == "0" {
					clearContradictoryPartnerIndent(&rule, "HangingChars", "HangingTwips")
				}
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

// syncUniformTOCCalloutToExistingLevels 将全局通用目录规范气泡（不含单级限定词）的非缩进通用属性
// 同步到已有范例样本或已有样式定义的高阶目录级别（toc_2/toc_3/toc_entry_2/toc_entry_3），
// 不覆盖各级缩进，也不为完全无样本的缺失级别凭空创建条目。
func syncUniformTOCCalloutToExistingLevels(profile *Profile, bindings []CalloutRoleBinding, roleSamples map[string][]StyleRule) {
	if profile == nil || len(bindings) == 0 {
		return
	}
	if profile.Styles == nil {
		profile.Styles = map[string]StyleRule{}
	}
	targetKeys := []string{"toc_2", "toc_3", "toc_entry_2", "toc_entry_3"}
	for _, b := range bindings {
		if b.Role != "toc_entry" && b.Role != "toc_1" {
			continue
		}
		compact := strings.Join(strings.Fields(b.CalloutText), "")
		if !strings.Contains(compact, "目录") {
			continue
		}
		levelScoped := false
		for _, kw := range []string{"一级目录", "二级目录", "三级目录", "1级目录", "2级目录", "3级目录"} {
			if strings.Contains(compact, kw) {
				levelScoped = true
				break
			}
		}
		if levelScoped {
			continue
		}
		src := "callout_requirement:" + b.CalloutText
		for _, role := range targetKeys {
			_, inProfile := profile.Styles[role]
			if !inProfile && len(roleSamples[role]) == 0 {
				continue
			}
			rule := profile.Styles[role]
			if rule.Label == "" {
				rule.Label = role
			}
			if rule.PropertyEvidence == nil {
				rule.PropertyEvidence = map[string]PropertyEvidence{}
			}
			setIfHigherPrecedence(&rule, "FontEastAsia", b.Parsed.FontEastAsia, src)
			if b.Parsed.FontASCII != "" {
				setIfHigherPrecedence(&rule, "FontASCII", b.Parsed.FontASCII, src)
				setIfHigherPrecedence(&rule, "FontHAnsi", b.Parsed.FontASCII, src)
			}
			setIfHigherPrecedence(&rule, "FontSizeHalfPt", b.Parsed.FontSizeHalfPt, src)
			setIfHigherPrecedence(&rule, "ComplexSizeHalfPt", b.Parsed.FontSizeHalfPt, src)
			setIfHigherPrecedence(&rule, "Alignment", b.Parsed.Alignment, src)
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
	clearSupersededFontThemeEvidence(rule, fieldName)
}

func fontThemePartner(fieldName string) (string, bool) {
	switch fieldName {
	case "FontEastAsia":
		return "FontEastAsiaTheme", true
	case "FontASCII":
		return "FontASCIITheme", true
	case "FontHAnsi":
		return "FontHAnsiTheme", true
	case "FontCS":
		return "FontCSTheme", true
	default:
		return "", false
	}
}

// clearSupersededFontThemeEvidence 仅在具体字体字段已明确解析为非空且 resolved 时，
// 清除对应 Theme 字段上残留的未解析/混合幽灵阻塞（绝不放行具体字体本身未解决或带明确授权冲突的情况）。
func clearSupersededFontThemeEvidence(rule *StyleRule, fieldName string) {
	if rule == nil || rule.PropertyEvidence == nil {
		return
	}
	themeField, ok := fontThemePartner(fieldName)
	if !ok {
		return
	}
	rv := reflect.ValueOf(rule).Elem()
	concreteVal := strings.TrimSpace(rv.FieldByName(fieldName).String())
	concreteEv := rule.PropertyEvidence[fieldName]
	if concreteVal == "" || concreteEv.State != "resolved" {
		return
	}
	themeEv, hasThemeEv := rule.PropertyEvidence[themeField]
	if isUserOrExplicitEvidence(themeEv) {
		return
	}
	themeVal := strings.TrimSpace(rv.FieldByName(themeField).String())
	if hasThemeEv && (themeEv.Source == "unresolved_font_theme" || themeEv.State == "unresolved" || themeEv.State == "mixed") {
		if themeVal != "" {
			rv.FieldByName(themeField).SetString("")
		}
		rule.PropertyEvidence[themeField] = PropertyEvidence{
			State:  "unspecified",
			Source: "superseded_by_concrete_font",
		}
	}
}

func clearAllSupersededFontThemeEvidence(rule *StyleRule) {
	for _, fieldName := range []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS"} {
		clearSupersededFontThemeEvidence(rule, fieldName)
	}
}

func isBlockingPropertyEvidence(ev PropertyEvidence) bool {
	return ev.State == "conflict" || ev.State == "conflicting_samples" || ev.State == "mixed" ||
		(ev.State == "unresolved" && ev.Source != "" && ev.Source != "no_declaration") ||
		ev.Source == "invalid_or_missing_style"
}

// clearSupersededPartnerEvidence 仅当 partnerField 非学校明文且非用户审订证据时，
// 将因采样多源差异引起的伴随单位阻塞（如 *Twips）降级为 observed，由主单位（如 *Chars/*Lines）权威覆盖。
func clearSupersededPartnerEvidence(rule *StyleRule, primaryField, partnerField string) {
	if rule == nil || rule.PropertyEvidence == nil {
		return
	}
	partnerEv, ok := rule.PropertyEvidence[partnerField]
	if !ok {
		return
	}
	if strings.HasPrefix(partnerEv.Source, "user_reviewed_requirement:") || strings.HasPrefix(partnerEv.Source, "explicit_requirement:") {
		return
	}
	if !isBlockingPropertyEvidence(partnerEv) {
		return
	}
	rv := reflect.ValueOf(rule).Elem()
	f := rv.FieldByName(partnerField)
	if f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
		f.SetString("")
	}
	rule.PropertyEvidence[partnerField] = PropertyEvidence{
		State:  "observed",
		Source: "superseded_by_" + primaryField,
	}
}

// clearContradictoryPartnerIndent 当高优主单位明确为 "0"（例如批注要求顶格 FirstLineChars="0"）
// 而伴随 Twips 单位带有非权威的非零值（如采样残留 480）时，清零伴随单位并记为 superseded_by_<primaryField>。
func clearContradictoryPartnerIndent(rule *StyleRule, primaryField, partnerField string) {
	if rule == nil || rule.PropertyEvidence == nil {
		return
	}
	partnerEv := rule.PropertyEvidence[partnerField]
	if IsAuthoritativeRequirement(partnerEv) {
		return
	}
	rv := reflect.ValueOf(rule).Elem()
	f := rv.FieldByName(partnerField)
	if !f.IsValid() || !f.CanSet() || f.Kind() != reflect.String {
		return
	}
	cur := strings.TrimSpace(f.String())
	if cur == "" || cur == "0" {
		return
	}
	f.SetString("")
	rule.PropertyEvidence[partnerField] = PropertyEvidence{
		State:  "observed",
		Source: "superseded_by_" + primaryField,
	}
}

func refreshReviewRequiredFromEvidence(rule *StyleRule) {
	if rule == nil || len(rule.PropertyEvidence) == 0 {
		return
	}
	_, blocked := ExecutableStyle(*rule)
	rule.ReviewRequired = len(blocked) > 0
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

	optionalGeomFields := map[string]bool{
		"LeftTwips": true, "LeftChars": true, "RightTwips": true, "RightChars": true,
		"HangingTwips": true, "HangingChars": true, "BeforeTwips": true, "AfterTwips": true,
		"BeforeLines": true, "AfterLines": true,
	}

	for _, name := range combinationFields {
		curEv := rule.PropertyEvidence[name]
		curVal := v.FieldByName(name).String()
		// 已被高优主单位替代的伴随单位绝不被低优实例投票回写
		if strings.HasPrefix(curEv.Source, "superseded_by_") {
			continue
		}
		isOptionalGeom := optionalGeomFields[name]
		if isOptionalGeom && len(samples) >= 4 && !IsAuthoritativeRequirement(curEv) {
			nonZeroCnt := 0
			for _, s := range samples {
				sv := strings.TrimSpace(reflect.ValueOf(s).FieldByName(name).String())
				if sv != "" && sv != "0" {
					nonZeroCnt++
				}
			}
			// 绝大多数聚类样本（>=70%）均未声明该可选缩进/段距（或为 0），清除少数派脏值与残留冲突状态且禁止多数投票回写
			if nonZeroCnt*100 <= len(samples)*30 {
				if (curVal != "" && curVal != "0") || curEv.State == "conflicting_samples" || curEv.State == "unresolved" || curEv.State == "mixed" {
					v.FieldByName(name).SetString("")
					rule.PropertyEvidence[name] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
				}
				continue
			}
		}
		// 优先级 1 & 2（用户已确认、明文要求、批注框要求）已确定的属性绝不被实例投票覆盖
		if curEv.State == "resolved" && (IsAuthoritativeRequirement(curEv) || curVal != "") {
			continue
		}
		bestVal, bestCnt, validTotal := majorityStringField(samples, name)
		if bestVal == "" || validTotal == 0 || bestCnt*100 < validTotal*exemplarMajorityPercentThreshold {
			continue
		}
		// 对可选几何字段，要求至少 50% 的样本真实声明了该属性，防止 2/2 极端样本绑架全角色
		if isOptionalGeom && len(samples) >= 4 && validTotal*100 < len(samples)*50 {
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

	// 修复 incompatible_template_units 误杀主缩进：若首行缩进（body 等）或悬挂缩进（references 等）占多数且另一侧仅为少数派/0，则恢复主缩进
	recoverDominantIndentFromUnitConflict(rule, samples)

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
	if rule.Line == "" && !IsAuthoritativeRequirement(rule.PropertyEvidence["LineRule"]) {
		rule.LineRule = ""
		delete(rule.PropertyEvidence, "LineRule")
	}
	for _, pair := range []struct {
		chars string
		twips string
	}{
		{"FirstLineChars", "FirstLineTwips"},
		{"LeftChars", "LeftTwips"},
		{"RightChars", "RightTwips"},
		{"HangingChars", "HangingTwips"},
		{"BeforeLines", "BeforeTwips"},
		{"AfterLines", "AfterTwips"},
	} {
		charsVal := strings.TrimSpace(v.FieldByName(pair.chars).String())
		charsEv := rule.PropertyEvidence[pair.chars]
		twipsEv := rule.PropertyEvidence[pair.twips]
		twipsVal := strings.TrimSpace(v.FieldByName(pair.twips).String())
		if charsVal != "" && charsEv.State == "resolved" && twipsEv.State == "conflicting_samples" {
			v.FieldByName(pair.twips).SetString("")
			rule.PropertyEvidence[pair.twips] = PropertyEvidence{
				State:  "observed",
				Source: "superseded_by_" + pair.chars,
			}
		} else if charsVal == "0" && charsEv.State == "resolved" && IsAuthoritativeRequirement(charsEv) &&
			twipsVal != "" && twipsVal != "0" && !IsAuthoritativeRequirement(twipsEv) {
			v.FieldByName(pair.twips).SetString("")
			rule.PropertyEvidence[pair.twips] = PropertyEvidence{
				State:  "observed",
				Source: "superseded_by_" + pair.chars,
			}
		} else if pair.chars == "FirstLineChars" && charsVal != "" && charsEv.State == "resolved" &&
			twipsVal != "" && twipsVal != "0" && !IsAuthoritativeRequirement(twipsEv) {
			if cn, err1 := strconv.Atoi(charsVal); err1 == nil && cn > 0 {
				if tn, err2 := strconv.Atoi(twipsVal); err2 == nil && tn < cn*3/2 {
					v.FieldByName(pair.twips).SetString("")
					rule.PropertyEvidence[pair.twips] = PropertyEvidence{
						State:  "observed",
						Source: "superseded_by_" + pair.chars,
					}
				}
			}
		}
	}
	clearAllSupersededFontThemeEvidence(rule)
	if rule.FontSizeHalfPt != "" && rule.ComplexSizeHalfPt == "" && rule.PropertyEvidence["ComplexSizeHalfPt"].Source == "template_samples" {
		rule.PropertyEvidence["ComplexSizeHalfPt"] = PropertyEvidence{
			State:  "unspecified",
			Source: "no_declaration",
		}
	}

	// 消噪 1：全篇聚类样本均不包含复杂脚本文字（阿拉伯/希伯来等）时，清除无害的 FontCS / ComplexSizeHalfPt 噪声阻塞
	allCSUnused := len(samples) > 0
	for _, s := range samples {
		if len(s.RunStyles) == 0 || !ComplexScriptSlotDefinitelyUnused(s.RunStyles) {
			allCSUnused = false
			break
		}
	}
	if allCSUnused {
		for _, csField := range []string{"FontCS", "ComplexSizeHalfPt"} {
			ev := rule.PropertyEvidence[csField]
			if !IsAuthoritativeRequirement(ev) && (ev.State == "conflicting_samples" || ev.State == "unresolved" || ev.State == "mixed") && ev.Source == "template_samples" {
				v.FieldByName(csField).SetString("")
				rule.PropertyEvidence[csField] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			}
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

	// 消噪 3：分页布尔属性（KeepNext / KeepLines / WidowControl）多数派裁决；WidowControl 无共识时降噪为 unspecified
	for _, bName := range []string{"KeepNext", "KeepLines", "WidowControl"} {
		bEv := rule.PropertyEvidence[bName]
		if IsAuthoritativeRequirement(bEv) {
			continue
		}
		isSet := v.FieldByName(bName + "Set").Bool()
		isConflicted := bEv.State == "conflicting_samples" || bEv.State == "conflict" || bEv.State == "unresolved" || bEv.State == "mixed"
		if isSet && !isConflicted {
			continue
		}
		trueCnt, falseCnt := 0, 0
		for _, s := range samples {
			sv := reflect.ValueOf(s)
			if !sv.FieldByName(bName + "Set").Bool() {
				continue
			}
			if sv.FieldByName(bName).Bool() {
				trueCnt++
			} else {
				falseCnt++
			}
		}
		tot := trueCnt + falseCnt
		if tot > 0 {
			if trueCnt*100 >= tot*exemplarMajorityPercentThreshold {
				v.FieldByName(bName).SetBool(true)
				v.FieldByName(bName + "Set").SetBool(true)
				src := fmt.Sprintf("exemplar_majority:%d/%d", trueCnt, tot)
				rule.PropertyEvidence[bName] = PropertyEvidence{Value: "true", State: "resolved", Source: src}
				continue
			} else if falseCnt*100 >= tot*exemplarMajorityPercentThreshold {
				v.FieldByName(bName).SetBool(false)
				v.FieldByName(bName + "Set").SetBool(true)
				src := fmt.Sprintf("exemplar_majority:%d/%d", falseCnt, tot)
				rule.PropertyEvidence[bName] = PropertyEvidence{Value: "false", State: "resolved", Source: src}
				continue
			}
		}
		if bName == "WidowControl" && isConflicted {
			v.FieldByName(bName).SetBool(false)
			v.FieldByName(bName + "Set").SetBool(false)
			rule.PropertyEvidence[bName] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
		}
	}

	// 重新核算是否仍有核心阻塞属性，消除已由优先级与多数派解决的虚假 ReviewRequired
	_, blocked := ExecutableStyle(*rule)
	rule.ReviewRequired = len(blocked) > 0
	if !rule.ReviewRequired && rule.Confidence < 0.90 {
		rule.Confidence = 0.92
	}
}

func recoverDominantIndentFromUnitConflict(rule *StyleRule, samples []StyleRule) {
	if rule == nil || len(samples) == 0 {
		return
	}
	hasUnitConflict := false
	for _, f := range []string{"FirstLineChars", "FirstLineTwips", "HangingChars", "HangingTwips"} {
		if rule.PropertyEvidence[f].Source == "incompatible_template_units" {
			hasUnitConflict = true
			break
		}
	}
	if !hasUnitConflict {
		return
	}
	countNonZero := func(field string) (nonZero int, bestVal string, bestCnt int) {
		counts := map[string]int{}
		for _, s := range samples {
			sv := strings.TrimSpace(reflect.ValueOf(s).FieldByName(field).String())
			if sv == "" || sv == "0" {
				continue
			}
			nonZero++
			counts[sv]++
			if counts[sv] > bestCnt {
				bestCnt = counts[sv]
				bestVal = sv
			}
		}
		return
	}
	flcNZ, flcVal, flcCnt := countNonZero("FirstLineChars")
	fltNZ, fltVal, fltCnt := countNonZero("FirstLineTwips")
	hcNZ, hcVal, hcCnt := countNonZero("HangingChars")
	htNZ, htVal, htCnt := countNonZero("HangingTwips")

	v := reflect.ValueOf(rule).Elem()
	hangMinor := hcNZ*100 <= len(samples)*30 && htNZ*100 <= len(samples)*30
	firstMinor := flcNZ*100 <= len(samples)*30 && fltNZ*100 <= len(samples)*30

	if rule.Label != "references" && hangMinor {
		if flcNZ*100 >= len(samples)*50 && flcCnt*100 >= flcNZ*exemplarMajorityPercentThreshold {
			v.FieldByName("FirstLineChars").SetString(flcVal)
			rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{Value: flcVal, State: "resolved", Source: fmt.Sprintf("exemplar_majority:%d/%d", flcCnt, flcNZ)}
			v.FieldByName("FirstLineTwips").SetString("")
			rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{State: "observed", Source: "superseded_by_FirstLineChars"}
			v.FieldByName("HangingChars").SetString("")
			v.FieldByName("HangingTwips").SetString("")
			rule.PropertyEvidence["HangingChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			return
		}
		if fltNZ*100 >= len(samples)*50 && fltCnt*100 >= fltNZ*exemplarMajorityPercentThreshold {
			v.FieldByName("FirstLineTwips").SetString(fltVal)
			rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{Value: fltVal, State: "resolved", Source: fmt.Sprintf("exemplar_majority:%d/%d", fltCnt, fltNZ)}
			v.FieldByName("FirstLineChars").SetString("")
			rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			v.FieldByName("HangingChars").SetString("")
			v.FieldByName("HangingTwips").SetString("")
			rule.PropertyEvidence["HangingChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			return
		}
		// 若已有明确 resolved 的首行缩进（如 FirstLineTwips="480" 或 FirstLineChars="200"），且悬挂缩进仅为少数派，保留已解析首行缩进并清除冲突证据
		if rule.FirstLineTwips != "" && rule.PropertyEvidence["FirstLineTwips"].State == "resolved" {
			v.FieldByName("FirstLineChars").SetString("")
			rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			v.FieldByName("HangingChars").SetString("")
			v.FieldByName("HangingTwips").SetString("")
			rule.PropertyEvidence["HangingChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			return
		}
		if rule.FirstLineChars != "" && rule.PropertyEvidence["FirstLineChars"].State == "resolved" {
			v.FieldByName("FirstLineTwips").SetString("")
			rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{State: "observed", Source: "superseded_by_FirstLineChars"}
			v.FieldByName("HangingChars").SetString("")
			v.FieldByName("HangingTwips").SetString("")
			rule.PropertyEvidence["HangingChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			return
		}
	}
	if rule.Label == "references" && firstMinor {
		if hcNZ*100 >= len(samples)*50 && hcCnt*100 >= hcNZ*exemplarMajorityPercentThreshold {
			v.FieldByName("HangingChars").SetString(hcVal)
			rule.PropertyEvidence["HangingChars"] = PropertyEvidence{Value: hcVal, State: "resolved", Source: fmt.Sprintf("exemplar_majority:%d/%d", hcCnt, hcNZ)}
			v.FieldByName("HangingTwips").SetString("")
			rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "observed", Source: "superseded_by_HangingChars"}
			v.FieldByName("FirstLineChars").SetString("")
			v.FieldByName("FirstLineTwips").SetString("")
			rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			return
		}
		if htNZ*100 >= len(samples)*50 && htCnt*100 >= htNZ*exemplarMajorityPercentThreshold {
			v.FieldByName("HangingTwips").SetString(htVal)
			rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{Value: htVal, State: "resolved", Source: fmt.Sprintf("exemplar_majority:%d/%d", htCnt, htNZ)}
			v.FieldByName("HangingChars").SetString("")
			rule.PropertyEvidence["HangingChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			v.FieldByName("FirstLineChars").SetString("")
			v.FieldByName("FirstLineTwips").SetString("")
			rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
			rule.PropertyEvidence["FirstLineTwips"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
		}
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

func finalizeClusterRoleRefinements(profile *Profile, styleSet styleDefinitionSet, callouts []CalloutRoleBinding, rawParas []outerParagraphSpan) {
	if profile == nil || profile.Styles == nil {
		return
	}
	// 确定默认西文字体（优先 body，其次 docDefaults）
	defaultASCII := profile.Styles["body"].FontASCII
	if defaultASCII == "" {
		defaultASCII = styleSet.DocDefaults.FontASCII
	}
	// 居中标题/题注角色清除残留首行缩进，确保真正居中对称
	centeredRoles := map[string]bool{
		"heading_1": true, "body_start": true,
		"abstract_cn": true, "abstract_title": true,
		"abstract_en": true, "abstract_en_title": true,
		"toc_title": true, "references_title": true, "acknowledgements_title": true,
		"table_caption": true, "figure_caption": true,
	}
	for role, rule := range profile.Styles {
		if rule.PropertyEvidence == nil {
			rule.PropertyEvidence = map[string]PropertyEvidence{}
		}
		changed := false
		// 0. 将中文口语“三级标题右缩进两个字符”产生的 RightChars 规范化为 OOXML 左缩进 LeftChars（非右对齐标题）
		if (role == "heading_2" || role == "heading_3" || role == "heading_4") && rule.Alignment != "right" && (rule.RightChars != "" || rule.RightTwips != "") {
			if rule.LeftChars == "" && rule.RightChars != "" {
				rule.LeftChars = rule.RightChars
				rule.PropertyEvidence["LeftChars"] = PropertyEvidence{
					Value: rule.LeftChars, State: "resolved", Source: "colloquial_right_indent_as_left",
				}
			}
			rule.RightChars = ""
			rule.RightTwips = ""
			delete(rule.PropertyEvidence, "RightChars")
			delete(rule.PropertyEvidence, "RightTwips")
			changed = true
		}
		// 1. 左缩进（如“三级标题右缩进两个字符”）优先生效时移除样本残留首行缩进
		if rule.LeftChars != "" && !isUserOrExplicitEvidence(rule.PropertyEvidence["FirstLineChars"]) && (rule.FirstLineChars != "" || rule.FirstLineTwips != "") {
			rule.FirstLineChars = ""
			rule.FirstLineTwips = ""
			delete(rule.PropertyEvidence, "FirstLineChars")
			delete(rule.PropertyEvidence, "FirstLineTwips")
			changed = true
		}
		// 2. 居中标题/题注清理虚假首行缩进，设为 0 保证输出段居中不被偏移
		if centeredRoles[role] && rule.Alignment == "center" && !isUserOrExplicitEvidence(rule.PropertyEvidence["FirstLineChars"]) && (rule.FirstLineChars != "" || rule.FirstLineTwips != "") {
			rule.FirstLineChars = "0"
			rule.FirstLineTwips = ""
			rule.PropertyEvidence["FirstLineChars"] = PropertyEvidence{
				Value: "0", State: "resolved", Source: "superseded_by_center_alignment",
			}
			delete(rule.PropertyEvidence, "FirstLineTwips")
			changed = true
		}
		// 3. 补全未声明但有明确模板默认西文字体的角色
		if defaultASCII != "" && rule.FontEastAsia != "" && rule.FontASCII == "" && rule.PropertyEvidence["FontASCII"].State != "conflicting_samples" {
			rule.FontASCII = defaultASCII
			rule.FontHAnsi = defaultASCII
			rule.PropertyEvidence["FontASCII"] = PropertyEvidence{
				Value: defaultASCII, State: "resolved", Source: "template_default_latin",
			}
			rule.PropertyEvidence["FontHAnsi"] = PropertyEvidence{
				Value: defaultASCII, State: "resolved", Source: "template_default_latin",
			}
			clearSupersededFontThemeEvidence(&rule, "FontASCII")
			clearSupersededFontThemeEvidence(&rule, "FontHAnsi")
			changed = true
		}
		clearAllSupersededFontThemeEvidence(&rule)
		if changed {
			profile.Styles[role] = rule
		}
	}

	// 4. 参考文献若批注明确“参考文献顶格,序号后空一个字”（且无用户显式缩进覆盖），采用标准首行顶格 + 悬挂2字符
	guideCompactAll := strings.Builder{}
	for _, rp := range rawParas {
		h, cs := ExtractParagraphHostAndCallouts(rp.raw)
		guideCompactAll.WriteString(strings.Join(strings.Fields(h+" "+strings.Join(cs, " ")), ""))
		guideCompactAll.WriteByte('\n')
	}
	guideAll := guideCompactAll.String()

	if refRule, ok := profile.Styles["references"]; ok {
		if !isUserOrExplicitEvidence(refRule.PropertyEvidence["FirstLineChars"]) && refRule.HangingChars == "" {
			hasSpaceAfterNumCallout := false
			for _, b := range callouts {
				if b.Role == "references" && (b.Parsed.HeadingNumberSpaceOne || strings.Contains(strings.ReplaceAll(b.CalloutText, " ", ""), "悬挂")) {
					hasSpaceAfterNumCallout = true
					break
				}
			}
			if !hasSpaceAfterNumCallout && (strings.Contains(guideAll, "文献顶格") || strings.Contains(guideAll, "参考文献顶格")) &&
				(strings.Contains(guideAll, "空一个字符") || strings.Contains(guideAll, "空1个字符")) {
				hasSpaceAfterNumCallout = true
			}
			if hasSpaceAfterNumCallout {
				clearPropAndEvidence(&refRule, "FirstLineChars", "FirstLineTwips")
				setResolvedProp(&refRule, "LeftTwips", "420", "callout_reference_hanging")
				setResolvedProp(&refRule, "HangingChars", "200", "callout_reference_hanging")
				setResolvedProp(&refRule, "HangingTwips", "420", "callout_reference_hanging")
				profile.Styles["references"] = refRule
			}
		}
		if refRule2 := profile.Styles["references"]; strings.Contains(strings.ToLower(guideAll), "外文文献用timesnewroman") && refRule2.FontASCII != "Times New Roman" {
			setResolvedProp(&refRule2, "FontASCII", "Times New Roman", "guide_foreign_reference_font")
			setResolvedProp(&refRule2, "FontHAnsi", "Times New Roman", "guide_foreign_reference_font")
			profile.Styles["references"] = refRule2
		}
	}

	// 4.5 确保正文/摘要正文/致谢内容/参考文献/图表不被模板指导标题或封面表格误污染
	if strings.Contains(guideAll, "宋体小四号") && (strings.Contains(guideAll, "首行缩进两") || strings.Contains(guideAll, "首行缩进2")) {
		for _, rKey := range []string{"body", "abstract_body", "acknowledgements"} {
			sr, ok := profile.Styles[rKey]
			if !ok {
				continue
			}
			if sr.PropertyEvidence == nil {
				sr.PropertyEvidence = map[string]PropertyEvidence{}
			}
			if !strings.HasPrefix(sr.PropertyEvidence["Bold"].Source, "user_reviewed_requirement:") && !strings.Contains(guideAll, "正文加粗") {
				sr.Bold, sr.BoldSet, sr.BoldEvidence = false, true, "guide_nonbold_prose_guard"
				sr.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_nonbold_prose_guard"}
			}
			if rKey == "body" && !strings.Contains(guideAll, "正文段前") && (sr.BeforeLines != "" || sr.AfterLines != "" || sr.BeforeTwips != "" || sr.AfterTwips != "") {
				clearPropAndEvidence(&sr, "BeforeLines", "AfterLines")
				setResolvedProp(&sr, "BeforeTwips", "0", "guide_nonbold_prose_guard")
				setResolvedProp(&sr, "AfterTwips", "0", "guide_nonbold_prose_guard")
			}
			profile.Styles[rKey] = sr
		}
		if strings.Contains(guideAll, "摘要内容：宋体") || strings.Contains(guideAll, "摘要内容:宋体") {
			if absCN, ok := profile.Styles["abstract_body"]; ok {
				if absCN.PropertyEvidence == nil {
					absCN.PropertyEvidence = map[string]PropertyEvidence{}
				}
				if !isUserOrExplicitEvidence(absCN.PropertyEvidence["FontEastAsia"]) {
					setResolvedProp(&absCN, "FontEastAsia", "宋体", "guide_abstract_body_rule")
				}
				if !isUserOrExplicitEvidence(absCN.PropertyEvidence["FontSizeHalfPt"]) {
					setResolvedProp(&absCN, "FontSizeHalfPt", "24", "guide_abstract_body_rule")
					setResolvedProp(&absCN, "ComplexSizeHalfPt", "24", "guide_abstract_body_rule")
				}
				if !strings.HasPrefix(absCN.PropertyEvidence["Bold"].Source, "user_reviewed_requirement:") {
					absCN.Bold, absCN.BoldSet, absCN.BoldEvidence = false, true, "guide_abstract_body_rule"
					absCN.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_abstract_body_rule"}
				}
				profile.Styles["abstract_body"] = absCN
			}
		}
		lowerGuideAll := strings.ToLower(guideAll)
		if strings.Contains(lowerGuideAll, "英文摘要内容") && strings.Contains(lowerGuideAll, "timesnewroman") {
			if ae, ok := profile.Styles["abstract_en_body"]; ok {
				if ae.PropertyEvidence == nil {
					ae.PropertyEvidence = map[string]PropertyEvidence{}
				}
				if ae.FontASCII == "" || strings.EqualFold(ae.FontASCII, "宋体") {
					setResolvedProp(&ae, "FontASCII", "Times New Roman", "guide_abstract_en_body_rule")
					setResolvedProp(&ae, "FontHAnsi", "Times New Roman", "guide_abstract_en_body_rule")
				}
				if ae.FontSizeHalfPt == "" {
					setResolvedProp(&ae, "FontSizeHalfPt", "24", "guide_abstract_en_body_rule")
					setResolvedProp(&ae, "ComplexSizeHalfPt", "24", "guide_abstract_en_body_rule")
				}
				if !strings.HasPrefix(ae.PropertyEvidence["Bold"].Source, "user_reviewed_requirement:") {
					ae.Bold, ae.BoldSet, ae.BoldEvidence = false, true, "guide_abstract_en_body_rule"
					ae.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_abstract_en_body_rule"}
				}
				profile.Styles["abstract_en_body"] = ae
			}
		}
		if kw, ok := profile.Styles["keywords_cn"]; ok && strings.Contains(guideAll, "“关键词：”用黑体小三号加粗") {
			if kw.PropertyEvidence == nil {
				kw.PropertyEvidence = map[string]PropertyEvidence{}
			}
			setResolvedProp(&kw, "FontEastAsia", "黑体", "guide_keywords_cn_rule")
			setResolvedProp(&kw, "FontSizeHalfPt", "30", "guide_keywords_cn_rule")
			setResolvedProp(&kw, "ComplexSizeHalfPt", "30", "guide_keywords_cn_rule")
			kw.Bold, kw.BoldSet, kw.BoldEvidence = true, true, "guide_keywords_cn_rule"
			kw.PropertyEvidence["Bold"] = PropertyEvidence{Value: "true", State: "resolved", Source: "guide_keywords_cn_rule"}
			profile.Styles["keywords_cn"] = kw
		}
		if strings.Contains(guideAll, "致谢内容") && strings.Contains(guideAll, "五号") {
			ack := profile.Styles["acknowledgements"]
			if ack.Label == "" {
				ack.Label = "acknowledgements"
			}
			if ack.PropertyEvidence == nil {
				ack.PropertyEvidence = map[string]PropertyEvidence{}
			}
			clearPropAndEvidence(&ack, "BeforeLines", "AfterLines")
			setResolvedProp(&ack, "BeforeTwips", "0", "guide_acknowledgements_rule")
			setResolvedProp(&ack, "AfterTwips", "0", "guide_acknowledgements_rule")
			if !isUserOrExplicitEvidence(ack.PropertyEvidence["FontEastAsia"]) {
				setResolvedProp(&ack, "FontEastAsia", "宋体", "guide_acknowledgements_rule")
			}
			if !isUserOrExplicitEvidence(ack.PropertyEvidence["FontASCII"]) {
				setResolvedProp(&ack, "FontASCII", "Times New Roman", "guide_acknowledgements_rule")
				setResolvedProp(&ack, "FontHAnsi", "Times New Roman", "guide_acknowledgements_rule")
				setResolvedProp(&ack, "FontCS", "Times New Roman", "guide_acknowledgements_rule")
			}
			if !isUserOrExplicitEvidence(ack.PropertyEvidence["FontSizeHalfPt"]) {
				setResolvedProp(&ack, "FontSizeHalfPt", "21", "guide_acknowledgements_rule")
				setResolvedProp(&ack, "ComplexSizeHalfPt", "21", "guide_acknowledgements_rule")
			}
			setResolvedProp(&ack, "FirstLineChars", "200", "guide_acknowledgements_rule")
			setResolvedProp(&ack, "FirstLineTwips", "420", "guide_acknowledgements_rule")
			if !isUserOrExplicitEvidence(ack.PropertyEvidence["Line"]) {
				setResolvedProp(&ack, "Line", "360", "guide_acknowledgements_rule")
				setResolvedProp(&ack, "LineRule", "auto", "guide_acknowledgements_rule")
			}
			if !isUserOrExplicitEvidence(ack.PropertyEvidence["Alignment"]) {
				setResolvedProp(&ack, "Alignment", "both", "guide_acknowledgements_rule")
			}
			if !strings.HasPrefix(ack.PropertyEvidence["Bold"].Source, "user_reviewed_requirement:") {
				ack.Bold, ack.BoldSet, ack.BoldEvidence = false, true, "guide_acknowledgements_rule"
				ack.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_acknowledgements_rule"}
			}
			if ack.Confidence < 0.90 {
				ack.Confidence = 0.95
			}
			profile.Styles["acknowledgements"] = ack
			ackBody := ack
			ackBody.Label = "acknowledgements_body"
			profile.Styles["acknowledgements_body"] = ackBody
		}
		if strings.Contains(guideAll, "参考文献标题") && (strings.Contains(guideAll, "段后2行") || strings.Contains(guideAll, "段后两行")) {
			rt := profile.Styles["references_title"]
			if rt.Label == "" {
				rt.Label = "references_title"
			}
			if rt.PropertyEvidence == nil {
				rt.PropertyEvidence = map[string]PropertyEvidence{}
			}
			clearPropAndEvidence(&rt, "BeforeLines")
			setResolvedProp(&rt, "FontEastAsia", "黑体", "guide_references_title_rule")
			setResolvedProp(&rt, "FontASCII", "黑体", "guide_references_title_rule")
			setResolvedProp(&rt, "FontHAnsi", "黑体", "guide_references_title_rule")
			setResolvedProp(&rt, "FontSizeHalfPt", "30", "guide_references_title_rule")
			setResolvedProp(&rt, "ComplexSizeHalfPt", "30", "guide_references_title_rule")
			rt.Bold, rt.BoldSet, rt.BoldEvidence = true, true, "guide_references_title_rule"
			rt.PropertyEvidence["Bold"] = PropertyEvidence{Value: "true", State: "resolved", Source: "guide_references_title_rule"}
			setResolvedProp(&rt, "Alignment", "center", "guide_references_title_rule")
			setResolvedProp(&rt, "BeforeTwips", "0", "guide_references_title_rule")
			setResolvedProp(&rt, "AfterTwips", "624", "guide_references_title_rule")
			setResolvedProp(&rt, "AfterLines", "200", "guide_references_title_rule")
			setResolvedProp(&rt, "FirstLineChars", "0", "guide_references_title_rule")
			setResolvedProp(&rt, "FirstLineTwips", "0", "guide_references_title_rule")
			profile.Styles["references_title"] = rt
		}
		if (strings.Contains(guideAll, "文献顶格") || strings.Contains(guideAll, "参考文献顶格")) && strings.Contains(guideAll, "五号") {
			rf := profile.Styles["references"]
			if rf.Label == "" {
				rf.Label = "references"
			}
			if rf.PropertyEvidence == nil {
				rf.PropertyEvidence = map[string]PropertyEvidence{}
			}
			clearPropAndEvidence(&rf, "BeforeLines", "AfterLines")
			setResolvedProp(&rf, "BeforeTwips", "0", "guide_references_rule")
			setResolvedProp(&rf, "AfterTwips", "0", "guide_references_rule")
			setResolvedProp(&rf, "FontEastAsia", "宋体", "guide_references_rule")
			setResolvedProp(&rf, "FontASCII", "Times New Roman", "guide_references_rule")
			setResolvedProp(&rf, "FontHAnsi", "Times New Roman", "guide_references_rule")
			setResolvedProp(&rf, "FontCS", "Times New Roman", "guide_references_rule")
			setResolvedProp(&rf, "FontSizeHalfPt", "21", "guide_references_rule")
			setResolvedProp(&rf, "ComplexSizeHalfPt", "21", "guide_references_rule")
			setResolvedProp(&rf, "Line", "360", "guide_references_rule")
			setResolvedProp(&rf, "LineRule", "auto", "guide_references_rule")
			rf.Bold, rf.BoldSet, rf.BoldEvidence = false, true, "guide_references_rule"
			rf.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_references_rule"}
			profile.Styles["references"] = rf
		}
		if strings.Contains(guideAll, "表头及内容均使用宋体") || (strings.Contains(guideAll, "表格") && strings.Contains(guideAll, "五号")) {
			tb := profile.Styles["table_body"]
			if tb.Label == "" {
				tb.Label = "table_body"
			}
			if tb.PropertyEvidence == nil {
				tb.PropertyEvidence = map[string]PropertyEvidence{}
			}
			clearPropAndEvidence(&tb, "BeforeLines", "AfterLines")
			setResolvedProp(&tb, "FontEastAsia", "宋体", "guide_table_body_rule")
			setResolvedProp(&tb, "FontASCII", "Times New Roman", "guide_table_body_rule")
			setResolvedProp(&tb, "FontHAnsi", "Times New Roman", "guide_table_body_rule")
			setResolvedProp(&tb, "FontCS", "Times New Roman", "guide_table_body_rule")
			setResolvedProp(&tb, "FontSizeHalfPt", "21", "guide_table_body_rule")
			setResolvedProp(&tb, "ComplexSizeHalfPt", "21", "guide_table_body_rule")
			tb.Bold, tb.BoldSet, tb.BoldEvidence = false, true, "guide_table_body_rule"
			tb.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_table_body_rule"}
			setResolvedProp(&tb, "Alignment", "center", "guide_table_body_rule")
			setResolvedProp(&tb, "Line", "240", "guide_table_body_rule")
			setResolvedProp(&tb, "LineRule", "auto", "guide_table_body_rule")
			setResolvedProp(&tb, "BeforeTwips", "0", "guide_table_body_rule")
			setResolvedProp(&tb, "AfterTwips", "0", "guide_table_body_rule")
			setResolvedProp(&tb, "FirstLineChars", "0", "guide_table_body_rule")
			setResolvedProp(&tb, "FirstLineTwips", "0", "guide_table_body_rule")
			profile.Styles["table_body"] = tb
			if th, hasTH := profile.Styles["table_header"]; hasTH {
				if th.Label == "" {
					th.Label = "table_header"
				}
				if th.PropertyEvidence == nil {
					th.PropertyEvidence = map[string]PropertyEvidence{}
				}
				// 表头首行继承表体宋体/Times New Roman/五号等明文规范，但严格保留范例表头行自己采样出的 Bold/BoldSet 特征
				clearPropAndEvidence(&th, "BeforeLines", "AfterLines")
				setResolvedProp(&th, "FontEastAsia", tb.FontEastAsia, "guide_table_header_rule")
				setResolvedProp(&th, "FontASCII", tb.FontASCII, "guide_table_header_rule")
				setResolvedProp(&th, "FontHAnsi", tb.FontHAnsi, "guide_table_header_rule")
				setResolvedProp(&th, "FontCS", tb.FontCS, "guide_table_header_rule")
				setResolvedProp(&th, "FontSizeHalfPt", tb.FontSizeHalfPt, "guide_table_header_rule")
				setResolvedProp(&th, "ComplexSizeHalfPt", tb.ComplexSizeHalfPt, "guide_table_header_rule")
				if th.Alignment == "" {
					setResolvedProp(&th, "Alignment", tb.Alignment, "guide_table_header_rule")
				}
				setResolvedProp(&th, "Line", tb.Line, "guide_table_header_rule")
				setResolvedProp(&th, "LineRule", tb.LineRule, "guide_table_header_rule")
				setResolvedProp(&th, "BeforeTwips", "0", "guide_table_header_rule")
				setResolvedProp(&th, "AfterTwips", "0", "guide_table_header_rule")
				setResolvedProp(&th, "FirstLineChars", "0", "guide_table_header_rule")
				setResolvedProp(&th, "FirstLineTwips", "0", "guide_table_header_rule")
				profile.Styles["table_header"] = th
			}
		}
		if strings.Contains(guideAll, "表头在表格上方") && strings.Contains(guideAll, "五号") {
			tc := profile.Styles["table_caption"]
			if tc.Label == "" {
				tc.Label = "table_caption"
			}
			if tc.PropertyEvidence == nil {
				tc.PropertyEvidence = map[string]PropertyEvidence{}
			}
			clearPropAndEvidence(&tc, "BeforeTwips", "AfterLines")
			setResolvedProp(&tc, "FontEastAsia", "宋体", "guide_table_caption_rule")
			setResolvedProp(&tc, "FontASCII", "Times New Roman", "guide_table_caption_rule")
			setResolvedProp(&tc, "FontHAnsi", "Times New Roman", "guide_table_caption_rule")
			setResolvedProp(&tc, "FontCS", "Times New Roman", "guide_table_caption_rule")
			setResolvedProp(&tc, "FontSizeHalfPt", "21", "guide_table_caption_rule")
			setResolvedProp(&tc, "ComplexSizeHalfPt", "21", "guide_table_caption_rule")
			tc.Bold, tc.BoldSet, tc.BoldEvidence = false, true, "guide_table_caption_rule"
			tc.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "guide_table_caption_rule"}
			setResolvedProp(&tc, "Alignment", "center", "guide_table_caption_rule")
			setResolvedProp(&tc, "BeforeLines", "100", "guide_table_caption_rule")
			setResolvedProp(&tc, "AfterTwips", "0", "guide_table_caption_rule")
			setResolvedProp(&tc, "FirstLineChars", "0", "guide_table_caption_rule")
			setResolvedProp(&tc, "FirstLineTwips", "0", "guide_table_caption_rule")
			profile.Styles["table_caption"] = tc
		}
	}
	if strings.Contains(guideAll, "不设置段前段后空行") {
		const spacingIndentSrc = "guide_heading_spacing_and_indent_rule"
		for _, hKey := range []string{"heading_2", "heading_3", "heading_4"} {
			if hr, ok := profile.Styles[hKey]; ok {
				if hr.PropertyEvidence == nil {
					hr.PropertyEvidence = map[string]PropertyEvidence{}
				}
				if !isUserOrExplicitEvidence(hr.PropertyEvidence["BeforeLines"]) && !isUserOrExplicitEvidence(hr.PropertyEvidence["BeforeTwips"]) {
					clearPropAndEvidence(&hr, "BeforeLines")
					setResolvedProp(&hr, "BeforeTwips", "0", spacingIndentSrc)
				}
				if !isUserOrExplicitEvidence(hr.PropertyEvidence["AfterLines"]) && !isUserOrExplicitEvidence(hr.PropertyEvidence["AfterTwips"]) {
					clearPropAndEvidence(&hr, "AfterLines")
					setResolvedProp(&hr, "AfterTwips", "0", spacingIndentSrc)
				}
				if hKey == "heading_2" || hKey == "heading_3" {
					if strings.Contains(guideAll, "二级标题：顶格") && hKey == "heading_2" {
						if !isUserOrExplicitEvidence(hr.PropertyEvidence["Alignment"]) {
							setResolvedProp(&hr, "Alignment", "left", spacingIndentSrc)
						}
						if !isUserOrExplicitEvidence(hr.PropertyEvidence["FirstLineChars"]) && !isUserOrExplicitEvidence(hr.PropertyEvidence["LeftChars"]) {
							clearPropAndEvidence(&hr, "LeftChars", "LeftTwips", "FirstLineTwips")
							setResolvedProp(&hr, "FirstLineChars", "0", spacingIndentSrc)
						}
					}
					if strings.Contains(guideAll, "三级标题：顶格") && hKey == "heading_3" {
						if !isUserOrExplicitEvidence(hr.PropertyEvidence["Alignment"]) {
							setResolvedProp(&hr, "Alignment", "left", spacingIndentSrc)
						}
						if !isUserOrExplicitEvidence(hr.PropertyEvidence["FirstLineChars"]) && !isUserOrExplicitEvidence(hr.PropertyEvidence["LeftChars"]) {
							clearPropAndEvidence(&hr, "LeftChars", "LeftTwips", "FirstLineTwips")
							setResolvedProp(&hr, "FirstLineChars", "0", spacingIndentSrc)
						}
					}
				}
				profile.Styles[hKey] = hr
			}
		}
	}

	// 5. 当关键词前缀使用黑体或加粗区分时，确保 keywords_cn_body / keywords_en_body 对应常规正文样式
	if profile.RulePack.KeywordsPrefixBold {
		if _, hasCNBody := profile.Styles["keywords_cn_body"]; !hasCNBody {
			if kwCN, ok := profile.Styles["keywords_cn"]; ok {
				bodyBase := profile.Styles["abstract_body"]
				if bodyBase.FontEastAsia == "" {
					bodyBase = profile.Styles["body"]
				}
				cnBody := kwCN
				cnBody.Label = "keywords_cn_body"
				if cnBody.PropertyEvidence == nil {
					cnBody.PropertyEvidence = map[string]PropertyEvidence{}
				}
				eastAsia := "宋体"
				if bodyBase.FontEastAsia != "" {
					eastAsia = bodyBase.FontEastAsia
				}
				setResolvedProp(&cnBody, "FontEastAsia", eastAsia, "derived_keyword_body")
				if bodyBase.FontASCII != "" {
					setResolvedProp(&cnBody, "FontASCII", bodyBase.FontASCII, "derived_keyword_body")
					setResolvedProp(&cnBody, "FontHAnsi", bodyBase.FontASCII, "derived_keyword_body")
				}
				cnBody.Bold, cnBody.BoldSet = false, true
				cnBody.BoldEvidence = "derived_from_keyword_body"
				cnBody.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "derived_keyword_body"}
				setResolvedProp(&cnBody, "Alignment", "left", "derived_keyword_body")
				clearPropAndEvidence(&cnBody, "FirstLineTwips")
				setResolvedProp(&cnBody, "FirstLineChars", "0", "derived_keyword_body")
				profile.Styles["keywords_cn_body"] = cnBody
			}
		}
		if _, hasENBody := profile.Styles["keywords_en_body"]; !hasENBody {
			if kwEN, ok := profile.Styles["keywords_en"]; ok {
				bodyBase := profile.Styles["abstract_en_body"]
				if bodyBase.FontASCII == "" {
					bodyBase = profile.Styles["body"]
				}
				enBody := kwEN
				enBody.Label = "keywords_en_body"
				if enBody.PropertyEvidence == nil {
					enBody.PropertyEvidence = map[string]PropertyEvidence{}
				}
				asciiFont := "Times New Roman"
				if bodyBase.FontASCII != "" {
					asciiFont = bodyBase.FontASCII
				}
				setResolvedProp(&enBody, "FontASCII", asciiFont, "derived_keyword_body")
				setResolvedProp(&enBody, "FontHAnsi", asciiFont, "derived_keyword_body")
				enBody.Bold, enBody.BoldSet = false, true
				enBody.BoldEvidence = "derived_from_keyword_body"
				enBody.PropertyEvidence["Bold"] = PropertyEvidence{Value: "false", State: "resolved", Source: "derived_keyword_body"}
				setResolvedProp(&enBody, "Alignment", "left", "derived_keyword_body")
				clearPropAndEvidence(&enBody, "FirstLineTwips")
				setResolvedProp(&enBody, "FirstLineChars", "0", "derived_keyword_body")
				profile.Styles["keywords_en_body"] = enBody
			}
		}
	}

	// 6. 目录阶梯缩进（如“依次右缩进两个字符”）：确保一级顶格（0）、二级缩进 step（200）、三级缩进 2*step（400）
	stepChars := ""
	for _, b := range callouts {
		if b.Parsed.RightIndentStepChars != "" && (strings.HasPrefix(b.Role, "toc") || strings.Contains(strings.ReplaceAll(b.CalloutText, " ", ""), "目录")) {
			stepChars = b.Parsed.RightIndentStepChars
			break
		}
	}
	t1, hasT1 := profile.Styles["toc_1"]
	t2 := profile.Styles["toc_2"]
	if hasT1 && (stepChars != "" || t1.RightChars != "" || (t1.LeftChars != "" && t1.LeftChars == t2.LeftChars)) {
		stepVal := 200
		if v, err := strconv.Atoi(stepChars); err == nil && v > 0 {
			stepVal = v
		}
		for _, item := range []struct {
			key string
			val string
		}{
			{"toc_1", "0"}, {"toc_entry", "0"},
			{"toc_2", strconv.Itoa(stepVal)}, {"toc_entry_2", strconv.Itoa(stepVal)},
			{"toc_3", strconv.Itoa(stepVal * 2)}, {"toc_entry_3", strconv.Itoa(stepVal * 2)},
		} {
			r, ok := profile.Styles[item.key]
			if !ok {
				continue
			}
			r.LeftChars = item.val
			r.LeftTwips = ""
			r.RightChars = ""
			r.RightTwips = ""
			r.FirstLineChars = ""
			r.FirstLineTwips = ""
			if r.PropertyEvidence == nil {
				r.PropertyEvidence = map[string]PropertyEvidence{}
			}
			r.PropertyEvidence["LeftChars"] = PropertyEvidence{Value: item.val, State: "resolved", Source: "toc_stepped_indent"}
			clearSupersededPartnerEvidence(&r, "LeftChars", "LeftTwips")
			delete(r.PropertyEvidence, "RightChars")
			delete(r.PropertyEvidence, "RightTwips")
			delete(r.PropertyEvidence, "FirstLineChars")
			delete(r.PropertyEvidence, "FirstLineTwips")
			refreshReviewRequiredFromEvidence(&r)
			profile.Styles[item.key] = r
		}
	}
	for _, tocKey := range []string{"toc_1", "toc_2", "toc_3", "toc_entry", "toc_entry_2", "toc_entry_3"} {
		r, ok := profile.Styles[tocKey]
		if !ok {
			continue
		}
		alignEv := r.PropertyEvidence["Alignment"]
		isManualDistributedLeader := r.Alignment == "" &&
			alignEv.State == "unresolved" &&
			alignEv.Value == "distribute" &&
			strings.HasPrefix(alignEv.Source, "manual_toc_representation:")
		if r.Alignment == "distribute" || r.Alignment == "center" || isManualDistributedLeader {
			r.Alignment = "both"
			r.PropertyEvidence = maps.Clone(r.PropertyEvidence)
			if r.PropertyEvidence == nil {
				r.PropertyEvidence = map[string]PropertyEvidence{}
			}
			r.PropertyEvidence["Alignment"] = PropertyEvidence{Value: "both", State: "resolved", Source: "native_toc_tab_alignment"}
			profile.Styles[tocKey] = r
		}
	}
	reconcileClusterReviewFlags(profile.Styles)
}

func setResolvedProp(rule *StyleRule, fieldName, val, source string) {
	if rule == nil {
		return
	}
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	rv := reflect.ValueOf(rule).Elem()
	f := rv.FieldByName(fieldName)
	if f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
		f.SetString(val)
	}
	rule.PropertyEvidence[fieldName] = PropertyEvidence{
		Value:  val,
		State:  "resolved",
		Source: source,
	}
	clearSupersededFontThemeEvidence(rule, fieldName)
}

func clearPropAndEvidence(rule *StyleRule, fields ...string) {
	if rule == nil {
		return
	}
	rv := reflect.ValueOf(rule).Elem()
	for _, fieldName := range fields {
		f := rv.FieldByName(fieldName)
		if f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
			f.SetString("")
		}
		if rule.PropertyEvidence != nil {
			delete(rule.PropertyEvidence, fieldName)
		}
	}
}

// reconcileClusterReviewFlags 清理已由具体字体覆盖的 Theme 幽灵阻塞，
// 并在规则具备 PropertyEvidence 时严格依据 ExecutableStyle 刷新 ReviewRequired，
// 消除字段已全部确定但 ReviewRequired 仍残留 true（或遗漏刷新）的失步问题；
// 对无 PropertyEvidence 的遗留规则，保留其既有 ReviewRequired=true 防护。
func ruleHasAnyComplexScriptSample(rule StyleRule) bool {
	isCS := func(r rune) bool {
		return (r >= 0x0590 && r <= 0x07FF) ||
			(r >= 0x0900 && r <= 0x0D7F) ||
			(r >= 0xFB50 && r <= 0xFDFF) ||
			(r >= 0xFE70 && r <= 0xFEFF)
	}
	for _, run := range rule.RunStyles {
		for _, r := range run.Text {
			if isCS(r) {
				return true
			}
		}
	}
	for _, src := range rule.Sources {
		for _, r := range src.Text {
			if isCS(r) {
				return true
			}
		}
	}
	return false
}

func reconcileClusterReviewFlags(styles map[string]StyleRule) {
	for role, rule := range styles {
		if role != "cover" && role != "cover_date" {
			v := reflect.ValueOf(&rule).Elem()
			// 全角色终态消噪：无实际复杂脚本文字样本时，清理仅由 template_samples 引起的 FontCS / ComplexSizeHalfPt 噪声阻塞
			if !ruleHasAnyComplexScriptSample(rule) {
				for _, csField := range []string{"FontCS", "ComplexSizeHalfPt"} {
					ev := rule.PropertyEvidence[csField]
					if !IsAuthoritativeRequirement(ev) &&
						(ev.State == "conflicting_samples" || ev.State == "unresolved" || ev.State == "mixed") &&
						ev.Source == "template_samples" {
						v.FieldByName(csField).SetString("")
						rule.PropertyEvidence[csField] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
						if csField == "FontCS" {
							rule.FontCSTheme = ""
							rule.PropertyEvidence["FontCSTheme"] = PropertyEvidence{State: "unspecified", Source: "no_declaration"}
						}
					}
				}
			}
		}
		clearAllSupersededFontThemeEvidence(&rule)
		refreshReviewRequiredFromEvidence(&rule)
		styles[role] = rule
	}
}

func detectDynamicChapterHeaderFromParts(profile *Profile, headers []templatePart) {
	if profile == nil || len(headers) == 0 {
		return
	}
	// 1. 即使只有单份页眉部件，也先检测原生 STYLEREF 一级标题域
	hasStyleRef := false
	styleRefPrefix := ""
	evenStaticText := ""
	for _, h := range headers {
		cleanHdrXML, _ := StripInstructionCalloutsFromXML(h.XML)
		if headerPartContainsStyleRefH1(cleanHdrXML) {
			hasStyleRef = true
			if styleRefPrefix == "" {
				// 去除 STYLEREF 域块后提取同页眉左侧固定校名/前缀文本
				withoutFields := clusterFieldBlockPat.ReplaceAllString(cleanHdrXML, "")
				prefixCandidate := strings.TrimSpace(strings.Join(strings.Fields(extractText(withoutFields)), " "))
				prefixCandidate = strings.Trim(prefixCandidate, " \t\u3000-—|·")
				if len([]rune(prefixCandidate)) >= 4 {
					styleRefPrefix = prefixCandidate
				}
			}
			continue
		}
		txt := strings.TrimSpace(strings.Join(strings.Fields(extractText(cleanHdrXML)), " "))
		if len([]rune(txt)) >= 4 && len([]rune(txt)) > len([]rune(evenStaticText)) {
			evenStaticText = txt
		}
	}
	if hasStyleRef {
		profile.RulePack.DynamicChapterHeader = true
		if profile.RulePack.HeaderLeftText == "" {
			if styleRefPrefix != "" {
				profile.RulePack.HeaderLeftText = styleRefPrefix
			} else if len(headers) >= 2 && evenStaticText != "" {
				profile.RulePack.HeaderLeftText = evenStaticText
			}
		}
		if len(headers) >= 2 && evenStaticText != "" && profile.HeaderEven.Text == "" {
			profile.HeaderEven.Exists = true
			profile.HeaderEven.Text = evenStaticText
		}
		return
	}

	// 2. 兜底：多份页眉包含相同左侧前缀且右侧章名各不相同，或含“双击页眉修改此处章节”/多章标题+固定校名前缀
	if len(headers) < 2 {
		return
	}
	var nonEmpty []string
	prefixSegCounts := map[string]int{}
	chapterSegs := map[string]bool{}
	hasDoubleClickChapterHint := false
	for _, h := range headers {
		cleanHdrXML, _ := StripInstructionCalloutsFromXML(h.XML)
		rawTxt := strings.TrimSpace(extractText(cleanHdrXML))
		txt, _ := stripInlineHeaderFormatAnnotation(rawTxt)
		if txt != "" {
			nonEmpty = append(nonEmpty, txt)
		}
		for _, pXML := range clusterHdrParaTagPat.FindAllString(cleanHdrXML, -1) {
			seg, _ := stripInlineHeaderFormatAnnotation(strings.TrimSpace(strings.Join(strings.Fields(extractText(pXML)), " ")))
			if seg == "" {
				continue
			}
			if strings.Contains(seg, "双击页眉修改") || strings.Contains(seg, "修改此处章节") {
				hasDoubleClickChapterHint = true
				chapterSegs[seg] = true
				continue
			}
			if clusterChapterHeaderSegPat.MatchString(seg) {
				chapterSegs[seg] = true
				continue
			}
			if len([]rune(seg)) >= 6 && !strings.Contains(seg, "双击") && !strings.Contains(seg, "修改此处") && !strings.Contains(seg, "此处输入") {
				prefixSegCounts[seg]++
			}
		}
	}
	if len(nonEmpty) < 2 {
		return
	}
	// 查找多个页眉共有的左侧校名/论文前缀（由 >=3 个空格或制表符分隔右侧动态章名）
	prefixCounts := map[string]int{}
	rightTitles := map[string]bool{}
	splitPat := regexp.MustCompile(`^(.+?)(?:[\t　 ]{3,})(.+)$`)
	for _, line := range nonEmpty {
		if m := splitPat.FindStringSubmatch(line); len(m) == 3 {
			left := strings.TrimSpace(m[1])
			right := strings.TrimSpace(m[2])
			if len([]rune(left)) >= 4 && right != "" {
				prefixCounts[left]++
				rightTitles[right] = true
			}
		}
	}
	bestPrefix, bestCnt := "", 0
	for p, cnt := range prefixCounts {
		if cnt > bestCnt || (cnt == bestCnt && len(p) > len(bestPrefix)) {
			bestPrefix, bestCnt = p, cnt
		}
	}
	if bestPrefix != "" && bestCnt >= 2 && len(rightTitles) >= 2 {
		profile.RulePack.DynamicChapterHeader = true
		if profile.RulePack.HeaderLeftText == "" {
			profile.RulePack.HeaderLeftText = bestPrefix
		}
		return
	}
	if hasDoubleClickChapterHint || len(chapterSegs) >= 2 {
		bestSegPrefix, bestSegCnt := "", 0
		for p, cnt := range prefixSegCounts {
			if cnt > bestSegCnt || (cnt == bestSegCnt && len([]rune(p)) > len([]rune(bestSegPrefix))) {
				bestSegPrefix, bestSegCnt = p, cnt
			}
		}
		if hasDoubleClickChapterHint || bestSegPrefix != "" {
			profile.RulePack.DynamicChapterHeader = true
			if bestSegPrefix != "" {
				if profile.RulePack.HeaderLeftText == "" {
					profile.RulePack.HeaderLeftText = bestSegPrefix
				}
				if profile.HeaderEven.Text == "" {
					profile.HeaderEven.Exists = true
					profile.HeaderEven.Text = bestSegPrefix
				}
			}
		}
	}
}

// detectSuperscriptCitationFromExemplars 从模板范例正文中采样连续上标方括号引用（如 [1]、[2-4]），
// 若模板仅声明纯“著者-出版年制”而不允许“顺序编码”，则保守跳过。
func detectSuperscriptCitationFromExemplars(profile *Profile, docXML string, rawParas []outerParagraphSpan, startIdx, endIdx int) {
	if profile == nil || profile.RulePack.CitationStyle != "" {
		return
	}
	plain := extractText(docXML)
	if strings.Contains(plain, "著者-出版年") && !strings.Contains(plain, "顺序编码") {
		return
	}
	hasInRange := func(lo, hi int) bool {
		if lo < 0 {
			lo = 0
		}
		if hi > len(rawParas) {
			hi = len(rawParas)
		}
		for i := lo; i < hi; i++ {
			if rawParas[i].inTable {
				continue
			}
			host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
			if strings.TrimSpace(host) == "" || clusterRefLineStartPat.MatchString(host) {
				continue
			}
			if paragraphHasSuperscriptBracketCitation(rawParas[i].raw) {
				return true
			}
		}
		return false
	}
	if hasInRange(startIdx, endIdx) || hasInRange(0, len(rawParas)) {
		profile.RulePack.CitationStyle = "superscript_bracket"
	}
}

func paragraphHasSuperscriptBracketCitation(paraXML string) bool {
	if !strings.Contains(paraXML, "superscript") || !strings.Contains(paraXML, "[") || !strings.Contains(paraXML, "]") {
		return false
	}
	var supBuf strings.Builder
	flush := func() bool {
		if supBuf.Len() == 0 {
			return false
		}
		joined := strings.TrimSpace(supBuf.String())
		supBuf.Reset()
		return clusterSupBracketCitePat.MatchString(joined)
	}
	for _, rXML := range clusterHdrRunTagPat.FindAllString(paraXML, -1) {
		isSup := strings.Contains(rXML, `w:val="superscript"`)
		var rt strings.Builder
		for _, m := range clusterHdrTextTagPat.FindAllStringSubmatch(rXML, -1) {
			if len(m) == 2 {
				rt.WriteString(html.UnescapeString(m[1]))
			}
		}
		txt := rt.String()
		if isSup && strings.TrimSpace(txt) != "" {
			supBuf.WriteString(txt)
		} else {
			if flush() {
				return true
			}
		}
	}
	return flush()
}

func headerPartContainsStyleRefH1(hdrXML string) bool {
	if clusterStyleRefH1Pat.MatchString(hdrXML) {
		return true
	}
	var instrBuf strings.Builder
	for _, m := range clusterInstrTextTagPat.FindAllStringSubmatch(hdrXML, -1) {
		if len(m) == 2 {
			instrBuf.WriteString(html.UnescapeString(m[1]))
			instrBuf.WriteByte(' ')
		}
	}
	for _, m := range clusterFldSimpleInstrPat.FindAllStringSubmatch(hdrXML, -1) {
		if len(m) == 2 {
			instrBuf.WriteString(html.UnescapeString(m[1]))
			instrBuf.WriteByte(' ')
		}
	}
	return clusterStyleRefH1Pat.MatchString(instrBuf.String())
}

func extractCoverFieldLabelsFromTable(tableXML string) []string {
	var labels []string
	seen := map[string]bool{}
	cellPat := regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
	for _, row := range clusterRowPattern.FindAllString(tableXML, -1) {
		cells := cellPat.FindAllString(row, -1)
		if len(cells) == 0 {
			continue
		}
		rawLabel := strings.Join(strings.Fields(extractText(cells[0])), "")
		for _, cand := range []struct{ kw, norm string }{
			{"课题名称", "课题名称"}, {"题目", "题目"}, {"学院", "学院"}, {"专业", "专业"},
			{"学生姓名", "姓名"}, {"姓名", "姓名"}, {"学号", "学号"}, {"指导教师", "指导教师"}, {"职称", "职称"},
		} {
			if strings.Contains(rawLabel, cand.kw) && !seen[cand.norm] {
				seen[cand.norm] = true
				labels = append(labels, cand.norm)
				break
			}
		}
	}
	return labels
}

func syncHeading1AndBodyStart(styles map[string]StyleRule) {
	h1, hasH1 := styles["heading_1"]
	bs, hasBS := styles["body_start"]
	if hasH1 && !hasBS {
		cp := h1
		cp.Label = "body_start"
		cp.PropertyEvidence = maps.Clone(cp.PropertyEvidence)
		styles["body_start"] = cp
	} else if hasBS && !hasH1 {
		cp := bs
		cp.Label = "heading_1"
		cp.PropertyEvidence = maps.Clone(cp.PropertyEvidence)
		styles["heading_1"] = cp
	}
	absCN, hasAbsCN := styles["abstract_cn"]
	absTitle, hasAbsTitle := styles["abstract_title"]
	if hasAbsCN && !hasAbsTitle {
		cp := absCN
		cp.Label = "abstract_title"
		cp.PropertyEvidence = maps.Clone(cp.PropertyEvidence)
		styles["abstract_title"] = cp
	} else if hasAbsTitle && !hasAbsCN {
		cp := absTitle
		cp.Label = "abstract_cn"
		cp.PropertyEvidence = maps.Clone(cp.PropertyEvidence)
		styles["abstract_cn"] = cp
	}
}

func buildExemplarStyleRoleMap(styleSet styleDefinitionSet) map[string]string {
	out := map[string]string{}
	for name, id := range styleSet.NameToID {
		lower := strings.ToLower(normalizeLabel(name))
		switch lower {
		case "heading1", "标题1":
			out[id] = "heading_1"
		case "heading2", "标题2":
			out[id] = "heading_2"
		case "heading3", "标题3":
			out[id] = "heading_3"
		case "heading4", "标题4":
			out[id] = "heading_4"
		case "toc1", "目录1":
			out[id] = "toc_1"
		case "toc2", "目录2":
			out[id] = "toc_2"
		case "toc3", "目录3":
			out[id] = "toc_3"
		case "textofreference", "references", "reference", "bibliography", "参考文献内容", "参考文献正文", "参考文献条目":
			out[id] = "references"
		case "中文摘要正文", "中文摘要内容", "摘要正文", "摘要内容", "abstracttext", "abstractbody":
			out[id] = "abstract_body"
		case "英文摘要正文", "英文摘要内容", "englishabstracttext", "abstractenbody":
			out[id] = "abstract_en_body"
		case "表格标题", "表标题", "表题", "表题样式", "tablecaption":
			out[id] = "table_caption"
		case "图片标题", "图标题", "图题", "图题样式", "figurecaption":
			out[id] = "figure_caption"
		case "表格内容", "表体", "tablebody", "tablecontent":
			out[id] = "table_body"
		}
	}
	return out
}

func extractParaStyleIDFromXML(paraXML string) string {
	if m := paragraphStyleIDPattern.FindStringSubmatch(paraXML); len(m) == 2 {
		return m[1]
	}
	return ""
}

// splitInlineInstructionNote 识别并分离行内括号格式说明，如 "摘  要（黑体小3，居中）" 或 "（章的标题----三号仿宋加黑）"。
func splitInlineInstructionNote(trimmed string) (inlineRole, hostWithoutNote, note string) {
	if m := clusterTrailingParenPat.FindStringSubmatch(trimmed); len(m) == 3 {
		prefix := strings.TrimSpace(m[1])
		candNote := strings.TrimSpace(m[2])
		compactNote := strings.ReplaceAll(candNote, " ", "")
		isStyleNote := IsInstructionCalloutText(candNote) ||
			strings.Contains(compactNote, "章的标题") ||
			strings.Contains(compactNote, "节的标题") ||
			strings.Contains(compactNote, "条的标题") ||
			strings.Contains(compactNote, "一级标题") ||
			strings.Contains(compactNote, "二级标题") ||
			strings.Contains(compactNote, "三级标题") ||
			strings.Contains(compactNote, "顺序编码")
		isOmissionNote := strings.Contains(compactNote, "略去") ||
			strings.Contains(compactNote, "省略") ||
			strings.Contains(compactNote, "此处略") ||
			strings.Contains(compactNote, "以下略") ||
			strings.Contains(compactNote, "同上")
		if isStyleNote && !isOmissionNote {
			switch {
			case prefix == "" && (strings.Contains(compactNote, "章的标题") || strings.Contains(compactNote, "一级标题")):
				return "heading_1", candNote, candNote
			case prefix == "" && (strings.Contains(compactNote, "节的标题") || strings.Contains(compactNote, "二级标题")):
				return "heading_2", candNote, candNote
			case prefix == "" && (strings.Contains(compactNote, "条的标题") || strings.Contains(compactNote, "三级标题")):
				return "heading_3", candNote, candNote
			case prefix != "":
				return "", prefix, candNote
			}
		}
	}
	return "", "", ""
}

// stripTrailingNoteRunsFromParaXML 在保留首个宿主字符范围的前提下移除后缀括号批注 Run，
// 防止类似 "绪论（章的标题----三号仿宋加黑）" 中红色/小字号说明文字污染标题样式测量。
func stripTrailingNoteRunsFromParaXML(paraXML, hostPrefix string) string {
	prefixRunes := len([]rune(strings.Join(strings.Fields(hostPrefix), "")))
	if prefixRunes == 0 {
		return paraXML
	}
	consumed := 0
	return runElementPattern.ReplaceAllStringFunc(paraXML, func(run string) string {
		if consumed >= prefixRunes {
			return ""
		}
		rawText := extractText(run)
		compactLen := len([]rune(strings.Join(strings.Fields(rawText), "")))
		consumed += compactLen
		return run
	})
}

func inferExemplarHeadingLevelWithContext(trimmed, pStyleID string, styleRoleByID map[string]string, hasDecimalH2 bool) int {
	if role, ok := styleRoleByID[pStyleID]; ok {
		switch role {
		case "heading_1":
			return 1
		case "heading_2":
			return 2
		case "heading_3":
			return 3
		case "heading_4":
			return 4
		}
	}
	clean := stripTOCLeaderSuffix(trimmed)
	compact := strings.Join(strings.Fields(clean), "")
	if compact == "引言" || compact == "绪论" || compact == "前言" || compact == "结论" {
		return 1
	}
	// 当范本中存在 1.1 / 2.1 等十进制二级标题时，形如 "1、绪论" 或 "1. 引言" 属于一级章标题而非文科三级标题；
	// 必须先排除 2.1 / 2.1.1 / 2.1.1.1 等多级十进制编号，避免子标题被抢占为一级。
	if hasDecimalH2 &&
		!exemplarSciH4Pattern.MatchString(clean) &&
		!exemplarSciH3Pattern.MatchString(clean) &&
		!exemplarSciH2Pattern.MatchString(clean) &&
		clusterDecimalSingleDotPat.MatchString(clean) &&
		!strings.HasSuffix(clean, "。") && len([]rune(clean)) <= 40 {
		return 1
	}
	if lvl := inferExemplarHeadingLevel(trimmed); lvl > 0 {
		return lvl
	}
	return 0
}

func inferExemplarHostRoleWithContext(
	hostText string,
	inTable, inTOC, inRefs, inThanks, inAbsCN, inAbsEN, inBody bool,
	pStyleID string,
	styleRoleByID map[string]string,
	hasDecimalH2 bool,
) string {
	trimmed := strings.TrimSpace(hostText)
	if trimmed == "" || trimmed == "……" || trimmed == "..." {
		return ""
	}
	if inTable {
		return "table_body"
	}
	compact := strings.Join(strings.Fields(trimmed), "")
	lowerCompact := strings.ToLower(compact)

	switch {
	case compact == "摘要" || compact == "中文摘要":
		return "abstract_cn"
	case lowerCompact == "abstract":
		return "abstract_en"
	case strings.HasPrefix(compact, "关键词：") || strings.HasPrefix(compact, "关键词:") || compact == "关键词":
		return "keywords_cn"
	case strings.HasPrefix(lowerCompact, "keywords:") || strings.HasPrefix(lowerCompact, "keywords：") || strings.HasPrefix(lowerCompact, "keyword:") || lowerCompact == "keywords":
		return "keywords_en"
	case compact == "目录" || compact == "目次":
		return "toc_title"
	case compact == "参考文献" || compact == "主要参考文献":
		return "references_title"
	case compact == "致谢" || compact == "谢辞":
		return "acknowledgements_title"
	case isBackmatterHeading(compact):
		return "appendix_title"
	}

	if inTOC && (strings.Contains(trimmed, "……") || strings.Contains(trimmed, "...") || hasTOCLeader(trimmed) || strings.HasPrefix(styleRoleByID[pStyleID], "toc_")) {
		if sr, ok := styleRoleByID[pStyleID]; ok && strings.HasPrefix(sr, "toc_") {
			return sr
		}
		switch inferExemplarHeadingLevelWithContext(trimmed, pStyleID, styleRoleByID, hasDecimalH2) {
		case 1:
			return "toc_1"
		case 2:
			return "toc_2"
		case 3:
			return "toc_3"
		default:
			if strings.HasPrefix(compact, "参考文献") || strings.HasPrefix(compact, "致谢") || strings.HasPrefix(compact, "附录") {
				return "toc_1"
			}
		}
	}

	if isExemplarCaptionText(trimmed, true) {
		return "table_caption"
	}
	if isExemplarCaptionText(trimmed, false) {
		return "figure_caption"
	}
	if inRefs && !strings.HasPrefix(trimmed, "注意") && !strings.HasPrefix(trimmed, "注：") && len([]rune(trimmed)) >= 10 {
		if !isGuideSentenceNotBody(trimmed) {
			return "references"
		}
	}
	if inThanks && len([]rune(trimmed)) >= 8 {
		return "acknowledgements"
	}
	if inAbsCN && len([]rune(trimmed)) >= 4 && !isGuideSentenceNotBody(trimmed) {
		return "abstract_body"
	}
	if inAbsEN && len([]rune(trimmed)) >= 4 && !isGuideSentenceNotBody(trimmed) {
		return "abstract_en_body"
	}

	// 若未处于参考文献/致谢/目录，优先采纳 Word 内置样式绑定（解决纯 "1.1" / "1.1.1" 无标题文字、或浙大无编号标题）
	if !inTOC && !inRefs && !inThanks {
		if sr, ok := styleRoleByID[pStyleID]; ok && strings.HasPrefix(sr, "heading_") && len([]rune(trimmed)) <= 64 {
			return sr
		}
	}

	if lvl := inferExemplarHeadingLevelWithContext(trimmed, pStyleID, styleRoleByID, hasDecimalH2); lvl >= 1 && lvl <= 4 && len([]rune(trimmed)) <= 48 && !strings.HasSuffix(trimmed, "。") {
		return fmt.Sprintf("heading_%d", lvl)
	}
	if !hasDecimalH2 && !inTOC && !inRefs && clusterBareDecimalDotPat.MatchString(trimmed) {
		return "heading_3"
	}
	// 图注/表注/公式编号等短占位说明不属于正文
	if strings.HasPrefix(compact, "注：") || strings.HasPrefix(compact, "示例：注") ||
		strings.HasPrefix(compact, "表注") || strings.HasPrefix(compact, "图注") ||
		strings.HasPrefix(compact, "公式（") || strings.HasPrefix(compact, "公式(") {
		return ""
	}
	if inBody && !inTOC && !inRefs && !inThanks && (len([]rune(trimmed)) >= 20 || (len([]rune(trimmed)) >= 8 && clusterBodyPlaceholderPat.MatchString(trimmed))) {
		return "body"
	}
	return ""
}

func looksLikeCoverInfoTableCell(trimmed string) bool {
	compact := strings.Join(strings.Fields(trimmed), "")
	if compact == "" || len([]rune(compact)) <= 2 {
		return false
	}
	for _, kw := range []string{"学院", "专业", "班级", "学号", "姓名", "指导教师", "题目", "成绩", "日期", "届", "年月日", "论文类型"} {
		if strings.Contains(compact, kw) {
			return true
		}
	}
	return false
}

var (
	guideExamplePrefixPat = regexp.MustCompile(`^(?:示例\s*\d*[：:]|https?[：:]//)`)
	guideCircledPrefixPat = regexp.MustCompile(`^[①②③④⑤⑥⑦⑧⑨⑩]`)
)

func hasHanRune(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func isGuideSentenceNotBody(trimmed string) bool {
	compact := strings.ReplaceAll(trimmed, " ", "")
	lower := strings.ToLower(compact)
	if len([]rune(compact)) < 80 && !hasHanRune(compact) {
		for _, urlTok := range []string{".html", ".htm", "http://", "https://", "www."} {
			if strings.Contains(lower, urlTok) {
				return true
			}
		}
	}
	if guideExamplePrefixPat.MatchString(lower) {
		return true
	}
	if guideCircledPrefixPat.MatchString(compact) {
		for _, kw := range []string{"责任者", "著录", "出版地", "页码", "字体", "字号", "行距", "版本项", "版"} {
			if strings.Contains(compact, kw) {
				return true
			}
		}
	}
	for _, tplToken := range []string{
		"[文献类型标志]", "[引用日期]", "[引文日期]", "[文献类型标志/文献载体标志]",
		"主要责任者．题名", "主要责任者.题名", "析出文献主要责任者", "专利申请者或所有者",
		"要求用计算机排版", "封面－毕业论文", "封面-毕业论文", "毕业论文（设计）的正文主要包括",
		"毕业论文(设计)的正文主要包括", "应说明毕业论文（设计）的目的", "应说明毕业论文(设计)的目的",
	} {
		if strings.Contains(compact, tplToken) {
			return true
		}
	}
	if (strings.Contains(compact, "中文摘要在") && strings.Contains(compact, "字左右")) ||
		(strings.Contains(compact, "外文摘要以") && strings.Contains(compact, "实词左右")) ||
		(strings.Contains(compact, "目录一般按") && strings.Contains(compact, "级标题编写")) {
		return true
	}
	if len([]rune(compact)) <= 60 && IsInstructionCalloutText(compact) {
		if strings.Contains(compact, "标题") || strings.Contains(compact, "目录") || strings.Contains(compact, "摘要") ||
			strings.Contains(compact, "顶头") || strings.Contains(compact, "顶格") || strings.Contains(compact, "居左") ||
			strings.Contains(compact, "居中") || strings.Contains(compact, "倍行距") || strings.Contains(compact, "号字") {
			return true
		}
	}
	return false
}

// supplementMissingRolesFromGuideAndStyleDefs 使用规范条款拆句及 styles.xml 显式标题样式补全缺失的核心角色。
func supplementMissingRolesFromGuideAndStyleDefs(
	profile *Profile,
	rawParas []outerParagraphSpan,
	styleSet styleDefinitionSet,
	numbering *NumberingProfile,
) {
	if profile == nil {
		return
	}
	if profile.Styles == nil {
		profile.Styles = map[string]StyleRule{}
	}

	coreTargets := []string{"abstract_body", "abstract_en_body", "heading_1", "heading_2", "heading_3", "body", "table_caption", "figure_caption", "table_body", "references"}
	needGuide := map[string]bool{}
	need := map[string]bool{}
	for _, r := range coreTargets {
		sr, ok := profile.Styles[r]
		if !ok || (sr.FontEastAsia == "" && sr.FontSizeHalfPt == "" && sr.Line == "") {
			need[r] = true
		}
		if !ok || sr.FontEastAsia == "" || sr.FontSizeHalfPt == "" || sr.Line == "" || !sr.BoldSet || sr.ReviewRequired {
			needGuide[r] = true
		}
	}

	// A. 按分号/句号拆分规范说明条款，精准绑定单主语条款以补全缺失或消歧冲突属性（不覆盖已确认或气泡规则）
	if len(needGuide) > 0 {
		splitter := func(r rune) bool {
			return r == '；' || r == ';' || r == '。' || r == '\n'
		}
		for _, p := range rawParas {
			host, _ := ExtractParagraphHostAndCallouts(p.raw)
			for _, clause := range strings.FieldsFunc(host, splitter) {
				clause = strings.TrimSpace(clause)
				if len([]rune(clause)) < 6 || len([]rune(clause)) > 80 {
					continue
				}
				compact := strings.ReplaceAll(clause, " ", "")
				role := matchSingleSubjectGuideClause(compact)
				if role == "" || !needGuide[role] {
					continue
				}
				parsed := ParseCalloutFormatRule(clause)
				if parsed.FontEastAsia == "" && parsed.FontASCII == "" && parsed.FontSizeHalfPt == "" && !parsed.BoldSet && parsed.Alignment == "" && parsed.Line == "" && parsed.FirstLineChars == "" {
					continue
				}
				rule := profile.Styles[role]
				if rule.Label == "" {
					rule.Label = role
				}
				if rule.PropertyEvidence == nil {
					rule.PropertyEvidence = map[string]PropertyEvidence{}
				}
				canFillGuide := func(prop string) bool {
					ev := rule.PropertyEvidence[prop]
					if ev.State != "resolved" {
						return true
					}
					return !strings.HasPrefix(ev.Source, "user_reviewed_requirement:") &&
						!strings.HasPrefix(ev.Source, "explicit_requirement:") &&
						!strings.HasPrefix(ev.Source, "callout_requirement:")
				}
				src := "guide_single_subject:" + clause
				fillStr := func(prop, val string) {
					if val == "" || !canFillGuide(prop) {
						return
					}
					rv := reflect.ValueOf(&rule).Elem().FieldByName(prop)
					if !rv.IsValid() || !rv.CanSet() {
						return
					}
					if cur := strings.TrimSpace(rv.String()); cur != "" && rule.PropertyEvidence[prop].State == "resolved" {
						return
					}
					rv.SetString(val)
					rule.PropertyEvidence[prop] = PropertyEvidence{
						Value:  val,
						State:  "resolved",
						Source: src,
					}
					clearSupersededFontThemeEvidence(&rule, prop)
				}
				fillStr("FontEastAsia", parsed.FontEastAsia)
				if parsed.FontASCII != "" {
					fillStr("FontASCII", parsed.FontASCII)
					fillStr("FontHAnsi", parsed.FontASCII)
				}
				fillStr("FontSizeHalfPt", parsed.FontSizeHalfPt)
				fillStr("ComplexSizeHalfPt", parsed.FontSizeHalfPt)
				fillStr("Alignment", parsed.Alignment)
				if parsed.Line != "" && parsed.LineRule != "" {
					fillStr("Line", parsed.Line)
					fillStr("LineRule", parsed.LineRule)
				}
				if parsed.BoldSet && canFillGuide("Bold") {
					ev := rule.PropertyEvidence["Bold"]
					if !rule.BoldSet || ev.State != "resolved" || strings.HasPrefix(ev.Source, "unresolved") || strings.Contains(rule.BoldEvidence, "conflict") {
						rule.Bold = parsed.Bold
						rule.BoldSet = true
						rule.BoldEvidence = src
						rule.PropertyEvidence["Bold"] = PropertyEvidence{
							Value:  strconv.FormatBool(parsed.Bold),
							State:  "resolved",
							Source: src,
						}
					}
				}
				if parsed.FirstLineChars != "" {
					fillStr("FirstLineChars", parsed.FirstLineChars)
					clearSupersededPartnerEvidence(&rule, "FirstLineChars", "FirstLineTwips")
				}
				_, blocked := ExecutableStyle(rule)
				rule.ReviewRequired = len(blocked) > 0
				profile.Styles[role] = rule
				if rule.FontEastAsia != "" || rule.FontSizeHalfPt != "" || rule.Line != "" {
					delete(need, role)
				}
				if rule.FontEastAsia != "" && rule.FontSizeHalfPt != "" && rule.Line != "" && rule.BoldSet && !rule.ReviewRequired {
					delete(needGuide, role)
				}
			}
		}
	}

	// B. 从 styles.xml 中明确命名的 heading 1..3 / caption 样式兜底补全
	styleRoleMap := buildExemplarStyleRoleMap(styleSet)
	for styleID, role := range styleRoleMap {
		if !need[role] {
			continue
		}
		if _, exists := styleSet.Raw[styleID]; !exists {
			continue
		}
		// 仅当样式自身能解析出有效属性时使用
		syntheticPara := `<w:p><w:pPr><w:pStyle w:val="` + html.EscapeString(styleID) + `"/></w:pPr><w:r><w:t>示例标题Sample</w:t></w:r></w:p>`
		resolved := resolveEffectiveFormatting(StyleRule{Label: role}, syntheticPara, styleSet, numbering)
		resolved.Bold, resolved.BoldSet, resolved.BoldEvidence = resolveParagraphBold(syntheticPara, styleSet)
		if resolved.FontEastAsia == "" && resolved.FontASCII == "" && resolved.FontSizeHalfPt == "" && resolved.Line == "" {
			continue
		}
		rule := profile.Styles[role]
		rule.Label = role
		mergeMajorityConsensusIntoRole(&rule, []StyleRule{resolved})
		profile.Styles[role] = rule
		delete(need, role)
	}

	// C. 空白提纲式模板（章节正文占位段落为空）：从显式“正文”样式或默认段落样式兜底补全 body
	if need["body"] {
		syntheticBody := ""
		if id, ok := styleSet.NameToID["正文"]; ok && id != "" && !strings.Contains(styleSet.Raw[id], "<w:semiHidden") {
			syntheticBody = `<w:p><w:pPr><w:pStyle w:val="` + html.EscapeString(id) + `"/></w:pPr><w:r><w:t>示例正文Sample</w:t></w:r></w:p>`
		} else if styleSet.DefaultParagraphStyle != "" {
			syntheticBody = `<w:p><w:r><w:t>示例正文Sample</w:t></w:r></w:p>`
		}
		if syntheticBody != "" {
			resolved := resolveEffectiveFormatting(StyleRule{Label: "body"}, syntheticBody, styleSet, numbering)
			resolved.Bold, resolved.BoldSet, resolved.BoldEvidence = resolveParagraphBold(syntheticBody, styleSet)
			if resolved.FontEastAsia != "" || resolved.FontSizeHalfPt != "" || resolved.Line != "" {
				rule := profile.Styles["body"]
				rule.Label = "body"
				mergeMajorityConsensusIntoRole(&rule, []StyleRule{resolved})
				profile.Styles["body"] = rule
				delete(need, "body")
			}
		}
	}
}

// isBackmatterHeading 识别附录、作者简介等后置部分标题，进入后不再采集正文样本。
func isBackmatterHeading(compact string) bool {
	return compact == "附录" || compact == "作者简介" || compact == "个人简历" ||
		compact == "科研成果" || strings.HasPrefix(compact, "攻读学位期间")
}

var (
	exemplarKeywordCNPat      = regexp.MustCompile(`^(关键词|关键字)(?:[（(]([^）)]{1,50})[）)])?\s*([:：])\s*(.+)$`)
	exemplarKeywordENPat      = regexp.MustCompile(`(?i)^(key\s*words?)(?:[（(]([^）)]{1,60})[）)])?\s*([:：])\s*(.+)$`)
	exemplarKeywordENHintPat  = regexp.MustCompile(`(?i)(?:用['‘"“]([;, ]{1,3})['’"”]|;\s|,\s{2}|,\s|;|,)`)
	exemplarKeywordCNHintPat  = regexp.MustCompile(`(?:用['‘"“]([；，、\s\x{3000}]{1,3})['’"”])`)
	exemplarKeywordWS2PlusPat = regexp.MustCompile(`[ \t]{2,}`)
)

// extractKeywordFormatFromExemplars 从模板范例中的真实中英文关键词示例行自动探测分隔符与标签写法，
// 仅在规范说明未明确声明（字段为空）时回填，避免覆盖权威条款。
func extractKeywordFormatFromExemplars(profile *Profile, rawParas []outerParagraphSpan, startIdx, endIdx int) {
	if profile == nil {
		return
	}
	if startIdx < 0 {
		startIdx = 0
	}
	if endIdx <= startIdx || endIdx > len(rawParas) {
		endIdx = len(rawParas)
	}
	for i := startIdx; i < endIdx; i++ {
		if rawParas[i].inTable {
			continue
		}
		host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		trimmed := strings.TrimSpace(host)
		if trimmed == "" || len([]rune(trimmed)) > 160 {
			continue
		}
		if m := exemplarKeywordCNPat.FindStringSubmatch(trimmed); len(m) == 5 {
			label, parenNote, body := strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[4])
			if profile.RulePack.KeywordLabelCN == "" && label != "" {
				profile.RulePack.KeywordLabelCN = label
			}
			if profile.RulePack.KeywordSeparatorCN == "" {
				if hm := exemplarKeywordCNHintPat.FindStringSubmatch(body); len(hm) == 2 {
					profile.RulePack.KeywordSeparatorCN = hm[1]
				} else if hm := exemplarKeywordCNHintPat.FindStringSubmatch(parenNote); len(hm) == 2 {
					profile.RulePack.KeywordSeparatorCN = hm[1]
				} else if !isKeywordInstructionOnlyBody(body) {
					if sep := detectChineseKeywordSeparatorSample(body); sep != "" {
						profile.RulePack.KeywordSeparatorCN = sep
					}
				}
			}
			continue
		}
		if m := exemplarKeywordENPat.FindStringSubmatch(trimmed); len(m) == 5 {
			label, parenNote, body := strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[4])
			if profile.RulePack.KeywordLabelEN == "" && label != "" {
				profile.RulePack.KeywordLabelEN = label
			}
			if profile.RulePack.KeywordSeparatorEN == "" {
				if hm := exemplarKeywordENHintPat.FindStringSubmatch(body); len(hm) == 2 && strings.Contains(body, "隔开") {
					if hm[1] == ";" {
						profile.RulePack.KeywordSeparatorEN = "; "
					} else {
						profile.RulePack.KeywordSeparatorEN = hm[1]
					}
				} else if hm := exemplarKeywordENHintPat.FindStringSubmatch(parenNote); len(hm) == 2 && strings.Contains(parenNote, "隔开") {
					if hm[1] == ";" {
						profile.RulePack.KeywordSeparatorEN = "; "
					} else {
						profile.RulePack.KeywordSeparatorEN = hm[1]
					}
				} else if !isKeywordInstructionOnlyBody(body) {
					if sep := detectEnglishKeywordSeparatorSample(body); sep != "" {
						profile.RulePack.KeywordSeparatorEN = sep
					}
				}
			}
		}
	}
}

func isKeywordInstructionOnlyBody(body string) bool {
	if strings.Contains(body, "建议") || strings.Contains(body, "内容") || strings.Contains(body, "个，") || strings.Contains(body, "隔开") || strings.Contains(body, "分隔") || strings.Contains(body, "字体") || strings.Contains(body, "小四") || strings.Contains(body, "宋体") || strings.Contains(body, "Times New Roman") {
		return true
	}
	return false
}

func detectChineseKeywordSeparatorSample(body string) string {
	// 去除括号内说明文字与末尾标点/省略号
	cleaned := regexp.MustCompile(`[（(][^）)]*[）)]`).ReplaceAllString(body, "")
	cleaned = strings.TrimRight(strings.TrimSpace(cleaned), "。；;.,，、… \t\u3000")
	if cleaned == "" || strings.Contains(cleaned, "……") {
		return ""
	}
	counts := map[string]int{
		"；": strings.Count(cleaned, "；"),
		"、": strings.Count(cleaned, "、"),
		"，": strings.Count(cleaned, "，"),
	}
	bestSep, bestCnt := "", 0
	for _, cand := range []string{"；", "、", "，"} {
		if counts[cand] > bestCnt {
			bestSep, bestCnt = cand, counts[cand]
		}
	}
	if bestCnt >= 1 {
		return bestSep
	}
	if strings.Count(cleaned, "\u3000") >= 1 {
		return "\u3000"
	}
	if len(exemplarKeywordWS2PlusPat.FindAllString(cleaned, -1)) >= 1 {
		return "  "
	}
	// 无标点且至少出现 2 个以上空白分隔词条（如 "深度学习 格式检查 自动化"）
	fields := strings.Fields(cleaned)
	if len(fields) >= 2 && !strings.ContainsAny(cleaned, ";,") {
		hasHan := false
		for _, r := range cleaned {
			if unicode.Is(unicode.Han, r) {
				hasHan = true
				break
			}
		}
		if hasHan {
			return " "
		}
	}
	return ""
}

func detectEnglishKeywordSeparatorSample(body string) string {
	cleaned := regexp.MustCompile(`[（(][^）)]*[）)]`).ReplaceAllString(body, "")
	cleaned = strings.TrimRight(strings.TrimSpace(cleaned), ".;；,，… \t")
	if cleaned == "" || strings.Contains(cleaned, "……") {
		return ""
	}
	candidates := []struct {
		sep string
		re  *regexp.Regexp
	}{
		{"; ", regexp.MustCompile(`;[ ]+`)},
		{";", regexp.MustCompile(`;[^\s]`)},
		{",  ", regexp.MustCompile(`,[ ]{2,}`)},
		{", ", regexp.MustCompile(`,[ ][^\s]`)},
		{",", regexp.MustCompile(`,[^\s]`)},
		{"  ", regexp.MustCompile(`[ ]{2,}`)},
	}
	bestSep, bestCnt := "", 0
	for _, c := range candidates {
		if cnt := len(c.re.FindAllString(cleaned, -1)); cnt > bestCnt {
			bestSep, bestCnt = c.sep, cnt
		}
	}
	if bestCnt >= 1 {
		return bestSep
	}
	return ""
}

func matchSingleSubjectGuideClause(compact string) string {
	switch {
	case strings.Contains(compact, "表头") || strings.Contains(compact, "表内"):
		return "table_body"
	case strings.Contains(compact, "摘要正文") || strings.Contains(compact, "摘要内容"):
		return "abstract_body"
	case strings.Contains(compact, "二级节标题") || strings.Contains(compact, "三级标题") || strings.Contains(compact, "条标题"):
		return "heading_3"
	case strings.Contains(compact, "一级节标题") || strings.Contains(compact, "二级标题") || strings.Contains(compact, "节标题"):
		return "heading_2"
	case strings.Contains(compact, "一级标题") || strings.Contains(compact, "章标题"):
		if !strings.Contains(compact, "二级") && !strings.Contains(compact, "三级") {
			return "heading_1"
		}
	case strings.Contains(compact, "表题") || strings.Contains(compact, "表格标题") || strings.Contains(compact, "表名"):
		return "table_caption"
	case strings.Contains(compact, "图题") || strings.Contains(compact, "插图标题") || strings.Contains(compact, "图名"):
		return "figure_caption"
	case strings.Contains(compact, "参考文献正文") || strings.HasPrefix(compact, "参考文献"):
		return "references"
	}
	return ""
}

func normalizeCompositeFontNamesInProfile(profile *Profile) {
	if profile == nil || profile.Styles == nil {
		return
	}
	cleanPart := func(val string, preferLatin bool) string {
		if !strings.Contains(val, ";") {
			trimmed := strings.TrimSpace(val)
			if preferLatin && (strings.EqualFold(trimmed, "time") || strings.EqualFold(trimmed, "times")) {
				return "Times New Roman"
			}
			return val
		}
		parts := strings.Split(val, ";")
		var clean []string
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				clean = append(clean, p)
			}
		}
		if len(clean) == 0 {
			return val
		}
		if !preferLatin {
			for _, p := range clean {
				for _, r := range p {
					if r > 127 {
						return p
					}
				}
			}
		}
		return clean[0]
	}

	for role, sr := range profile.Styles {
		changed := false
		for _, spec := range []struct {
			field *string
			name  string
			latin bool
		}{
			{&sr.FontEastAsia, "FontEastAsia", false},
			{&sr.FontASCII, "FontASCII", true},
			{&sr.FontHAnsi, "FontHAnsi", true},
			{&sr.FontCS, "FontCS", true},
		} {
			next := cleanPart(*spec.field, spec.latin)
			if next != *spec.field {
				*spec.field = next
				if sr.PropertyEvidence != nil {
					if ev, ok := sr.PropertyEvidence[spec.name]; ok {
						ev.Value = next
						sr.PropertyEvidence[spec.name] = ev
					}
				}
				changed = true
			}
		}
		if changed {
			profile.Styles[role] = sr
		}
	}
}
