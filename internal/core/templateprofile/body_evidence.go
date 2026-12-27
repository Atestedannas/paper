package templateprofile

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
)

// Excluded samples and conflicts are diagnostic evidence, not reusable rules.
type ExcludedStyleSample struct {
	ParagraphIndex int    `json:"paragraph_index"`
	Text           string `json:"text"`
	Reason         string `json:"reason"`
}

type RuleConflict struct {
	Role        string `json:"role"`
	Property    string `json:"property"`
	Requirement string `json:"requirement"`
	Sample      string `json:"sample"`
	Evidence    string `json:"evidence"`
}

var requirementHeadingPattern = regexp.MustCompile(`^(?:[一二三四五六七八九十]+[、.．]|[0-9]+[、.．])?正文(?:内容|格式|要求)?$`)
var instructionHeadingPattern = regexp.MustCompile(`^(?:[一二三四五六七八九十0-9]+[、.．])?(?:(?:正文|论文|毕业论文|毕业设计|本科).*(?:格式要求|排版说明|格式说明)|格式要求|排版说明|格式说明)(?:[（(].*[）)])?$`)
var instructionSubheadingPattern = regexp.MustCompile(`^[一二三四五六七八九十]+、`)
var bodyFontInstruction = regexp.MustCompile(`(?:中文)?(?:字体(?:为|用|采用|是)?|正文(?:采用|使用|为|用)?)(仿宋_GB2312|楷体_GB2312|宋体|仿宋|楷体|黑体)`)
var bodyLatinFontInstruction = regexp.MustCompile(`(?:(?:西文|英文|外文|数字|字母|外文与数字|数字与外文|数字及外文|外文及数字|英文与数字|数字与英文|英文字体|正文(?:字体)?|字体)[^。；;\n]{0,12}?(?:一律)?(?:为|用|采用|使用|是)?\s*(Times\s*New\s*Roman|Arial|Calibri|Cambria))`)
var bodySizeInstruction = regexp.MustCompile(`(?:字号(?:为|用|是)?|仿宋_GB2312|楷体_GB2312|宋体|仿宋|楷体|黑体)[、，, ]?(小[一二三四五1-5]|[一二三四五1-5])号`)
var bodyLineInstruction = regexp.MustCompile(`(?:多倍行(?:间)?距\s*([0-9]+(?:\.[0-9]+)?)|([0-9]+(?:\.[0-9]+)?)\s*倍行(?:间)?距)`)
var bodyPointLineInstruction = regexp.MustCompile(`(固定值|最小值)\s*([0-9]+(?:\.[0-9]+)?)\s*磅`)
var bodyIndentCharsInstruction = regexp.MustCompile(`首行缩进\s*([0-9]+(?:\.[0-9]+)?|两|二)\s*(?:个字符|字符|个汉字|汉字|个字|字|格)|段首空\s*(两|二|2)\s*(?:格|字|个字|字符)`)
var bodyAlignmentInstruction = regexp.MustCompile(`两端对齐|左右对齐|居中(?:对齐)?|左对齐|右对齐`)

// Compile only unambiguous positive wording. Unknown or contradictory clauses
// remain evidence for review, rather than letting the last regex win.
func explicitBodyProperties(text string) map[string]string {
	result := map[string]string{}
	if strings.Contains(text, "不") || strings.Contains(text, "禁止") || strings.Contains(text, "不得") {
		return result
	}
	eaSet := map[string]bool{}
	for _, m := range bodyFontInstruction.FindAllStringSubmatch(text, -1) {
		eaSet[m[1]] = true
	}
	if len(eaSet) == 1 {
		for font := range eaSet {
			result["FontEastAsia"] = font
		}
	}
	latinSet := map[string]bool{}
	for _, m := range bodyLatinFontInstruction.FindAllStringSubmatch(text, -1) {
		font := m[1]
		if strings.EqualFold(strings.ReplaceAll(font, " ", ""), "TimesNewRoman") {
			font = "Times New Roman"
		}
		latinSet[font] = true
	}
	if len(latinSet) == 1 {
		for font := range latinSet {
			result["FontASCII"], result["FontHAnsi"], result["FontCS"] = font, font, font
		}
	}
	if matches := bodySizeInstruction.FindAllStringSubmatch(text, -1); len(matches) == 1 {
		result["FontSizeHalfPt"] = normativeHalfPoints[matches[0][1]]
	}
	if matches := bodyAlignmentInstruction.FindAllString(text, -1); len(matches) == 1 {
		result["Alignment"] = map[string]string{"两端对齐": "both", "左右对齐": "both", "居中": "center", "居中对齐": "center", "左对齐": "left", "右对齐": "right"}[matches[0]]
	}
	if matches := bodyIndentCharsInstruction.FindAllStringSubmatch(text, -1); len(matches) == 1 {
		raw := matches[0][1]
		if raw == "" {
			raw = matches[0][2]
		}
		n := strings.NewReplacer("两", "2", "二", "2").Replace(raw)
		if chars, err := strconv.ParseFloat(n, 64); err == nil && chars >= 0 && chars <= 10 {
			result["FirstLineChars"] = strconv.Itoa(int(chars*100 + 0.5))
		}
	}
	multiple, points := bodyLineInstruction.FindAllStringSubmatch(text, -1), bodyPointLineInstruction.FindAllStringSubmatch(text, -1)
	if len(multiple) == 1 && len(points) == 0 {
		rawMultiple := multiple[0][1]
		if rawMultiple == "" {
			rawMultiple = multiple[0][2]
		}
		if value, err := strconv.ParseFloat(rawMultiple, 64); err == nil && value > 0 && value <= 5 {
			result["Line"], result["LineRule"] = strconv.Itoa(int(value*240+0.5)), "auto"
		}
	}
	if len(points) == 1 && len(multiple) == 0 {
		if value, err := strconv.ParseFloat(points[0][2], 64); err == nil && value > 0 && value <= 100 {
			result["Line"] = strconv.Itoa(int(value*20 + 0.5))
			result["LineRule"] = map[string]string{"固定值": "exact", "最小值": "atLeast"}[points[0][1]]
		}
	}
	return result
}

// Requirements are identified by their surrounding section, not by banning
// individual words which can legitimately occur in thesis prose.
func templateInstructionParagraphs(paras []paragraph) (map[int]bool, []string) {
	excluded := templateInstructionChapterParagraphs(paras)
	for _, index := range namedBodyInstructionIndices(paras) {
		excluded[index] = true
	}
	var bodyRequirements []string
	inInstructions, inBodyRequirements := false, false
	allText := ""
	for _, p := range paras {
		allText += p.Text + "\n"
	}
	isTemplate := documentrole.HasTemplatePlaceholders(allText)
	referenceExamples := false
	for i, p := range paras {
		if templateSampleHeadingLevel(p.Text) == 1 {
			inInstructions, inBodyRequirements, referenceExamples = false, false, false
			continue
		}
		if excluded[i] {
			inInstructions, inBodyRequirements = false, false
			continue
		}
		text := normalizeLabel(p.Text)
		section := classifyParagraph(p.Text)
		if section == "references_title" || section == "appendix_title" || section == "acknowledgements_title" {
			referenceExamples = false
		}
		if isTemplate && section != "references_title" && strings.Contains(p.Text, "格式示例如下") {
			referenceExamples = true
		}
		if isTemplate && (documentrole.IsTemplateFormatNote(p.Text) || referenceExamples) {
			excluded[i] = true
			continue
		}
		introduction := section == "body_start" && len([]rune(text)) < 40 && !strings.ContainsAny(text, "：:。；;") &&
			(strings.Contains(text, "绪论") || strings.Contains(text, "引言") || strings.Contains(strings.ToLower(text), "introduction"))
		if section == "references_title" || section == "acknowledgements_title" || introduction || text == "摘要" || section == "toc_title" ||
			strings.Contains(text, "正文示例开始") || text == "正文示例" {
			inInstructions, inBodyRequirements = false, false
		}
		if len([]rune(text)) <= 65 && !strings.ContainsAny(text, "。；;!?！？") && instructionHeadingPattern.MatchString(text) {
			inInstructions = true
		}
		if !inInstructions {
			continue
		}
		excluded[i] = true
		if requirementHeadingPattern.MatchString(text) {
			inBodyRequirements = true
			continue
		}
		if strings.HasPrefix(text, "图、表") || strings.HasPrefix(text, "图表") ||
			instructionSubheadingPattern.MatchString(text) {
			inBodyRequirements = false
		}
		// Only the statement defining the body font is evidence for the body
		// base style. Citation, footnote and interview examples are separate.
		if inBodyRequirements && (strings.Contains(text, "字体用") || strings.Contains(text, "正文采用") || strings.Contains(text, "正文字体") || strings.Contains(text, "正文不加粗") || strings.Contains(text, "正文加粗")) {
			bodyRequirements = append(bodyRequirements, p.Text)
		}
	}
	return excluded, bodyRequirements
}

// confirmedInstructionGuidance admits prose only inside an explicit guide
// section. Body-only continuation paragraphs inherit that section's role.
func confirmedInstructionGuidance(paras []paragraph) []paragraph {
	var guidance []paragraph
	chapters := templateInstructionChapterParagraphs(paras)
	inInstructions, inBodyRequirements := false, false
	for i, p := range paras {
		if templateSampleHeadingLevel(p.Text) == 1 {
			inInstructions, inBodyRequirements = false, false
			continue
		}
		if chapters[i] {
			inInstructions, inBodyRequirements = false, false
			guidance = append(guidance, p)
			continue
		}
		text := normalizeLabel(p.Text)
		section := classifyParagraph(p.Text)
		if section == "references_title" || section == "acknowledgements_title" || section == "appendix_title" || section == "toc_title" || text == "摘要" ||
			IsBodyStartParagraph(p.Text) || strings.Contains(text, "正文示例开始") || text == "正文示例" {
			inInstructions, inBodyRequirements = false, false
			continue
		}
		if requirementExampleHeading(text) {
			inInstructions, inBodyRequirements = false, false
			continue
		}
		if role := requirementSectionRole(text); role != "" {
			inInstructions, inBodyRequirements = true, role == "body"
			continue
		}
		if len([]rune(text)) <= 65 && !strings.ContainsAny(text, "。；;!?！？") && instructionHeadingPattern.MatchString(text) {
			inInstructions, inBodyRequirements = true, false
			continue
		}
		if !inInstructions {
			continue
		}
		if requirementHeadingPattern.MatchString(text) {
			inBodyRequirements = true
			continue
		}
		if strings.HasPrefix(text, "图、表") || strings.HasPrefix(text, "图表") || instructionSubheadingPattern.MatchString(text) {
			inBodyRequirements = false
		}
		if roles, explicit := normativeSubject(text); explicit {
			for _, role := range roles {
				if role != "body" {
					inBodyRequirements = false
				}
			}
		}
		for _, prefix := range []string{"脚注", "尾注", "注释", "表内", "表格", "封面", "页眉", "页脚"} {
			if strings.HasPrefix(text, prefix) {
				inBodyRequirements = false
				break
			}
		}
		if inBodyRequirements {
			for _, prefix := range []string{"行距", "行间距", "首行缩进", "字体", "字号", "两端对齐", "左右对齐", "居中", "居左", "左对齐", "右对齐"} {
				if strings.HasPrefix(text, prefix) {
					p.Text = "正文：" + p.Text
					break
				}
			}
		}
		guidance = append(guidance, p)
	}
	return guidance
}

func applyConfirmedInstructionGuidance(profile *Profile, guide, sample []paragraph) {
	if len(guide) == 0 {
		return
	}
	previous := map[string]StyleRule{}
	blocked := map[string][]string{}
	for role, rule := range profile.Styles {
		_, properties := ExecutableStyle(rule)
		if len(properties) > 0 {
			rule.PropertyEvidence = maps.Clone(rule.PropertyEvidence)
			previous[role], blocked[role] = rule, properties
		}
	}
	applyNormativeLayout(profile, guide, sample)
	qualifiedTOCSources := qualifiedTOCRequirementSources(guide)
	// Other guide prose cannot clear a pre-existing sample conflict.
	for role, rule := range previous {
		updated := profile.Styles[role]
		if updated.PropertyEvidence == nil {
			updated.PropertyEvidence = map[string]PropertyEvidence{}
		}
		for _, name := range blocked[role] {
			old, current := rule.PropertyEvidence[name], updated.PropertyEvidence[name]
			fontProperty := name == "FontEastAsia" || name == "FontASCII" || name == "FontHAnsi" || name == "FontSizeHalfPt"
			if fontProperty && old.State == "unresolved" && old.Source == "template_samples" && current.State == "resolved" && qualifiedTOCSources[role][current.Source] {
				continue
			}
			reflect.ValueOf(&updated).Elem().FieldByName(name).Set(reflect.ValueOf(rule).FieldByName(name))
			if set := reflect.ValueOf(&updated).Elem().FieldByName(name + "Set"); set.IsValid() && set.Kind() == reflect.Bool {
				set.Set(reflect.ValueOf(rule).FieldByName(name + "Set"))
			}
			if evidence, exists := rule.PropertyEvidence[name]; exists {
				updated.PropertyEvidence[name] = evidence
			} else {
				delete(updated.PropertyEvidence, name)
			}
			if name == "Bold" {
				updated.BoldEvidence = rule.BoldEvidence
			}
			if name == "Italic" {
				updated.ItalicEvidence = rule.ItalicEvidence
			}
		}
		profile.Styles[role] = updated
	}
}

func applyBodyRequirements(profile *Profile, requirements []string) {
	body, exists := profile.Styles["body"]
	if !exists && len(requirements) == 0 {
		return
	}
	body.Label = "body"
	if body.PropertyEvidence == nil {
		body.PropertyEvidence = map[string]PropertyEvidence{}
	}
	for _, evidence := range requirements {
		normalizedEvidence := normalizeLabel(evidence)
		sentences := strings.Split(normalizedEvidence, "。")
		// A mention of bold in another sentence (headings, figures, etc.) must
		// not become a body instruction. The first sentence defines the body;
		// subsequent sentences may still contribute unambiguous Latin/digit fonts.
		text := sentences[0]
		// A compound instruction about other objects is ambiguous; it cannot
		// authorize a body-wide change merely because it contains 加粗.
		if strings.Contains(text, "标题") || strings.Contains(text, "图题") || strings.Contains(text, "表头") {
			continue
		}
		inBodyClause := true
		for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,；;、", r) }) {
			if roles, explicit := normativeSubject(clause); explicit {
				inBodyClause = true
				for _, role := range roles {
					if role != "body" {
						inBodyClause = false
					}
				}
			}
			for _, prefix := range []string{"脚注", "尾注", "注释", "表内", "表格", "封面", "页眉", "页脚"} {
				if strings.HasPrefix(clause, prefix) {
					inBodyClause = false
					break
				}
			}
			if !inBodyClause {
				continue
			}
			if uncertainRequirementText(clause) {
				continue
			}
			properties := explicitBodyProperties(clause)
			names := make([]string, 0, len(properties))
			for name := range properties {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				want := properties[name]
				field := reflect.ValueOf(&body).Elem().FieldByName(name)
				if previous := field.String(); previous != "" && previous != want {
					profile.Conflicts = append(profile.Conflicts, RuleConflict{Role: "body", Property: name, Requirement: want, Sample: previous, Evidence: evidence})
					field.SetString("")
					body.PropertyEvidence[name] = PropertyEvidence{State: "conflict", Source: evidence}
					body.ReviewRequired = true
				} else if state := body.PropertyEvidence[name].State; state != "conflict" && state != "conflicting_samples" && state != "mixed" && !(state == "unresolved" && body.PropertyEvidence[name].Source == "template_samples") {
					field.SetString(want)
					body.PropertyEvidence[name] = PropertyEvidence{State: "resolved", Value: want, Source: "explicit_requirement: " + evidence}
					if _, isFont := fontThemePartner(name); isFont {
						clearSupersededFontThemeEvidence(&body, name)
					} else if name == "FirstLineChars" {
						clearSupersededPartnerEvidence(&body, "FirstLineChars", "FirstLineTwips")
					}
				}
			}
			set := false
			value := false
			if strings.Contains(clause, "不加粗") || strings.Contains(clause, "非加粗") || strings.Contains(clause, "不应加粗") || strings.Contains(clause, "不得加粗") || strings.Contains(clause, "禁止加粗") {
				set = true
			} else if strings.Contains(clause, "加粗") {
				set, value = true, true
			}
			if !set {
				continue
			}
			if body.BoldSet && body.Bold != value {
				profile.Conflicts = append(profile.Conflicts, RuleConflict{Role: "body", Property: "bold", Requirement: fmt.Sprint(value), Sample: fmt.Sprint(body.Bold), Evidence: evidence})
				body.Bold, body.BoldSet = false, false
				body.BoldEvidence = "requirement_sample_conflict"
				body.PropertyEvidence["Bold"] = PropertyEvidence{State: "conflict", Source: evidence}
				body.ReviewRequired = true
			} else if body.BoldEvidence != "requirement_sample_conflict" {
				body.Bold, body.BoldSet, body.BoldEvidence = value, true, "explicit_body_requirement: "+evidence
				body.PropertyEvidence["Bold"] = PropertyEvidence{State: "resolved", Value: strconv.FormatBool(value), Source: "explicit_requirement: " + evidence}
			}
		}
		// 后续句子若显式规定正文数字/外文/西文字体（且未指向标题/图表/脚注等其它对象），优先采信并覆写范例采样值。
		for _, extraSentence := range sentences[1:] {
			extraSentence = strings.TrimSpace(extraSentence)
			if extraSentence == "" || uncertainRequirementText(extraSentence) {
				continue
			}
			if strings.Contains(extraSentence, "标题") || strings.Contains(extraSentence, "图题") || strings.Contains(extraSentence, "表头") ||
				strings.Contains(extraSentence, "表内") || strings.Contains(extraSentence, "表格") || strings.Contains(extraSentence, "脚注") ||
				strings.Contains(extraSentence, "尾注") || strings.Contains(extraSentence, "注释") || strings.Contains(extraSentence, "参考文献") ||
				strings.Contains(extraSentence, "页眉") || strings.Contains(extraSentence, "页脚") || strings.Contains(extraSentence, "封面") {
				continue
			}
			for _, clause := range strings.FieldsFunc(extraSentence, func(r rune) bool { return strings.ContainsRune("，,；;、", r) }) {
				if uncertainRequirementText(clause) {
					continue
				}
				props := explicitBodyProperties(clause)
				for _, name := range []string{"FontASCII", "FontHAnsi", "FontCS"} {
					want := props[name]
					if want == "" {
						continue
					}
					ev := body.PropertyEvidence[name]
					if isUserOrExplicitEvidence(ev) {
						continue
					}
					field := reflect.ValueOf(&body).Elem().FieldByName(name)
					// 显式正文西文字体规范优先于范例占位符采样值，直接覆写而不触发阻断型 Conflict。
					field.SetString(want)
					body.PropertyEvidence[name] = PropertyEvidence{State: "resolved", Value: want, Source: "explicit_requirement: " + evidence}
					clearSupersededFontThemeEvidence(&body, name)
				}
			}
		}
	}
	profile.Styles["body"] = body
}
