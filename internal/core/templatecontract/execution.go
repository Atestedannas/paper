package templatecontract

import "github.com/paper-format-checker/backend/internal/core/templateprofile"

// ExecutionProfile binds the writer to the compiled rules while retaining
// template-only package metadata (first/even headers, numbering and scope).
func ExecutionProfile(base *templateprofile.Profile, rules RuleSet) *templateprofile.Profile {
	profile := templateprofile.Profile{}
	if base != nil {
		profile = *base
	}
	profile.Styles = cloneStyles(rules.Styles)
	profile.Sections = cloneSections(rules.Sections)
	profile.PageSetup = rules.PageSetup
	profile.RulePack = rules.RulePack
	profile.Header, profile.Footer = rules.Header, rules.Footer
	return &profile
}
