package templateprofile

import (
	"reflect"
	"regexp"
	"strings"
)

type normativeRequirementClause struct {
	Role      string
	Text      string
	Source    string
	Uncertain bool
}

// Longest subjects precede their prefixes. The labels describe document
// roles, never a school's formatting values.
var normativeSubjects = []struct{ text, role string }{
	{"中文关键词", "keywords_cn"}, {"英文关键词", "keywords_en"}, {"关键词", "keywords_cn"},
	{"中文摘要正文", "abstract_body"}, {"摘要正文内容", "abstract_body"}, {"英文摘要正文", "abstract_en_body"},
	{"英文摘要标题", "abstract_en"}, {"中文摘要标题", "abstract_title"}, {"摘要标题", "abstract_title"}, {"摘要正文", "abstract_body"},
	{"一级节标题", "heading_2"}, {"二级节标题", "heading_3"}, {"一级标题", "heading_1"}, {"二级标题", "heading_2"}, {"三级标题", "heading_3"}, {"四级标题", "heading_4"}, {"章标题", "heading_1"},
	{"参考文献标题", "references_title"}, {"参考文献正文", "references"}, {"参考文献内容", "references"}, {"参考文献", "references"},
	{"致谢标题", "acknowledgements_title"}, {"致谢正文", "acknowledgements"}, {"致谢内容", "acknowledgements"},
	{"目录标题", "toc_title"}, {"目录项", "toc_entry"}, {"目次页", "toc_entry"},
	{"中文图题", "figure_caption_cn"}, {"英文图题", "figure_caption_en"},
	{"图序图名", "figure_caption"}, {"图题", "figure_caption"}, {"表题", "table_caption"},
	{"表达式的序号", "formula_number"}, {"表达式编号", "formula_number"}, {"公式编号", "formula_number"},
	{"数学表达式", "formula"}, {"表达式", "formula"}, {"数学公式", "formula"}, {"公式", "formula"},
	{"正文部分", "body"}, {"正文", "body"}, {"“摘要”", "abstract_title"}, {"“致谢”", "acknowledgements_title"}, {"ABSTRACT", "abstract_en"},
}

var normativePredicate = regexp.MustCompile(`^(?:选用模板中的样式所定义的|应当|应|须|必须|采用|使用|用|为|由|设置|：|:|字体|字号|行距|行间距|段前|段后|首行|段首空|左缩进|右缩进|悬挂|均|统一|不得|禁止|不应|不|并非|无需|可|建议|推荐|一般|通常|居中|居左|居右|加粗|英文|中文|[（(]|小[一二三四五1-5]|[一二三四五1-5]号|宋体|黑体)`)
var normativeContinuation = regexp.MustCompile(`^(?:大纲级别(?:正文文本|[1-9]级)$|每段落首行缩进|段落首行缩进|段首空|单倍行距|多倍行(?:间)?距|行距|行间距|固定|最小值|字号|字体|首行|左缩进|右缩进|段前|段后|居中|居左|居右|左对齐|右对齐|两端对齐|加粗|不|并非|非加粗|不得|禁止|无需|可|建议|推荐|采用|使用|用|英文|西文|数字|中文|汉字|编号|宋体|黑体|仿宋|楷体|小[一二三四五1-5]|[一二三四五1-5]号|[0-9]+(?:\.[0-9]+)?倍)`)

var normativeStandaloneSize = regexp.MustCompile(`(小[一二三四五1-5]|[一二三四五1-5])号`)
var normativeStandaloneCJKFont = regexp.MustCompile(`仿宋_GB2312|楷体_GB2312|宋体|黑体|仿宋|楷体`)
var requirementListPrefix = regexp.MustCompile(`^(?:[（(][0-9一二三四五六七八九十]+[）)]|[0-9一二三四五六七八九十]+[.．、])`)
var requirementExampleSuffix = regexp.MustCompile(`(?:示例|样例|例子)(?:如下)?(?:[（(][^）)]*[）)])?$`)
var requirementLineRange = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?倍?[~～\-—–至到][0-9]+(?:\.[0-9]+)?倍`)
var requirementSizeRange = regexp.MustCompile(`(?:小?[一二三四五六七八九十]|初)号?[~～\-—–至到](?:小?[一二三四五六七八九十]|初)号`)
var requirementIndentRange = regexp.MustCompile(`(?:首行|左|右|悬挂)缩进(?:[0-9]+(?:\.[0-9]+)?|[一二三四五六七八九十两])(?:个字符|字符|个字|字)?[~～\-—–至到](?:[0-9]+(?:\.[0-9]+)?|[一二三四五六七八九十两])(?:个字符|字符|个字|字)`)
var requirementAdaptiveFormulaLine = regexp.MustCompile(`^(?:(?:数学)?(?:公式|表达式)的?)?行(?:间)?距(?:可)?根据(?:该表达式)?需要(?:设置|采用)$`)
var requirementReviewPrefix = regexp.MustCompile(`^(?:经确认|用户审订补充)(?:[（(][^（）():：]{1,40}[）)])?[:：]`)
var requirementFormatValue = regexp.MustCompile(`字体|字号|行距|行间距|段前|段后|缩进|段首空|加粗|斜体|对齐|居中|居左|居右|[0-9]+(?:\.[0-9]+)?倍|多倍行(?:间)?距|(?:小?[一二三四五六七八九十1-5]|初)号|仿宋|楷体|宋体|黑体|TimesNewRoman|Arial|Calibri`)
var referenceTitleContentScope = regexp.MustCompile(`^(?:“参考文献”|「参考文献」|『参考文献』|"参考文献")(?:四个字|标题)(?:与章标题格式相同|格式与章标题相同)$`)
var tocContentPlacement = regexp.MustCompile(`^(?:另起一?页|另页)(?:排在|置于|位于|放在).*(?:摘要|正文)(?:页|部分)?(?:之前|之后|前|后)$`)
var tocContentHierarchy = regexp.MustCompile(`^(?:章|节|条|小节|附录)(?:、(?:章|节|条|小节|附录))*(?:分别)?按(?:相应|规定|各自)要求(?:标出|列出|编排)$`)

// Separate bounded measurements from independently stated properties. Neither
// endpoint is an exact requirement, while a neighboring font can be certain.
func splitRequirementRanges(text string) (string, string) {
	certain := text
	var ranges []string
	for _, measurement := range []struct {
		pattern *regexp.Regexp
		name    string
	}{{requirementLineRange, "行距"}, {requirementSizeRange, "字号"}, {requirementIndentRange, "缩进"}} {
		for _, match := range measurement.pattern.FindAllString(text, -1) {
			ranges = append(ranges, measurement.name+match)
		}
		certain = measurement.pattern.ReplaceAllString(certain, "")
	}
	return certain, strings.Join(ranges, "，")
}

// Strip list markers only; a decimal measurement such as 1.5倍 is not a list.
func requirementText(text string) string {
	text = strings.Join(strings.Fields(text), "")
	if prefix := requirementListPrefix.FindString(text); prefix != "" {
		rest := strings.TrimPrefix(text, prefix)
		if strings.HasSuffix(prefix, ".") && len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
			return text
		}
		return rest
	}
	return text
}

func requirementSectionRole(text string) string {
	text = strings.TrimRight(requirementText(text), "：:")
	for _, suffix := range []string{"格式说明", "格式要求", "书写格式", "格式描述"} {
		if !strings.HasSuffix(text, suffix) {
			continue
		}
		subject := strings.TrimSuffix(strings.TrimSuffix(text, suffix), "的")
		if roles, ok := normativeSubject(subject + "："); ok && len(roles) == 1 {
			return roles[0]
		}
	}
	return ""
}

func requirementExampleHeading(text string) bool {
	text = strings.TrimRight(requirementText(text), "：:")
	return len([]rune(text)) <= 65 && !strings.ContainsAny(text, "，,。；;") && requirementExampleSuffix.MatchString(text)
}

func globalLatinRequirement(text string) bool {
	text = requirementReviewPrefix.ReplaceAllString(text, "")
	return strings.HasPrefix(text, "英文和数字字体为") && !uncertainRequirementText(text)
}

// Content definitions can retain the subject without making a later format
// instruction optional merely because they mention alternative document types.
func normativeContentDescription(text string) bool {
	if requirementFormatValue.MatchString(text) {
		return false
	}
	for _, subject := range normativeSubjects {
		if !strings.HasPrefix(text, subject.text) {
			continue
		}
		predicate := strings.TrimPrefix(text, subject.text)
		for _, prefix := range []string{"应是", "应由", "是", "由", "包括", "包含"} {
			if strings.HasPrefix(predicate, prefix) {
				return true
			}
		}
		return false
	}
	return false
}

func exactLatinFontMention(text, font string) bool {
	compact := strings.ReplaceAll(font, " ", "")
	for offset := 0; offset < len(text); {
		at := strings.Index(text[offset:], compact)
		if at < 0 {
			return false
		}
		start := offset + at
		end := start + len(compact)
		asciiName := func(ch byte) bool {
			return ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-'
		}
		if (start == 0 || !asciiName(text[start-1])) && (end == len(text) || !asciiName(text[end])) {
			return true
		}
		offset = end
	}
	return false
}

func normativeSubject(text string) ([]string, bool) {
	remaining := requirementText(text)
	var roles []string
	for {
		matched := false
		for _, subject := range normativeSubjects {
			if strings.HasPrefix(remaining, subject.text) {
				roles = append(roles, subject.role)
				remaining = strings.TrimPrefix(remaining, subject.text)
				matched = true
				break
			}
		}
		if !matched {
			return nil, false
		}
		if len(remaining) > 0 && strings.ContainsRune("、和与及", []rune(remaining)[0]) {
			remaining = string([]rune(remaining)[1:])
			continue
		}
		// A caption's explicit placement still names the subject of following
		// formatting clauses; unrelated location prose is not a format subject.
		if len(roles) == 1 && (roles[0] == "table_caption" || roles[0] == "figure_caption") {
			placement := captionPlacementClause.FindStringSubmatch(requirementText(text))
			if len(placement) > 0 && placement[6] == "" && strings.HasPrefix(placement[2], "表") == strings.HasPrefix(placement[4], "表") {
				return roles, true
			}
		}
		return roles, normativePredicate.MatchString(strings.TrimPrefix(remaining, "的"))
	}
}

// uncertainRequirementText prevents examples, alternatives and suggestions
// from becoming mandatory values. Explicitly prohibiting bold is handled as
// a boolean instruction; a negative alignment does not imply an opposite one.
func uncertainRequirementText(text string) bool {
	if _, ranges := splitRequirementRanges(text); ranges != "" {
		return true
	}
	sizes, fonts := map[string]bool{}, map[string]bool{}
	for _, match := range normativeStandaloneSize.FindAllStringSubmatch(text, -1) {
		sizes[match[1]] = true
	}
	for _, font := range normativeStandaloneCJKFont.FindAllString(text, -1) {
		fonts[font] = true
	}
	if len(sizes) > 1 || len(fonts) > 1 {
		return true
	}
	latinCount := 0
	for _, font := range []string{"Times New Roman", "Arial", "Calibri"} {
		if exactLatinFontMention(text, font) {
			latinCount++
		}
	}
	if latinCount > 1 {
		return true
	}
	for _, marker := range []string{"或", "建议", "推荐", "可", "任选", "通常", "一般", "无需", "不要求", "不必", "例如", "比如", "视情况", "根据需要", "不是", "不为", "并非", "不宜", "不小于", "不大于", "不少于", "不多于", "不超过", "至少", "至多", "大于", "小于", "以上", "以下", "约为", "约用", "近似", "不居中", "不居左", "不居右", "不左对齐", "不右对齐", "不两端对齐", "不缩进", "不采用", "不使用", "不要", "不用", "不能"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	for _, marker := range []string{"不得", "不应", "禁止"} {
		if strings.Contains(text, marker) {
			if !strings.Contains(text, marker+"加粗") {
				return true
			}
			remainder := strings.ReplaceAll(text, marker+"加粗", "")
			for _, property := range []string{"号", "体", "行距", "倍", "缩进", "居中", "居左", "居右", "对齐", "斜体"} {
				if strings.Contains(remainder, property) {
					return true
				}
			}
		}
	}
	return false
}

func normativeRequirementClauses(text string) []normativeRequirementClause {
	if clauses, scoped := tableComponentFontClauses(text); scoped {
		return clauses
	}
	text = requirementText(text)
	if clauses, scoped := qualifiedTOCClauses(text); scoped {
		return clauses
	}
	var result []normativeRequirementClause
	var roles []string
	if strings.HasPrefix(text, "中文为") && strings.Contains(text, "首行缩进") || strings.HasPrefix(text, "中文字体为") && strings.Contains(text, "正文行距") {
		roles = []string{"body"}
	}
	uncertain := false
	parts := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) })
	for index, part := range parts {
		if len(roles) == 1 && roles[0] == "body" && strings.HasPrefix(part, "段落") {
			if alignment := strings.TrimPrefix(part, "段落"); bodyAlignmentInstruction.FindString(alignment) == alignment {
				part = alignment
			}
		}
		next, explicit := normativeSubject(part)
		// The immediately preceding quoted title identifies whose content is
		// meant; it does not authorize copying chapter-title formatting.
		if !explicit && index > 0 && strings.HasPrefix(part, "内容部分") && referenceTitleContentScope.MatchString(parts[index-1]) {
			next, explicit = []string{"references"}, true
			part = strings.TrimPrefix(part, "内容部分")
		}
		if explicit {
			roles = next
			uncertain = false
		} else if len(roles) == 1 && roles[0] == "toc_entry" && (tocContentPlacement.MatchString(part) || tocContentHierarchy.MatchString(part)) {
			// These clauses still describe the same TOC; an unrelated subject
			// remains a boundary for the following font instruction.
			continue
		} else if len(roles) == 0 || !normativeContinuation.MatchString(part) {
			// An unrecognized subject is a boundary, not a continuation of the
			// previous subject (for example a sentence about a table's contents).
			roles = nil
			continue
		}
		if explicit && normativeContentDescription(part) {
			continue
		}
		certainText, rangeText := splitRequirementRanges(part)
		rangeOnly := !uncertain && rangeText != "" && !uncertainRequirementText(certainText)
		// An adaptive equation line height does not make a separately stated
		// paragraph gap optional; broader suggestions keep their existing scope.
		adaptiveLineOnly := !uncertain && len(roles) == 1 && roles[0] == "formula" && requirementAdaptiveFormulaLine.MatchString(part)
		alternativeFollows := len(roles) == 1 && roles[0] == "formula" && index+1 < len(parts) && strings.HasPrefix(parts[index+1], "或")
		if !rangeOnly && !adaptiveLineOnly {
			uncertain = uncertain || uncertainRequirementText(part) || alternativeFollows
		}
		for _, role := range roles {
			if role == "formula" && strings.HasPrefix(part, "编号") {
				role = "formula_number"
			}
			if adaptiveLineOnly {
				result = append(result, normativeRequirementClause{Role: role, Text: part, Uncertain: true})
				continue
			}
			if rangeOnly {
				result = append(result,
					normativeRequirementClause{Role: role, Text: certainText},
					normativeRequirementClause{Role: role, Text: rangeText, Uncertain: true})
				continue
			}
			result = append(result, normativeRequirementClause{Role: role, Text: part, Uncertain: uncertain})
		}
	}
	return result
}

func blockUncertainNormativeProperties(profile *Profile, clause normativeRequirementClause, source string) {
	rule := profile.Styles[clause.Role]
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	names := []string{}
	text := clause.Text
	if normativeStandaloneCJKFont.MatchString(text) {
		names = append(names, "FontEastAsia")
	}
	_, captionPointSizeMention := captionPointFontSize(clause.Role, text)
	if normativeStandaloneSize.MatchString(text) || strings.Contains(text, "字号") || captionPointSizeMention {
		names = append(names, "FontSizeHalfPt")
	}
	if strings.Contains(text, "TimesNewRoman") || strings.Contains(text, "Arial") || strings.Contains(text, "Calibri") {
		names = append(names, "FontASCII", "FontHAnsi")
	}
	if strings.Contains(text, "倍") || strings.Contains(text, "行距") || strings.Contains(text, "行间距") {
		names = append(names, "Line", "LineRule")
	}
	for _, spacing := range []struct{ marker, field string }{{"段前", "Before"}, {"段后", "After"}} {
		if strings.Contains(text, spacing.marker) || strings.Contains(text, "段前后") {
			names = append(names, spacing.field+"Lines", spacing.field+"Twips")
		}
	}
	if strings.Contains(text, "缩进") {
		matched := false
		for _, indent := range []struct{ marker, field string }{{"首行", "FirstLine"}, {"左缩进", "Left"}, {"右缩进", "Right"}, {"悬挂", "Hanging"}} {
			if strings.Contains(text, indent.marker) {
				names = append(names, indent.field+"Chars", indent.field+"Twips")
				matched = true
			}
		}
		if !matched {
			names = append(names, "FirstLineChars", "FirstLineTwips", "LeftChars", "LeftTwips", "RightChars", "RightTwips", "HangingChars", "HangingTwips")
		}
	}
	if strings.Contains(text, "居中") || strings.Contains(text, "对齐") || strings.Contains(text, "居左") || strings.Contains(text, "居右") {
		names = append(names, "Alignment")
	}
	if strings.Contains(text, "加粗") {
		names = append(names, "Bold")
	}
	value := reflect.ValueOf(&rule).Elem()
	for _, name := range names {
		value.FieldByName(name).SetZero()
		if name == "Bold" {
			rule.BoldSet = false
			rule.BoldEvidence = "unresolved:explicit_requirement"
		}
		rule.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Source: "explicit_requirement: ambiguous_or_optional: " + source}
	}
	if len(names) > 0 {
		rule.Label = clause.Role
		rule.ReviewRequired = true
		profile.Styles[clause.Role] = rule
	}
}
