package templateapply

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// IsUnusedNonExplicitFontBlock 判断某项字体阻塞是否属于“非显式/非用户审订来源且目标段落中实际未使用该字槽”的可豁免复核项。
func IsUnusedNonExplicitFontBlock(rule templateprofile.StyleRule, property string, node *paperast.Node) bool {
	if property != "FontASCII" && property != "FontHAnsi" && property != "FontEastAsia" && property != "FontCS" {
		return false
	}
	ev := rule.PropertyEvidence[property]
	if strings.HasPrefix(ev.Source, "explicit_requirement:") || strings.HasPrefix(ev.Source, "user_reviewed_requirement:") {
		return false
	}
	if node == nil || node.EffectiveStyle == nil {
		return false
	}
	if property == "FontCS" {
		return templateprofile.ComplexScriptSlotDefinitelyUnused(node.EffectiveStyle.RunStyles)
	}
	return templateprofile.FontSlotDefinitelyUnused(property, node.EffectiveStyle.RunStyles)
}

// EffectiveReviewProperties 过滤掉已被最终可见 Run 证明未使用的非显式字体字槽阻塞，返回真正需要人工复核的属性切片。
func EffectiveReviewProperties(profile *templateprofile.Profile, item FormatPlanItem, node *paperast.Node) []string {
	if len(item.ReviewProperties) == 0 {
		return nil
	}
	if profile == nil || node == nil || node.EffectiveStyle == nil {
		return append([]string(nil), item.ReviewProperties...)
	}
	rule, hasStyle := RoleStyleRequirementForKey(profile, item.RuleKey)
	if !hasStyle {
		return append([]string(nil), item.ReviewProperties...)
	}
	out := make([]string, 0, len(item.ReviewProperties))
	for _, prop := range item.ReviewProperties {
		if IsUnusedNonExplicitFontBlock(rule, prop, node) {
			continue
		}
		out = append(out, prop)
	}
	return out
}
