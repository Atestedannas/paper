package templateprofile

import (
	"regexp"
	"strings"
)

var captionPlacementClause = regexp.MustCompile(`^(建议|推荐)?(表序和表题|表序、表题|表题|图序和图题|图序、图题|图题)(应当|必须|应|须|可|也可|不得|不应|禁止|不宜|不要|通常|一般)?(?:置于|位于|放在)(表格|图片|表|图)的?(上方|下方)(.*)$`)

// applyNormativeCaptionPositions keeps position requirements separate from
// incidental caption styling and never infers an opposite from a prohibition.
func applyNormativeCaptionPositions(profile *Profile, guide []paragraph) {
	for _, p := range guide {
		for _, clause := range strings.FieldsFunc(requirementText(p.Text), func(ch rune) bool { return strings.ContainsRune("，,。；;\n", ch) }) {
			match := captionPlacementClause.FindStringSubmatch(clause)
			if len(match) == 0 {
				continue
			}
			role, target := "figure_caption", &profile.RulePack.FigureCaptionPosition
			if strings.HasPrefix(match[2], "表") {
				role, target = "table_caption", &profile.RulePack.TableCaptionPosition
			}
			position := map[string]string{"上方": "above", "下方": "below"}[match[5]]
			state := "resolved"
			if strings.HasPrefix(match[2], "表") != strings.HasPrefix(match[4], "表") || match[1] != "" || uncertainRequirementText(clause) || strings.ContainsAny(match[3], "不禁可") || match[6] != "" && match[6] != "中间位置" && match[6] != "中间" && match[6] != "居中" {
				state = "unresolved"
			}
			rule := profile.Styles[role]
			rule.Label = role
			if rule.PropertyEvidence == nil {
				rule.PropertyEvidence = map[string]PropertyEvidence{}
			}
			old := rule.PropertyEvidence["CaptionPosition"]
			if old.State == "conflict" || old.State == "unresolved" || *target != "" && *target != position {
				state = "conflict"
			}
			*target = ""
			if state == "resolved" {
				*target = position
			}
			// The layout prefix cannot resolve an unrelated paragraph-style conflict.
			source := "explicit_layout_requirement: " + clause
			if old.Source != "" && !strings.Contains(old.Source, source) {
				source = old.Source + " | " + source
			} else if old.Source != "" {
				source = old.Source
			}
			rule.PropertyEvidence["CaptionPosition"] = PropertyEvidence{State: state, Value: position, Source: source}
			profile.Styles[role] = rule
		}
	}
}
