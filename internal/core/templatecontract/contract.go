package templatecontract

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const Version = "template-rule-v1"

type RuleSet struct {
	Version           string                                 `json:"version"`
	Source            string                                 `json:"source"`
	TemplateSHA       string                                 `json:"template_sha,omitempty"`
	Confirmed         bool                                   `json:"confirmed"`
	Confidence        float64                                `json:"confidence"`
	Sections          map[string]templateprofile.SectionRule `json:"sections"`
	Styles            map[string]templateprofile.StyleRule   `json:"styles"`
	PageSetup         templateprofile.PageSetupRule          `json:"page_setup,omitempty"`
	RulePack          templateprofile.RulePack               `json:"rule_pack,omitempty"`
	Header            templateprofile.HeaderFooterRule       `json:"header"`
	HeaderFirst       templateprofile.HeaderFooterRule       `json:"header_first,omitempty"`
	HeaderEven        templateprofile.HeaderFooterRule       `json:"header_even,omitempty"`
	Footer            templateprofile.HeaderFooterRule       `json:"footer"`
	FooterFirst       templateprofile.HeaderFooterRule       `json:"footer_first,omitempty"`
	FooterEven        templateprofile.HeaderFooterRule       `json:"footer_even,omitempty"`
	Verification      VerificationRules                      `json:"verification"`
	DeterministicOnly bool                                   `json:"deterministic_only"`
	Evidence          map[string]string                      `json:"evidence,omitempty"`
	RawAI             map[string]interface{}                 `json:"raw_ai,omitempty"`
}

type VerificationRules struct {
	RequireOOXMLReadable        bool     `json:"require_ooxml_readable"`
	RequireNoPlaceholders       bool     `json:"require_no_placeholders"`
	RequireTemplateProfileMatch bool     `json:"require_template_profile_match"`
	StrictFailurePolicy         string   `json:"strict_failure_policy"`
	RequiredArtifacts           []string `json:"required_artifacts"`
}

type ValidationIssue struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func Build(profile *templateprofile.Profile) RuleSet {
	rules := RuleSet{
		Version:           Version,
		Source:            "empty",
		Confirmed:         false,
		Confidence:        0,
		Sections:          map[string]templateprofile.SectionRule{},
		Styles:            map[string]templateprofile.StyleRule{},
		Verification:      defaultVerificationRules(),
		DeterministicOnly: true,
		Evidence:          map[string]string{},
	}
	if profile == nil {
		return rules
	}
	rules.Source = strings.TrimSpace(profile.Source)
	if rules.Source == "" {
		rules.Source = "local"
	}
	rules.TemplateSHA = profile.TemplateSHA
	rules.Confidence = profile.Confidence
	rules.Sections = cloneSections(profile.Sections)
	rules.Styles = cloneStyles(profile.Styles)
	for _, key := range []string{"figure_caption_cn", "figure_caption_en"} {
		if style, exists := rules.Styles[key]; exists {
			rules.Styles[key] = templateprofile.CaptionLanguageStyle(rules.Styles["figure_caption"], style, key)
		}
	}
	for level := 2; level <= 9; level++ {
		key := fmt.Sprintf("toc_entry_%d", level)
		if _, exists := rules.Styles[key]; exists {
			continue
		}
		if rule, ok := templateprofile.ExplicitUniformTOCFonts(rules.Styles["toc_entry"], key); ok {
			rules.Styles[key] = rule
			rules.Evidence["style."+key] = "derived_from: toc_entry; " + rule.SelectionEvidence
		}
	}
	rules.PageSetup = profile.PageSetup
	rules.RulePack = profile.RulePack
	rules.Header = profile.Header
	rules.HeaderFirst = profile.HeaderFirst
	rules.HeaderEven = profile.HeaderEven
	rules.Footer = profile.Footer
	rules.FooterFirst = profile.FooterFirst
	rules.FooterEven = profile.FooterEven
	for key, rule := range rules.Sections {
		if rule.DetectedFrom != "" {
			rules.Evidence["section."+key] = rule.DetectedFrom
		}
	}
	if profile.AI != nil && profile.AI.RawJSON != nil {
		rules.RawAI = profile.AI.RawJSON
	}
	return rules
}

func Marshal(rules RuleSet) string {
	data, err := json.Marshal(rules)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func Parse(data string) (RuleSet, error) {
	if strings.TrimSpace(data) == "" {
		return Build(nil), nil
	}
	var rules RuleSet
	if err := json.Unmarshal([]byte(data), &rules); err != nil {
		return RuleSet{}, err
	}
	return rules, nil
}

func Validate(rules RuleSet) []ValidationIssue {
	var issues []ValidationIssue
	if rules.Version != Version {
		issues = append(issues, ValidationIssue{Kind: "template_rule_version", Message: "template rule version is missing or unsupported"})
	}
	if rules.Verification.StrictFailurePolicy != "reject_compliance_on_any_error" {
		issues = append(issues, ValidationIssue{Kind: "template_rule_policy", Message: "strict failure policy must reject compliance on any error"})
	}
	if len(rules.Verification.RequiredArtifacts) == 0 {
		issues = append(issues, ValidationIssue{Kind: "template_rule_artifacts", Message: "required closure artifacts are not declared"})
	}
	seenArtifacts := map[string]bool{}
	for _, artifact := range rules.Verification.RequiredArtifacts {
		artifact = strings.TrimSpace(artifact)
		if artifact == "" || seenArtifacts[artifact] {
			issues = append(issues, ValidationIssue{Kind: "template_rule_artifacts", Message: "required artifacts must be non-empty and unique"})
			break
		}
		seenArtifacts[artifact] = true
	}
	for key, style := range rules.Styles {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(style.Label) == "" {
			issues = append(issues, ValidationIssue{Kind: "template_rule_style", Message: "style key and label are required"})
			continue
		}
		for field, value := range map[string]string{
			"font_size_half_pt": style.FontSizeHalfPt,
			"line":              style.Line,
			"before_twips":      style.BeforeTwips,
			"after_twips":       style.AfterTwips,
			"before_lines":      style.BeforeLines,
			"after_lines":       style.AfterLines,
			"first_line_chars":  style.FirstLineChars,
		} {
			if value == "" {
				continue
			}
			number, err := strconv.Atoi(value)
			if err != nil || number < 0 || (field == "font_size_half_pt" && number == 0) {
				issues = append(issues, ValidationIssue{Kind: "template_rule_style", Message: fmt.Sprintf("style %s has invalid %s", key, field)})
			}
		}
		if style.LineRule != "" && style.LineRule != "auto" && style.LineRule != "exact" && style.LineRule != "atLeast" {
			issues = append(issues, ValidationIssue{Kind: "template_rule_style", Message: "style " + key + " has invalid line_rule"})
		}
	}
	if rules.RulePack.KeywordMin > 0 && rules.RulePack.KeywordMax > 0 && rules.RulePack.KeywordMin > rules.RulePack.KeywordMax {
		issues = append(issues, ValidationIssue{Kind: "template_rule_conflict", Message: "keyword_min cannot exceed keyword_max"})
	}
	if rules.RulePack.HeaderPolicy == "odd_even" {
		hasOdd := strings.TrimSpace(rules.RulePack.OddHeaderText) != "" || strings.TrimSpace(rules.Header.Text) != ""
		hasEven := strings.TrimSpace(rules.RulePack.EvenHeaderText) != "" || strings.TrimSpace(rules.HeaderEven.Text) != ""
		if !hasOdd && !hasEven {
			issues = append(issues, ValidationIssue{Kind: "template_rule_conflict", Message: "odd_even header_policy requires at least one odd or even header text"})
		}
	}
	if !rules.DeterministicOnly {
		issues = append(issues, ValidationIssue{Kind: "template_rule_determinism", Message: "template rule must be deterministic-only for compliance output"})
	}
	return issues
}

// CoverageReport 量化模板契约中核心角色与结构规则的编码覆盖情况。
type CoverageReport struct {
	CoreRolesTotal   int      `json:"core_roles_total"`
	CoreRolesPresent int      `json:"core_roles_present"`
	MissingCoreRoles []string `json:"missing_core_roles,omitempty"`
	HasPageSetup     bool     `json:"has_page_setup"`
	HasHeaderRule    bool     `json:"has_header_rule"`
	HasFooterRule    bool     `json:"has_footer_rule"`
	HasTableRule     bool     `json:"has_table_rule"`
	CoverageRate     float64  `json:"coverage_rate"`
}

var coreContractRoles = []string{
	"body",
	"heading_1",
	"heading_2",
	"heading_3",
	"abstract_body",
	"references",
	"table_caption",
	"figure_caption",
}

// AuditCoverage 计算当前 RuleSet 的核心角色与关键版式规则覆盖率。
func AuditCoverage(rules RuleSet) CoverageReport {
	rep := CoverageReport{CoreRolesTotal: len(coreContractRoles)}
	for _, role := range coreContractRoles {
		if _, ok := rules.Styles[role]; ok {
			rep.CoreRolesPresent++
		} else {
			rep.MissingCoreRoles = append(rep.MissingCoreRoles, role)
		}
	}
	rep.HasPageSetup = strings.TrimSpace(rules.PageSetup.PageWidthTwips) != "" &&
		strings.TrimSpace(rules.PageSetup.PageHeightTwips) != ""
	rep.HasHeaderRule = rules.Header.Exists || rules.HeaderEven.Exists ||
		strings.TrimSpace(rules.RulePack.HeaderPolicy) != "" ||
		strings.TrimSpace(rules.RulePack.StaticHeaderText) != "" ||
		rules.RulePack.DynamicChapterHeader
	rep.HasFooterRule = rules.Footer.Exists || rules.FooterEven.Exists ||
		rules.Footer.HasPageField ||
		strings.TrimSpace(rules.RulePack.PageNumbering) != "" ||
		strings.TrimSpace(rules.RulePack.BodyPageWrapper) != ""
	rep.HasTableRule = strings.TrimSpace(rules.RulePack.TableStyle) != "" ||
		rules.RulePack.TableTopBorderEighthPt > 0
	if _, ok := rules.Styles["table_body"]; ok {
		rep.HasTableRule = true
	}
	totalDims := rep.CoreRolesTotal + 4
	passedDims := rep.CoreRolesPresent
	for _, ok := range []bool{rep.HasPageSetup, rep.HasHeaderRule, rep.HasFooterRule, rep.HasTableRule} {
		if ok {
			passedDims++
		}
	}
	if totalDims > 0 {
		rep.CoverageRate = float64(passedDims) * 100.0 / float64(totalDims)
	}
	return rep
}

func defaultVerificationRules() VerificationRules {
	return VerificationRules{
		RequireOOXMLReadable:        true,
		RequireNoPlaceholders:       true,
		RequireTemplateProfileMatch: true,
		StrictFailurePolicy:         "reject_compliance_on_any_error",
		RequiredArtifacts: []string{
			"template_rule_json",
			"paper_ast_snapshot",
			"repair_contract",
			"verify_result",
		},
	}
}

func cloneSections(in map[string]templateprofile.SectionRule) map[string]templateprofile.SectionRule {
	out := map[string]templateprofile.SectionRule{}
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneStyles(in map[string]templateprofile.StyleRule) map[string]templateprofile.StyleRule {
	out := map[string]templateprofile.StyleRule{}
	for key, value := range in {
		out[key] = value
	}
	return out
}

func containsArtifact(artifacts []string, want string) bool {
	for _, artifact := range artifacts {
		if artifact == want {
			return true
		}
	}
	return false
}
