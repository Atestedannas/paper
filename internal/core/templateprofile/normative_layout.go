package templateprofile

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

var normativeHalfPoints = map[string]string{
	"小一": "48", "一": "52", "小二": "36", "二": "44", "小三": "30", "三": "32", "小四": "24", "四": "28", "小五": "18", "五": "21",
	"小1": "48", "1": "52", "小2": "36", "2": "44", "小3": "30", "3": "32", "小4": "24", "4": "28", "小5": "18", "5": "21",
}
var normativeLatinSize = regexp.MustCompile(`(小[一二三四五1-5]|[一二三四五1-5])号TimesNewRoman`)
var normativeMultipleLine = regexp.MustCompile(`(?:多倍行(?:间)?距\s*([0-9]+(?:\.[0-9]+)?)|([0-9]+(?:\.[0-9]+)?)\s*倍(?:行(?:间)?距)?)`)
var normativeFontSize = regexp.MustCompile(`(小[一二三四五]|[一二三四五])号?(仿宋_GB2312|楷体_GB2312|宋体|黑体|仿宋|楷体)|(小[1-5]|[1-5])号(仿宋_GB2312|楷体_GB2312|宋体|黑体|仿宋|楷体)`)
var normativeFontThenSize = regexp.MustCompile(`(仿宋_GB2312|楷体_GB2312|宋体|黑体|仿宋|楷体)(?:(小[一二三四五]|[一二三四五])号?|(小[1-5]|[1-5])号)`)
var normativeRoleClause = regexp.MustCompile(`^(正文(?:部分)?|中文摘要正文|摘要正文(?:内容)?|英文摘要正文|表题|图题|参考文献(?:正文)?|致谢正文)(?:应|须|必须)?(?:采用|使用|设置为|为|用|：|:)`)
var normativeExactLine = regexp.MustCompile(`固定(?:值|行距)?(?:为|：|:)?([0-9]+(?:\.[0-9]+)?)(?:磅|pt)`)
var normativeFirstIndent = regexp.MustCompile(`首行缩进\s*([0-9]+(?:\.[0-9]+)?|两|二)\s*(?:个字符|字符|个汉字|汉字|个字|字|格)|段首空\s*(两|二|2)\s*(?:格|字|个字|字符)|首行无缩进`)
var normativeFormulaClause = regexp.MustCompile(`^(?:数学)?公式(?:应|须)?(?:居中|采用居中|为|：|:)`)
var normativeFormulaNumberClause = regexp.MustCompile(`^公式编号(?:应|须)?(?:右对齐|居右|为|：|:)`)
var normativeHeadingExample = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+){0,2})[×X]+[（(]`)
var normativeRightIndent = regexp.MustCompile(`右缩进([0-9]+|两|二)(?:个字|字符)`)
var normativeLeftIndent = regexp.MustCompile(`左缩进([0-9]+|两|二)(?:个字符|个字|字符|字)`)
var normativeLatinFont = regexp.MustCompile(`英文和数字字体为\s*([A-Za-z][A-Za-z0-9 -]*[A-Za-z0-9])`)
var normativeExplicitSize = regexp.MustCompile(`字号(?:为|：|:)?(小[一二三四五1-5]|[一二三四五1-5])(?:号|$)`)
var normativeParagraphSpacing = regexp.MustCompile(`段(前|后)(?:(?:、|和|及)段(前|后)|(后))?(?:间距)?(?:均)?(?:为|：|:)?([0-9]+(?:\.[0-9]+)?)(行|磅|pt)`)
var normativeBodyRightPage = regexp.MustCompile(`(?:^|[，,。；;])正文部分应从另页右页开始(?:[，,。；;]|$)`)
var normativeChapterNewPage = regexp.MustCompile(`(?:^|[，,。；;])每一章应另起页(?:[，,。；;]|$)`)
var normativeHeaderMargin = regexp.MustCompile(`(?i)页眉(?:距(?:离|边界)?)?(?:为|[:：])?([0-9]+(?:\.[0-9]+)?)(?:厘米|cm)`)
var normativeFooterMargin = regexp.MustCompile(`(?i)页脚(?:距(?:离|边界)?)?(?:为|[:：])?([0-9]+(?:\.[0-9]+)?)(?:厘米|cm)`)

// applyNormativeLayout reads the current guide, not a school-specific preset.
// Explicit prose describes the intended layout; incidental sample properties
// (for example centering with a large first-line indent) are not that contract.
func applyNormativeLayout(profile *Profile, guide, sample []paragraph) {
	applyNormativeCaptionPositions(profile, guide)
	set := func(role, property, value, source string) {
		rule := profile.Styles[role]
		rule.Label = role
		if rule.PropertyEvidence == nil {
			rule.PropertyEvidence = map[string]PropertyEvidence{}
		}
		previous := rule.PropertyEvidence[property]
		if strings.HasPrefix(previous.Source, "explicit_requirement:") && (previous.State == "conflict" || previous.Value != value) {
			reflect.ValueOf(&rule).Elem().FieldByName(property).SetString("")
			rule.PropertyEvidence[property] = PropertyEvidence{State: "conflict", Source: previous.Source + " | " + source}
			rule.ReviewRequired = true
			profile.Styles[role] = rule
			return
		}
		reflect.ValueOf(&rule).Elem().FieldByName(property).SetString(value)
		rule.PropertyEvidence[property] = PropertyEvidence{State: "resolved", Value: value, Source: "explicit_requirement: " + source}
		profile.Styles[role] = rule
	}
	font := func(role, text, source string) {
		if source == "" {
			source = text
		}
		var sizeToken, fontToken string
		if raw := normativeFontSize.FindStringSubmatch(text); len(raw) == 5 {
			if raw[1] != "" {
				sizeToken, fontToken = raw[1], raw[2]
			} else {
				sizeToken, fontToken = raw[3], raw[4]
			}
		} else if rev := normativeFontThenSize.FindStringSubmatch(text); len(rev) == 4 {
			fontToken = rev[1]
			if rev[2] != "" {
				sizeToken = rev[2]
			} else {
				sizeToken = rev[3]
			}
		}
		if sizeToken != "" && fontToken != "" {
			sizes := normativeHalfPoints
			set(role, "FontEastAsia", fontToken, source)
			set(role, "FontEastAsiaTheme", "", source)
			set(role, "FontSizeHalfPt", sizes[sizeToken], source)
		} else {
			if fonts := normativeStandaloneCJKFont.FindAllString(text, -1); len(fonts) == 1 {
				set(role, "FontEastAsia", fonts[0], source)
				set(role, "FontEastAsiaTheme", "", source)
			}
			if sizes := normativeStandaloneSize.FindAllStringSubmatch(text, -1); len(sizes) == 1 {
				set(role, "FontSizeHalfPt", normativeHalfPoints[sizes[0][1]], source)
			} else if size := normativeExplicitSize.FindStringSubmatch(text); len(size) == 2 {
				set(role, "FontSizeHalfPt", normativeHalfPoints[size[1]], source)
			}
		}
	}
	clearIndent := func(role string) {
		rule := profile.Styles[role]
		for _, name := range []string{"FirstLineChars", "FirstLineTwips"} {
			// Centering cannot cancel an independently stated indent or conflict.
			evidence := rule.PropertyEvidence[name]
			if strings.HasPrefix(evidence.Source, "explicit_requirement:") || evidence.State == "conflict" || evidence.State == "conflicting_samples" || evidence.State == "mixed" || evidence.State == "unresolved" || evidence.Source == "invalid_or_missing_style" {
				continue
			}
			reflect.ValueOf(&rule).Elem().FieldByName(name).SetString("")
			delete(rule.PropertyEvidence, name)
		}
		profile.Styles[role] = rule
	}
	guideText := ""
	hasGeneralRequirements := false
	headerMargins := map[string]bool{}
	footerMargins := map[string]bool{}
	collectRunningMargin := func(pattern *regexp.Regexp, clause string, dst map[string]bool) {
		for _, m := range pattern.FindAllStringSubmatch(clause, -1) {
			if len(m) != 2 {
				continue
			}
			cm, err := strconv.ParseFloat(m[1], 64)
			if err != nil || cm < 0.3 || cm > 5.0 {
				continue
			}
			dst[strconv.Itoa(int(cm*567+0.5))] = true
		}
	}
	for _, p := range guide {
		guideText += p.Text + "\n"
		for _, clause := range strings.FieldsFunc(requirementText(p.Text), func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) }) {
			if uncertainRequirementText(clause) {
				continue
			}
			collectRunningMargin(normativeHeaderMargin, clause, headerMargins)
			collectRunningMargin(normativeFooterMargin, clause, footerMargins)
		}
	}
	if len(headerMargins) == 1 {
		for twips := range headerMargins {
			profile.PageSetup.HeaderMarginTwips = twips
		}
	}
	if len(footerMargins) == 1 {
		for twips := range footerMargins {
			profile.PageSetup.FooterMarginTwips = twips
		}
	}
	for _, p := range guide {
		text := requirementText(p.Text)
		clauses := normativeRequirementClauses(p.Text)
		for _, requirement := range clauses {
			role, clause := requirement.Role, requirement.Text
			if requirement.Uncertain {
				blockUncertainNormativeProperties(profile, requirement, p.Text)
				continue
			}
			font(role, clause, requirement.Source)
			if pointSize, mentioned := captionPointFontSize(role, clause); mentioned {
				if pointSize != "" {
					set(role, "FontSizeHalfPt", pointSize, p.Text)
				} else {
					blockUncertainNormativeProperties(profile, normativeRequirementClause{Role: role, Text: "字号"}, p.Text)
				}
			}
			latinFont := ""
			for _, candidate := range []string{"Times New Roman", "Arial", "Calibri"} {
				if exactLatinFontMention(clause, candidate) {
					latinFont = candidate
				}
			}
			if latinFont != "" {
				set(role, "FontASCII", latinFont, p.Text)
				set(role, "FontHAnsi", latinFont, p.Text)
				set(role, "FontASCIITheme", "", p.Text)
				set(role, "FontHAnsiTheme", "", p.Text)
				if m := normativeLatinSize.FindStringSubmatch(clause); len(m) == 2 {
					set(role, "FontSizeHalfPt", normativeHalfPoints[m[1]], p.Text)
				}
			} else if strings.Contains(clause, "Arial") || strings.Contains(clause, "Calibri") || strings.Contains(clause, "TimesNewRoman") {
				rule := profile.Styles[role]
				if rule.PropertyEvidence == nil {
					rule.PropertyEvidence = map[string]PropertyEvidence{}
				}
				rule.FontASCII, rule.FontHAnsi = "", ""
				for _, name := range []string{"FontASCII", "FontHAnsi"} {
					rule.PropertyEvidence[name] = PropertyEvidence{State: "unresolved", Source: "explicit_requirement: unsupported_font_name: " + p.Text}
				}
				rule.ReviewRequired = true
				profile.Styles[role] = rule
			}
			if strings.Contains(clause, "居中") {
				set(role, "Alignment", "center", p.Text)
			}
			if strings.Contains(clause, "居左") {
				set(role, "Alignment", "left", p.Text)
			}
			if strings.Contains(clause, "左对齐") {
				set(role, "Alignment", "left", p.Text)
			}
			if (strings.Contains(clause, "右对齐") || strings.Contains(clause, "居右")) && !(role == "formula" && strings.Contains(clause, "编号右对齐")) {
				set(role, "Alignment", "right", p.Text)
			}
			if strings.Contains(clause, "两端对齐") {
				set(role, "Alignment", "both", p.Text)
			}
			if role == "formula_number" && (strings.Contains(clause, "右对齐") || strings.Contains(clause, "居右")) {
				set(role, "Alignment", "right", p.Text)
			}
			if role == "formula" && strings.Contains(clause, "编号右对齐") {
				set("formula_number", "Alignment", "right", p.Text)
			}
			if m := normativeMultipleLine.FindStringSubmatch(clause); len(m) == 3 {
				rawMultiple := m[1]
				if rawMultiple == "" {
					rawMultiple = m[2]
				}
				multiple, err := strconv.ParseFloat(rawMultiple, 64)
				if err == nil && multiple > 0 && multiple <= 10 {
					set(role, "Line", strconv.Itoa(int(multiple*240+0.5)), p.Text)
					set(role, "LineRule", "auto", p.Text)
				}
			}
			if clause == "单倍行距" {
				set(role, "Line", "240", p.Text)
				set(role, "LineRule", "auto", p.Text)
			}
			if m := bodyPointLineInstruction.FindStringSubmatch(clause); len(m) == 3 && m[1] == "最小值" {
				if points, err := strconv.ParseFloat(m[2], 64); err == nil && points > 0 && points <= 100 {
					set(role, "Line", strconv.Itoa(int(points*20+0.5)), p.Text)
					set(role, "LineRule", "atLeast", p.Text)
				}
			}
			if m := normativeExactLine.FindStringSubmatch(clause); len(m) == 2 {
				if points, err := strconv.ParseFloat(m[1], 64); err == nil && points > 0 && points <= 100 {
					set(role, "Line", strconv.Itoa(int(points*20+0.5)), p.Text)
					set(role, "LineRule", "exact", p.Text)
				}
			}
			for _, spacing := range normativeParagraphSpacing.FindAllStringSubmatch(clause, -1) {
				amount, err := strconv.ParseFloat(spacing[4], 64)
				if err != nil || amount < 0 || amount > 100 {
					continue
				}
				unit, other, scale := "Twips", "Lines", 20.0
				if spacing[5] == "行" {
					unit, other, scale = "Lines", "Twips", 100
				}
				for _, position := range spacing[1:4] {
					if position == "" {
						continue
					}
					field := map[string]string{"前": "Before", "后": "After"}[position]
					set(role, field+unit, strconv.Itoa(int(amount*scale+0.5)), p.Text)
					set(role, field+other, "", p.Text)
				}
			}
			if m := normativeFirstIndent.FindStringSubmatch(clause); len(m) == 3 {
				count := m[1]
				if count == "" {
					count = m[2]
				}
				if count == "" {
					count = "0"
				}
				if count == "两" || count == "二" {
					count = "2"
				}
				if chars, err := strconv.ParseFloat(count, 64); err == nil && chars >= 0 && chars <= 10 {
					set(role, "FirstLineChars", strconv.Itoa(int(chars*100+0.5)), p.Text)
					set(role, "FirstLineTwips", "", p.Text)
					set(role, "HangingChars", "", p.Text)
					set(role, "HangingTwips", "", p.Text)
				}
			}
			for _, indent := range []struct {
				pattern *regexp.Regexp
				field   string
			}{{normativeRightIndent, "Right"}, {normativeLeftIndent, "Left"}} {
				if m := indent.pattern.FindStringSubmatch(clause); len(m) == 2 {
					count := strings.NewReplacer("两", "2", "二", "2").Replace(m[1])
					if n, err := strconv.Atoi(count); err == nil && n >= 0 && n <= 10 {
						set(role, indent.field+"Chars", strconv.Itoa(n*100), p.Text)
						set(role, indent.field+"Twips", "", p.Text)
					}
				}
			}
			if strings.Contains(clause, "加粗") {
				r := profile.Styles[role]
				if r.PropertyEvidence == nil {
					r.PropertyEvidence = map[string]PropertyEvidence{}
				}
				bold := !strings.Contains(clause, "不加粗") && !strings.Contains(clause, "不应加粗") && !strings.Contains(clause, "不得加粗") && !strings.Contains(clause, "禁止加粗") && !strings.Contains(clause, "非加粗")
				value := strconv.FormatBool(bold)
				old := r.PropertyEvidence["Bold"]
				source := "explicit_requirement: " + p.Text
				if strings.HasPrefix(old.Source, "explicit_requirement:") && (old.State == "conflict" || old.Value != value) {
					r.Bold, r.BoldSet, r.BoldEvidence = false, false, "conflict:explicit_requirements"
					r.PropertyEvidence["Bold"] = PropertyEvidence{State: "conflict", Source: old.Source + " | " + source}
					r.ReviewRequired = true
				} else {
					r.Bold, r.BoldSet, r.BoldEvidence = bold, true, source
					r.PropertyEvidence["Bold"] = PropertyEvidence{State: "resolved", Value: value, Source: source}
				}
				profile.Styles[role] = r
			}
		}
		// Legacy special layouts must obey the same language constraints.
		if uncertainRequirementText(text) {
			if strings.Contains(text, "凡打印的") && strings.Contains(text, "字体为") {
				for _, role := range []string{"body", "abstract_body", "acknowledgements"} {
					blockUncertainNormativeProperties(profile, normativeRequirementClause{Role: role, Text: text}, p.Text)
				}
			}
			continue
		}
		if m := normativeLatinFont.FindStringSubmatch(p.Text); len(m) == 2 && len(clauses) == 0 && globalLatinRequirement(text) {
			for role := range profile.Styles {
				if strings.HasPrefix(role, "cover") {
					continue
				}
				set(role, "FontASCII", strings.TrimSpace(m[1]), p.Text)
				set(role, "FontHAnsi", strings.TrimSpace(m[1]), p.Text)
				set(role, "FontASCIITheme", "", p.Text)
				set(role, "FontHAnsiTheme", "", p.Text)
			}
		}
		if strings.Contains(text, "一级标题之间换页") || normativeChapterNewPage.MatchString(text) {
			if profile.Sections == nil {
				profile.Sections = map[string]SectionRule{}
			}
			profile.Sections["heading_1"] = SectionRule{Label: "heading_1", PageBreakBefore: true, DetectedFrom: "explicit_requirement: " + text}
		}
		if strings.Contains(text, "主体部分必须由另页右页开始") || normativeBodyRightPage.MatchString(text) {
			if profile.Sections == nil {
				profile.Sections = map[string]SectionRule{}
			}
			rule := profile.Sections["body_start"]
			rule.Label, rule.PageBreakBefore = "body_start", true
			rule.SectionBreak, rule.SectionBreakType = true, "oddPage"
			rule.DetectedFrom = "explicit_requirement: " + text
			profile.Sections["body_start"] = rule
		}
		if strings.Contains(text, "凡打印的") && strings.Contains(text, "字体为") {
			hasGeneralRequirements = true
			for _, role := range []string{"body", "abstract_body", "acknowledgements"} {
				font(role, text, "")
			}
			if m := bodyPointLineInstruction.FindStringSubmatch(text); len(m) == 3 && m[1] == "固定值" {
				points, err := strconv.ParseFloat(m[2], 64)
				if err == nil && points > 0 && points <= 100 {
					for role := range profile.Styles {
						if strings.HasPrefix(role, "cover") {
							continue
						}
						set(role, "Line", strconv.Itoa(int(points*20)), text)
						set(role, "LineRule", "exact", text)
					}
				}
			}
		}
		if p.InTable {
			if m := normativeHeadingExample.FindStringSubmatch(text); len(m) == 2 {
				role := "heading_" + strconv.Itoa(strings.Count(m[1], ".")+1)
				font(role, text, "")
				if strings.Contains(text, "居左") {
					set(role, "Alignment", "left", text)
				}
				if strings.Contains(text, "居中") {
					set(role, "Alignment", "center", text)
				}
				if m := normativeRightIndent.FindStringSubmatch(text); len(m) == 2 {
					n, err := strconv.Atoi(strings.NewReplacer("两", "2", "二", "2").Replace(m[1]))
					if err == nil && n <= 10 {
						set(role, "RightChars", strconv.Itoa(n*100), text)
						set(role, "RightTwips", "", text)
						clearIndent(role)
					}
				}
			}
		}
		for _, pair := range [][2]string{{"table_caption", "表序和表题置于表格上方中间位置"}, {"figure_caption", "图序和图题置于图下方中间位置"}} {
			if strings.Contains(text, pair[1]) {
				font(pair[0], text, "")
				set(pair[0], "Alignment", "center", text)
				clearIndent(pair[0])
			}
		}
		if strings.HasPrefix(text, "参考文献应是") {
			font("references", text, "")
		}
	}
	if hasGeneralRequirements {
		for role, rule := range profile.Styles {
			if !strings.Contains(guideText, "复杂文本字体") {
				rule.FontCS, rule.FontCSTheme = "", ""
				delete(rule.PropertyEvidence, "FontCS")
				delete(rule.PropertyEvidence, "FontCSTheme")
			}
			if !strings.Contains(guideText, "孤行控制") {
				rule.WidowControlSet = false
				delete(rule.PropertyEvidence, "WidowControl")
			}
			profile.Styles[role] = rule
		}
	}
	for i, p := range sample {
		role := ""
		switch normalizeLabel(p.Text) {
		case "参考文献":
			role = "references_title"
		case "致谢":
			role = "acknowledgements_title"
		}
		if role == "" || i == 0 || strings.TrimSpace(sample[i-1].Text) != "" {
			continue
		}
		annotation := sample[i-1].InstructionText
		if strings.Contains(annotation, "居中") && !strings.Contains(annotation, "居左") && !strings.Contains(annotation, "两端对齐") {
			set(role, "Alignment", "center", annotation)
			clearIndent(role)
		}
	}
	extractKeywordSeparatorsFromGuide(profile, guide)
}

func extractKeywordSeparatorsFromGuide(profile *Profile, guide []paragraph) {
	if profile == nil {
		return
	}
	for _, p := range guide {
		compact := strings.Join(strings.Fields(p.Text), "")
		lower := strings.ToLower(compact)
		if compact == "" {
			continue
		}
		mentionsCN := strings.Contains(compact, "关键词") && !strings.Contains(compact, "英文关键词")
		mentionsEN := strings.Contains(compact, "英文关键词") || strings.Contains(lower, "keywords")
		if mentionsEN {
			if strings.Contains(compact, "KEY WORDS大写") || strings.Contains(compact, "“KEY WORDS”大写") || strings.Contains(compact, "KEYWORDS") && strings.Contains(p.Text, "KEY WORDS") && strings.Contains(compact, "大写") {
				if profile.RulePack.KeywordLabelEN == "" {
					profile.RulePack.KeywordLabelEN = "KEY WORDS"
				}
			} else if strings.Contains(p.Text, "KEYWORDS") && strings.Contains(compact, "大写") && profile.RulePack.KeywordLabelEN == "" {
				profile.RulePack.KeywordLabelEN = "KEYWORDS"
			}
			if strings.Contains(compact, "英文分号") || strings.Contains(compact, "半角分号") || strings.Contains(compact, "用‘;’") || strings.Contains(compact, `用";"`) || strings.Contains(compact, "分号间隔") || strings.Contains(compact, "分号分隔") || strings.Contains(compact, "分号隔开") {
				if profile.RulePack.KeywordSeparatorEN == "" {
					profile.RulePack.KeywordSeparatorEN = "; "
				}
			} else if strings.Contains(compact, "英文逗号和两个空格") || strings.Contains(compact, "逗号和两个空格") {
				if profile.RulePack.KeywordSeparatorEN == "" {
					profile.RulePack.KeywordSeparatorEN = ",  "
				}
			} else if strings.Contains(compact, "英文逗号") || strings.Contains(compact, "半角逗号") || strings.Contains(compact, "逗号间隔") || strings.Contains(compact, "逗号分隔") || strings.Contains(compact, "逗号隔开") {
				if profile.RulePack.KeywordSeparatorEN == "" {
					profile.RulePack.KeywordSeparatorEN = ", "
				}
			} else if strings.Contains(compact, "两个空格") || strings.Contains(compact, "2个空格") || strings.Contains(compact, "两格空格") {
				if profile.RulePack.KeywordSeparatorEN == "" {
					profile.RulePack.KeywordSeparatorEN = "  "
				}
			}
		}
		if mentionsCN {
			if strings.Contains(compact, "中文分号") || strings.Contains(compact, "用‘；’") || strings.Contains(compact, `用"；"`) || strings.Contains(compact, "分号间隔") || strings.Contains(compact, "分号分隔") || strings.Contains(compact, "分号隔开") || strings.Contains(compact, "用分号") {
				if profile.RulePack.KeywordSeparatorCN == "" {
					profile.RulePack.KeywordSeparatorCN = "；"
				}
			} else if strings.Contains(compact, "顿号") || strings.Contains(compact, "‘、’") || strings.Contains(compact, `“、”`) {
				if profile.RulePack.KeywordSeparatorCN == "" {
					profile.RulePack.KeywordSeparatorCN = "、"
				}
			} else if strings.Contains(compact, "中文逗号") || strings.Contains(compact, "全角逗号") || strings.Contains(compact, "用‘，’") || strings.Contains(compact, `用"，"`) || strings.Contains(compact, "逗号间隔") || strings.Contains(compact, "逗号分隔") || strings.Contains(compact, "逗号隔开") {
				if profile.RulePack.KeywordSeparatorCN == "" {
					profile.RulePack.KeywordSeparatorCN = "，"
				}
			} else if strings.Contains(compact, "全角空格") {
				if profile.RulePack.KeywordSeparatorCN == "" {
					profile.RulePack.KeywordSeparatorCN = "\u3000"
				}
			} else if strings.Contains(compact, "两个空格") || strings.Contains(compact, "2个空格") || strings.Contains(compact, "空两格") {
				if profile.RulePack.KeywordSeparatorCN == "" {
					profile.RulePack.KeywordSeparatorCN = "  "
				}
			} else if strings.Contains(compact, "空格间隔") || strings.Contains(compact, "空格分隔") || strings.Contains(compact, "空格隔开") || strings.Contains(compact, "用空格") {
				if profile.RulePack.KeywordSeparatorCN == "" {
					profile.RulePack.KeywordSeparatorCN = " "
				}
			}
		}
	}
}
