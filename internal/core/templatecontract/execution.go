package templatecontract

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// ExecutionProfile binds the writer to the compiled rules while retaining
// template-only package metadata (first/even headers, numbering and scope).
func ExecutionProfile(base *templateprofile.Profile, rules RuleSet) *templateprofile.Profile {
	profile := templateprofile.Profile{}
	if base != nil {
		profile = *base
	}
	profile.Styles = cloneStyles(rules.Styles)
	sanitizeSampleOnlyPaginationFlags(profile.Styles)
	profile.Sections = cloneSections(rules.Sections)
	profile.PageSetup = rules.PageSetup
	profile.RulePack = rules.RulePack
	profile.Header, profile.Footer = rules.Header, rules.Footer
	if base == nil || rules.HeaderFirst.Exists {
		profile.HeaderFirst = rules.HeaderFirst
	}
	if base == nil || rules.HeaderEven.Exists {
		profile.HeaderEven = rules.HeaderEven
	}
	if base == nil || rules.FooterFirst.Exists {
		profile.FooterFirst = rules.FooterFirst
	}
	if base == nil || rules.FooterEven.Exists {
		profile.FooterEven = rules.FooterEven
	}
	return &profile
}

// sanitizeSampleOnlyPaginationFlags 清洗仅由模板样例残留分页标记推断出的非明文规则：
//  1. 防孤立核心角色（heading_1..4, table_caption）：清除非 explicit_requirement: 来源的 KeepNext=false，恢复默认防孤立保护；
//  2. 长正文类角色（body, abstract_body, abstract_en_body, acknowledgements, appendix, references）：
//     清除非 explicit_requirement: 来源的 KeepNext=true / KeepLines=true，防止超长 keepNext 链迫使 LibreOffice 在标题/表题后强行断页。
func sanitizeSampleOnlyPaginationFlags(styles map[string]templateprofile.StyleRule) {
	if len(styles) == 0 {
		return
	}
	dropEvidenceKey := func(ev map[string]templateprofile.PropertyEvidence, key string) map[string]templateprofile.PropertyEvidence {
		if ev == nil {
			return nil
		}
		copied := make(map[string]templateprofile.PropertyEvidence, len(ev))
		for k, v := range ev {
			if k == key {
				continue
			}
			copied[k] = v
		}
		return copied
	}
	isExplicit := func(ev map[string]templateprofile.PropertyEvidence, key string) bool {
		return strings.HasPrefix(strings.TrimSpace(ev[key].Source), "explicit_requirement:")
	}

	for _, key := range []string{"heading_1", "heading_2", "heading_3", "heading_4", "table_caption"} {
		rule, ok := styles[key]
		if !ok || !rule.KeepNextSet || rule.KeepNext || isExplicit(rule.PropertyEvidence, "KeepNext") {
			continue
		}
		rule.KeepNextSet = false
		rule.PropertyEvidence = dropEvidenceKey(rule.PropertyEvidence, "KeepNext")
		styles[key] = rule
	}
	for _, key := range []string{"body", "abstract_body", "abstract_en_body", "acknowledgements", "appendix", "references"} {
		rule, ok := styles[key]
		if !ok {
			continue
		}
		changed := false
		if rule.KeepNextSet && rule.KeepNext && !isExplicit(rule.PropertyEvidence, "KeepNext") {
			rule.KeepNextSet = false
			rule.KeepNext = false
			rule.PropertyEvidence = dropEvidenceKey(rule.PropertyEvidence, "KeepNext")
			changed = true
		}
		if rule.KeepLinesSet && rule.KeepLines && !isExplicit(rule.PropertyEvidence, "KeepLines") {
			rule.KeepLinesSet = false
			rule.KeepLines = false
			rule.PropertyEvidence = dropEvidenceKey(rule.PropertyEvidence, "KeepLines")
			changed = true
		}
		if changed {
			styles[key] = rule
		}
	}
}
