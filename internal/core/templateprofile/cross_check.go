package templateprofile

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
)

type explicitFieldExpectation struct {
	value  string
	source string
}

// CrossCheckExplicitRulesAgainstSamples 对“显式规范（气泡/审阅批注/明文要求）”与“范例采样规则”执行双源交叉校验：
// 1. 保留最高优先级的 user_reviewed_requirement 不被覆盖；
// 2. 一旦采样得出的属性与一致性的显式规范冲突（例如封面表把 table_body 污染为 36/加粗），记录 RuleConflict 并以显式规范覆盖；
// 3. 若显式规范存在但采样缺失某些属性，则自动补全；
// 4. 对核心正文/表体/参考文献/致谢/摘要正文执行离群大字号（>=32 half-pt）防护。
func CrossCheckExplicitRulesAgainstSamples(profile *Profile, bindings []CalloutRoleBinding) {
	if profile == nil || profile.Styles == nil {
		return
	}

	// 1. 汇聚各角色各属性在显式批注/气泡中的规范要求，若同一角色同属性存在互相矛盾的多条显式标注则保持保守不覆盖
	roleProps := collectConsistentExplicitExpectations(bindings)

	seenConflicts := indexExistingConflicts(profile.Conflicts)
	appendConflict := func(role, prop, req, sample, evidence string) {
		key := role + "|" + prop + "|" + req + "|" + sample
		if seenConflicts[key] {
			return
		}
		seenConflicts[key] = true
		profile.Conflicts = append(profile.Conflicts, RuleConflict{
			Role:        role,
			Property:    prop,
			Requirement: req,
			Sample:      sample,
			Evidence:    evidence,
		})
	}

	// 2. 逐角色逐属性执行显式规范 vs 采样值交叉校验
	for role, expectedMap := range roleProps {
		rule := profile.Styles[role]
		if rule.Label == "" {
			rule.Label = role
		}
		rule.PropertyEvidence = maps.Clone(rule.PropertyEvidence)
		if rule.PropertyEvidence == nil {
			rule.PropertyEvidence = map[string]PropertyEvidence{}
		}
		changed := false
		for prop, exp := range expectedMap {
			if strings.HasPrefix(rule.PropertyEvidence[prop].Source, "user_reviewed_requirement:") {
				continue
			}
			curVal := styleRuleStringProperty(&rule, prop)
			if curVal == "" {
				applyCheckedExplicitProperty(&rule, prop, exp.value, "explicit_cross_check_fill:"+exp.source)
				changed = true
				continue
			}
			if !explicitValuesEquivalent(prop, curVal, exp.value) {
				appendConflict(role, prop, exp.value, curVal, "explicit_cross_check:"+exp.source)
				applyCheckedExplicitProperty(&rule, prop, exp.value, "explicit_cross_check_override:"+exp.source)
				changed = true
			}
		}
		if changed {
			refreshReviewRequiredFromEvidence(&rule)
			profile.Styles[role] = rule
		}
	}

	// 3. 内容型角色离群大字号保护（防止无显式批注时封面大标题或表格标题污染正文/表内文字）
	outlierFallbacks := map[string]string{
		"table_body":       "21",
		"references":       "21",
		"acknowledgements": "21",
		"body":             "24",
		"abstract_body":    "24",
		"abstract_en_body": "24",
	}
	for role, safeSize := range outlierFallbacks {
		rule, ok := profile.Styles[role]
		if !ok || strings.TrimSpace(rule.FontSizeHalfPt) == "" {
			continue
		}
		evSrc := ""
		if rule.PropertyEvidence != nil {
			evSrc = rule.PropertyEvidence["FontSizeHalfPt"].Source
		}
		if isProtectedExplicitSizeSource(evSrc) {
			continue
		}
		szVal, err := strconv.Atoi(strings.TrimSpace(rule.FontSizeHalfPt))
		if err != nil || szVal < 32 {
			continue
		}
		rule.PropertyEvidence = maps.Clone(rule.PropertyEvidence)
		if rule.PropertyEvidence == nil {
			rule.PropertyEvidence = map[string]PropertyEvidence{}
		}
		appendConflict(role, "FontSizeHalfPt", safeSize, rule.FontSizeHalfPt, "outlier_large_font_guard")
		applyCheckedExplicitProperty(&rule, "FontSizeHalfPt", safeSize, "outlier_large_font_guard:"+rule.FontSizeHalfPt)
		refreshReviewRequiredFromEvidence(&rule)
		profile.Styles[role] = rule
	}
}

func collectConsistentExplicitExpectations(bindings []CalloutRoleBinding) map[string]map[string]explicitFieldExpectation {
	type rawExpect struct {
		val    string
		source string
		mixed  bool
	}
	raw := map[string]map[string]*rawExpect{}
	addProp := func(role, prop, val, src string) {
		val = strings.TrimSpace(val)
		if role == "" || val == "" {
			return
		}
		byProp := raw[role]
		if byProp == nil {
			byProp = map[string]*rawExpect{}
			raw[role] = byProp
		}
		cur := byProp[prop]
		if cur == nil {
			byProp[prop] = &rawExpect{val: val, source: src}
			return
		}
		if !explicitValuesEquivalent(prop, cur.val, val) {
			cur.mixed = true
		}
	}

	for _, b := range bindings {
		src := "callout_requirement:" + b.CalloutText
		roles := []string{b.Role}
		if b.Role == "heading_1" {
			roles = append(roles, "body_start")
		}
		for _, role := range roles {
			addProp(role, "FontEastAsia", b.Parsed.FontEastAsia, src)
			if b.Parsed.FontASCII != "" {
				addProp(role, "FontASCII", b.Parsed.FontASCII, src)
			}
			if !isOutlierExplicitContentSize(role, b.Parsed.FontSizeHalfPt) {
				addProp(role, "FontSizeHalfPt", b.Parsed.FontSizeHalfPt, src)
			}
			if b.Parsed.BoldSet {
				addProp(role, "Bold", strconv.FormatBool(b.Parsed.Bold), src)
			}
			addProp(role, "Alignment", b.Parsed.Alignment, src)
			addProp(role, "FirstLineChars", b.Parsed.FirstLineChars, src)
			addProp(role, "LeftChars", b.Parsed.LeftChars, src)
			addProp(role, "HangingChars", b.Parsed.HangingChars, src)
			if b.Parsed.Line != "" && b.Parsed.LineRule != "" {
				addProp(role, "Line", b.Parsed.Line, src)
				addProp(role, "LineRule", b.Parsed.LineRule, src)
			}
			addProp(role, "BeforeLines", b.Parsed.BeforeLines, src)
			addProp(role, "AfterLines", b.Parsed.AfterLines, src)
		}
	}

	out := map[string]map[string]explicitFieldExpectation{}
	for role, byProp := range raw {
		for prop, exp := range byProp {
			if exp.mixed {
				continue
			}
			if out[role] == nil {
				out[role] = map[string]explicitFieldExpectation{}
			}
			out[role][prop] = explicitFieldExpectation{value: exp.val, source: exp.source}
		}
	}
	return out
}

func indexExistingConflicts(conflicts []RuleConflict) map[string]bool {
	out := make(map[string]bool, len(conflicts))
	for _, c := range conflicts {
		out[c.Role+"|"+c.Property+"|"+c.Requirement+"|"+c.Sample] = true
	}
	return out
}

func styleRuleStringProperty(rule *StyleRule, prop string) string {
	if rule == nil {
		return ""
	}
	switch prop {
	case "FontEastAsia":
		return strings.TrimSpace(rule.FontEastAsia)
	case "FontASCII":
		return strings.TrimSpace(rule.FontASCII)
	case "FontSizeHalfPt":
		return strings.TrimSpace(rule.FontSizeHalfPt)
	case "Bold":
		if !rule.BoldSet {
			return ""
		}
		return strconv.FormatBool(rule.Bold)
	case "Alignment":
		return strings.TrimSpace(rule.Alignment)
	case "FirstLineChars":
		return strings.TrimSpace(rule.FirstLineChars)
	case "LeftChars":
		return strings.TrimSpace(rule.LeftChars)
	case "HangingChars":
		return strings.TrimSpace(rule.HangingChars)
	case "Line":
		return strings.TrimSpace(rule.Line)
	case "LineRule":
		return strings.TrimSpace(rule.LineRule)
	case "BeforeLines":
		return strings.TrimSpace(rule.BeforeLines)
	case "AfterLines":
		return strings.TrimSpace(rule.AfterLines)
	default:
		return ""
	}
}

func applyCheckedExplicitProperty(rule *StyleRule, prop, val, src string) {
	if rule == nil {
		return
	}
	if rule.PropertyEvidence == nil {
		rule.PropertyEvidence = map[string]PropertyEvidence{}
	}
	setEv := func(p, v string) {
		rule.PropertyEvidence[p] = PropertyEvidence{Value: v, State: "resolved", Source: src}
	}
	switch prop {
	case "FontEastAsia":
		rule.FontEastAsia = val
		setEv(prop, val)
		clearSupersededFontThemeEvidence(rule, "FontEastAsia")
	case "FontASCII":
		rule.FontASCII = val
		rule.FontHAnsi = val
		setEv("FontASCII", val)
		setEv("FontHAnsi", val)
		clearSupersededFontThemeEvidence(rule, "FontASCII")
		clearSupersededFontThemeEvidence(rule, "FontHAnsi")
	case "FontSizeHalfPt":
		rule.FontSizeHalfPt = val
		rule.ComplexSizeHalfPt = val
		setEv("FontSizeHalfPt", val)
		setEv("ComplexSizeHalfPt", val)
	case "Bold":
		b := strings.EqualFold(val, "true")
		rule.Bold = b
		rule.BoldSet = true
		rule.BoldEvidence = src
		setEv("Bold", fmt.Sprintf("%t", b))
	case "Alignment":
		rule.Alignment = val
		setEv(prop, val)
	case "FirstLineChars":
		rule.FirstLineChars = val
		setEv(prop, val)
		clearSupersededPartnerEvidence(rule, "FirstLineChars", "FirstLineTwips")
	case "LeftChars":
		rule.LeftChars = val
		setEv(prop, val)
		clearSupersededPartnerEvidence(rule, "LeftChars", "LeftTwips")
		if !strings.HasPrefix(rule.PropertyEvidence["FirstLineChars"].Source, "user_reviewed_requirement:") {
			rule.FirstLineChars = ""
			setEv("FirstLineChars", "")
		}
		if !strings.HasPrefix(rule.PropertyEvidence["FirstLineTwips"].Source, "user_reviewed_requirement:") {
			rule.FirstLineTwips = ""
			setEv("FirstLineTwips", "")
		}
	case "HangingChars":
		rule.HangingChars = val
		setEv(prop, val)
		clearSupersededPartnerEvidence(rule, "HangingChars", "HangingTwips")
	case "Line":
		rule.Line = val
		setEv(prop, val)
	case "LineRule":
		rule.LineRule = val
		setEv(prop, val)
	case "BeforeLines":
		rule.BeforeLines = val
		setEv(prop, val)
		if val == "0" {
			rule.BeforeTwips = "0"
			setEv("BeforeTwips", "0")
		} else {
			clearSupersededPartnerEvidence(rule, "BeforeLines", "BeforeTwips")
		}
	case "AfterLines":
		rule.AfterLines = val
		setEv(prop, val)
		if val == "0" {
			rule.AfterTwips = "0"
			setEv("AfterTwips", "0")
		} else {
			clearSupersededPartnerEvidence(rule, "AfterLines", "AfterTwips")
		}
	}
}

func explicitValuesEquivalent(prop, a, b string) bool {
	na := strings.TrimSpace(strings.Split(a, ";")[0])
	nb := strings.TrimSpace(strings.Split(b, ";")[0])
	if prop == "FontASCII" || prop == "Bold" || prop == "Alignment" || prop == "LineRule" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

func isOutlierExplicitContentSize(role, halfPt string) bool {
	switch role {
	case "table_body", "body", "references", "acknowledgements", "abstract_body", "abstract_en_body":
	default:
		return false
	}
	v, err := strconv.Atoi(strings.TrimSpace(halfPt))
	return err == nil && v >= 32
}

func isProtectedExplicitSizeSource(src string) bool {
	for _, prefix := range []string{
		"user_reviewed_requirement:",
		"explicit_requirement:",
		"callout_requirement:",
		"explicit_cross_check_override:",
		"explicit_cross_check_fill:",
	} {
		if strings.HasPrefix(src, prefix) {
			return true
		}
	}
	return false
}
