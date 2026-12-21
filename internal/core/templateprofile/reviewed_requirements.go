package templateprofile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
)

const ReviewedRequirementsVersion = "reviewed-requirements-v1"
const ReviewedApprovalPolicy = "school_explicit_then_user_reviewed"

// ReviewedRulePack keeps approved reference requirements separate from school prose.
type ReviewedRulePack struct {
	PackPath             string         `json:"-"`
	PackSHA256           string         `json:"-"`
	Version              string         `json:"version"`
	SchoolTemplateSHA256 string         `json:"school_template_sha256"`
	ReferencePath        string         `json:"reference_path"`
	ReferenceSHA256      string         `json:"reference_sha256"`
	ApprovalPolicy       string         `json:"approval_policy"`
	RequireNativeTOC     bool           `json:"require_native_toc,omitempty"`
	Rules                []ReviewedRule `json:"rules"`
}

// ReviewedRule has either role scope or an exact, unchanged reference paragraph.
type ReviewedRule struct {
	ID                string                     `json:"id"`
	StyleKey          string                     `json:"style_key"`
	Role              string                     `json:"role"`
	NodeID            string                     `json:"node_id,omitempty"`
	TextSHA256        string                     `json:"text_sha256,omitempty"`
	Properties        map[string]json.RawMessage `json:"properties"`
	EvidencePaths     []string                   `json:"evidence_paths"`
	RuleKey           string                     `json:"rule_key,omitempty"`
	BlockedProperties []string                   `json:"blocked_properties,omitempty"`
}

// LoadReviewedRulePack loads a file-bound approval artifact.
func LoadReviewedRulePack(path string) (*ReviewedRulePack, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read reviewed requirements: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var pack ReviewedRulePack
	if err := decoder.Decode(&pack); err != nil {
		return nil, fmt.Errorf("parse reviewed requirements: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("reviewed requirements must contain one JSON object")
	}
	if !filepath.IsAbs(pack.ReferencePath) {
		pack.ReferencePath = filepath.Join(filepath.Dir(path), pack.ReferencePath)
	}
	pack.ReferencePath, err = filepath.Abs(pack.ReferencePath)
	if err != nil {
		return nil, fmt.Errorf("resolve reviewed reference: %w", err)
	}
	pack.PackPath, err = filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve reviewed requirements: %w", err)
	}
	pack.PackSHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	if err := validateReviewedPack(&pack); err != nil {
		return nil, err
	}
	return &pack, nil
}

// ApplyReviewedRequirements applies only approved properties with no school instruction.
func ApplyReviewedRequirements(profile *Profile, pack *ReviewedRulePack) error {
	if profile == nil {
		return fmt.Errorf("reviewed requirements profile is nil")
	}
	if err := validateReviewedPack(pack); err != nil {
		return err
	}
	if !strings.EqualFold(profile.TemplateSHA, pack.SchoolTemplateSHA256) {
		return fmt.Errorf("reviewed requirements school template SHA mismatch")
	}
	encoded, err := json.Marshal(pack)
	if err != nil {
		return fmt.Errorf("copy reviewed requirements: %w", err)
	}
	var applied ReviewedRulePack
	if err := json.Unmarshal(encoded, &applied); err != nil {
		return fmt.Errorf("copy reviewed requirements: %w", err)
	}
	applied.PackPath, applied.PackSHA256 = pack.PackPath, pack.PackSHA256
	next := *profile
	next.Styles = maps.Clone(profile.Styles)
	if next.Styles == nil {
		next.Styles = map[string]StyleRule{}
	}
	// Local exceptions clone the completed role rule, regardless of file order.
	for _, scoped := range []bool{false, true} {
		for i := range applied.Rules {
			rule := &applied.Rules[i]
			if (rule.NodeID != "") != scoped {
				continue
			}
			base, found := reviewedBaseStyle(next.Styles, rule.StyleKey, rule.Role)
			if !found {
				return fmt.Errorf("reviewed rule %s has no base style %s", rule.ID, rule.StyleKey)
			}
			base.PropertyEvidence = maps.Clone(base.PropertyEvidence)
			if base.PropertyEvidence == nil {
				base.PropertyEvidence = map[string]PropertyEvidence{}
			}
			rule.RuleKey = rule.StyleKey
			if scoped {
				rule.RuleKey = "reviewed:" + rule.ID
			}
			base.Label = rule.RuleKey
			properties := make([]string, 0, len(rule.Properties))
			for property := range rule.Properties {
				properties = append(properties, property)
			}
			sort.Strings(properties)
			for _, property := range properties {
				if reviewedSchoolProtects(base, property) {
					rule.BlockedProperties = append(rule.BlockedProperties, property)
					continue
				}
				applyReviewedProperty(&base, property, rule.Properties[property], rule.ID, applied.ReferenceSHA256)
			}
			base.SelectionEvidence += ";user_reviewed_requirement:" + rule.ID
			refreshReviewRequiredFromEvidence(&base)
			next.Styles[rule.RuleKey] = base
		}
	}
	next.ReviewedRequirements = &applied
	next.SectionFormats = buildSectionFormatMap(next.Styles)
	*profile = next
	return nil
}

var reviewedRuleID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
var reviewedNonnegative = regexp.MustCompile(`^[0-9]+$`)

func validateReviewedPack(pack *ReviewedRulePack) error {
	if pack == nil || pack.Version != ReviewedRequirementsVersion || pack.ApprovalPolicy != ReviewedApprovalPolicy {
		return fmt.Errorf("reviewed requirements version or approval policy is unsupported")
	}
	if !reviewedSHA(pack.SchoolTemplateSHA256) || !reviewedSHA(pack.ReferenceSHA256) || strings.TrimSpace(pack.ReferencePath) == "" || len(pack.Rules) == 0 {
		return fmt.Errorf("reviewed requirements need bound template, reference and rules")
	}
	if (pack.PackPath == "") != (pack.PackSHA256 == "") {
		return fmt.Errorf("reviewed requirements artifact binding is incomplete")
	}
	if pack.PackPath != "" {
		raw, err := os.ReadFile(pack.PackPath)
		if err != nil {
			return fmt.Errorf("read approved requirements artifact: %w", err)
		}
		if !reviewedSHA(pack.PackSHA256) || !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(raw)), pack.PackSHA256) {
			return fmt.Errorf("reviewed requirements artifact SHA mismatch")
		}
	}
	reference, err := os.ReadFile(pack.ReferencePath)
	if err != nil {
		return fmt.Errorf("read reviewed reference: %w", err)
	}
	if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(reference)), pack.ReferenceSHA256) {
		return fmt.Errorf("reviewed reference SHA mismatch")
	}
	ids, scopes, properties := map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, rule := range pack.Rules {
		if !reviewedRuleID.MatchString(rule.ID) || ids[rule.ID] || !documentrole.Valid(rule.Role) || rule.Role == documentrole.Unknown || !reviewedStyleMatchesRole(rule.StyleKey, rule.Role) {
			return fmt.Errorf("reviewed rule %q has duplicate ID or invalid role/style", rule.ID)
		}
		ids[rule.ID] = true
		if rule.RuleKey != "" || len(rule.BlockedProperties) > 0 {
			return fmt.Errorf("reviewed rule %s contains computed execution fields", rule.ID)
		}
		if (rule.NodeID == "") != (rule.TextSHA256 == "") || rule.TextSHA256 != "" && !reviewedSHA(rule.TextSHA256) {
			return fmt.Errorf("reviewed rule %s needs both node identity and text SHA", rule.ID)
		}
		if len(rule.Properties) == 0 || len(rule.EvidencePaths) == 0 {
			return fmt.Errorf("reviewed rule %s has no properties or source paths", rule.ID)
		}
		for _, source := range rule.EvidencePaths {
			if strings.TrimSpace(source) == "" {
				return fmt.Errorf("reviewed rule %s has empty source path", rule.ID)
			}
		}
		if _, chars := rule.Properties["FirstLineChars"]; chars {
			if _, twips := rule.Properties["FirstLineTwips"]; !twips {
				return fmt.Errorf("reviewed rule %s has incomplete first-line units", rule.ID)
			}
		} else if _, twips := rule.Properties["FirstLineTwips"]; twips {
			return fmt.Errorf("reviewed rule %s has incomplete first-line units", rule.ID)
		}
		scope := rule.Role + "\x00" + rule.StyleKey + "\x00" + rule.NodeID + "\x00" + rule.TextSHA256
		if rule.NodeID != "" {
			anchor := rule.Role + "\x00" + rule.NodeID + "\x00" + rule.TextSHA256
			if scopes[anchor] {
				return fmt.Errorf("reviewed rule %s repeats a local anchor", rule.ID)
			}
			scopes[anchor] = true
		}
		for property, raw := range rule.Properties {
			value, err := reviewedPropertyValue(property, raw)
			if err != nil {
				return fmt.Errorf("reviewed rule %s: %w", rule.ID, err)
			}
			key := scope + "\x00" + property
			if previous, exists := properties[key]; exists && previous != value {
				return fmt.Errorf("reviewed rule %s conflicts with another property requirement", rule.ID)
			}
			properties[key] = value
		}
	}
	return nil
}

func reviewedSHA(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func reviewedStyleMatchesRole(key, role string) bool {
	if key == role {
		return true
	}
	switch role {
	case "toc_entry":
		if key == "toc_entry_chapter" {
			return true
		}
		level, err := strconv.Atoi(strings.TrimPrefix(key, "toc_entry_"))
		return strings.HasPrefix(key, "toc_entry_") && err == nil && level >= 1 && level <= 9
	case "figure_caption":
		return key == "figure_caption_cn" || key == "figure_caption_en"
	case "abstract_title":
		return key == "abstract_cn"
	case "abstract_en_title":
		return key == "abstract_en"
	case "body_paragraph":
		return key == "body"
	}
	return false
}

func reviewedBaseStyle(styles map[string]StyleRule, key, role string) (StyleRule, bool) {
	if base, found := styles[key]; found {
		return base, true
	}
	if role == "toc_entry" || role == "figure_caption" {
		base, found := styles[role]
		return base, found
	}
	return StyleRule{}, false
}

func reviewedPropertyValue(name string, raw json.RawMessage) (string, error) {
	if name == "Bold" {
		if string(raw) != "true" && string(raw) != "false" {
			return "", fmt.Errorf("reviewed Bold must be a JSON boolean")
		}
		return string(raw), nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || strings.TrimSpace(value) != value || value == "" {
		return "", fmt.Errorf("reviewed %s must be a nonempty canonical string", name)
	}
	switch name {
	case "FontASCII":
		if strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("reviewed font has control characters")
		}
	case "Alignment":
		switch value {
		case "left", "right", "center", "both", "distribute":
		default:
			return "", fmt.Errorf("reviewed alignment is unsupported")
		}
	case "FirstLineChars", "FirstLineTwips":
		if !reviewedNonnegative.MatchString(value) {
			return "", fmt.Errorf("reviewed indent must be nonnegative native units")
		}
		number, err := strconv.Atoi(value)
		if err != nil {
			return "", fmt.Errorf("reviewed indent is invalid: %w", err)
		}
		value = strconv.Itoa(number)
	default:
		return "", fmt.Errorf("reviewed property %s is unsupported", name)
	}
	return value, nil
}

func reviewedSchoolProtects(rule StyleRule, property string) bool {
	fields := []string{property}
	switch property {
	case "FontASCII":
		fields = []string{"FontASCII", "FontASCIITheme"}
	case "FirstLineChars", "FirstLineTwips":
		fields = []string{"FirstLineChars", "FirstLineTwips", "HangingChars", "HangingTwips"}
	}
	for _, field := range fields {
		if strings.HasPrefix(rule.PropertyEvidence[field].Source, "explicit_requirement:") {
			return true
		}
	}
	return false
}

func applyReviewedProperty(rule *StyleRule, name string, raw json.RawMessage, id, referenceSHA string) {
	// All properties were validated before changing the cloned profile.
	value, _ := reviewedPropertyValue(name, raw)
	source := "user_reviewed_requirement:" + id + "@" + referenceSHA
	rule.PropertyEvidence[name] = PropertyEvidence{Value: value, State: "resolved", Source: source}
	switch name {
	case "FontASCII":
		rule.FontASCII, rule.FontASCIITheme = value, ""
		rule.PropertyEvidence["FontASCIITheme"] = PropertyEvidence{State: "resolved", Source: source}
	case "Alignment":
		rule.Alignment = value
	case "Bold":
		rule.Bold, rule.BoldSet, rule.BoldEvidence = value == "true", true, source
	case "FirstLineChars":
		rule.FirstLineChars = value
		rule.HangingChars, rule.HangingTwips = "", ""
		rule.PropertyEvidence["HangingChars"] = PropertyEvidence{State: "resolved", Source: source}
		rule.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "resolved", Source: source}
	case "FirstLineTwips":
		rule.FirstLineTwips = value
	}
}
