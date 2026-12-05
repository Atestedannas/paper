package service

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// verifyRunningRequirements replaces placeholder reviews only when final-file
// observations support the particular requirement. It never converts a generic
// package-readability check into a formatting pass.
func verifyRunningRequirements(audit *workflowRuleAudit, filename, templatePath string, final paperast.Snapshot) {
	slots, err := templateprofile.ReadHeaderFooterSlots(filename)
	if err != nil {
		return
	}
	templateSlots, templateErr := templateprofile.ReadHeaderFooterSlots(templatePath)
	blankCover := map[string]bool{}
	if templateErr == nil {
		for _, slot := range templateSlots {
			if slot.Section == 0 && slot.Error == "" && slot.Rule.Text == "" {
				blankCover[slot.Kind+":"+slot.Variant] = true
			}
		}
	}
	for i := range audit.Entries {
		entry := &audit.Entries[i]
		if entry.RuleID == "flow.section_break" {
			for index, node := range final.Nodes {
				if node.NodeID != entry.NodeID {
					continue
				}
				boundary := true
				for j := index - 1; j >= 0; j-- {
					previous := final.Nodes[j]
					if previous.SourcePart != "word/document.xml" {
						continue
					}
					if previous.PageSectionID != node.PageSectionID {
						break
					}
					if strings.TrimSpace(previous.Text) != "" {
						boundary = false
						break
					}
				}
				if boundary && node.PageSectionID != "section:1" {
					for _, section := range final.Sections {
						if section.ID == node.PageSectionID {
							entry.Actual = section.BreakType
							entry.Execution = "final_section_observed"
							entry.Verification = "pass"
							entry.Reason = "section boundary and break type observed; running-part requirements verified separately"
							if section.BreakType != entry.Expected {
								entry.Verification = "fail"
							}
						}
					}
				}
			}
			continue
		}
		key, property, ok := strings.Cut(entry.RuleID, ".")
		if !ok || !(key == "header" || key == "footer" || strings.HasPrefix(key, "header_") || strings.HasPrefix(key, "footer_")) {
			continue
		}
		kind, variant := key, "default"
		if a, b, found := strings.Cut(key, "_"); found {
			kind, variant = a, b
		}
		var actual []any
		var targets []string
		unresolved := false
		for _, slot := range slots {
			if slot.Kind != kind || slot.Variant != variant {
				continue
			}
			if slot.Error != "" {
				unresolved = true
				continue
			}
			// A section with no visible running content can be a cover. Without
			// section-scope evidence, absence cannot be repaired or passed blindly.
			if !slot.Rule.Exists || slot.Rule.Text == "" {
				if property == "exists" && !(slot.Section == 0 && blankCover[kind+":"+variant]) {
					unresolved = true
				}
				continue
			}
			value := reflect.ValueOf(slot.Rule)
			typ := value.Type()
			for n := 0; n < value.NumField(); n++ {
				if strings.Split(typ.Field(n).Tag.Get("json"), ",")[0] == property {
					got := value.Field(n).Interface()
					if text, ok := got.(string); ok && (text == "mixed" || text == "") {
						unresolved = true
					}
					actual = append(actual, got)
					targets = append(targets, fmt.Sprintf("section:%d:%s:%s", slot.Section, slot.Variant, slot.Target))
				}
			}
		}
		if len(actual) == 0 {
			active := false
			for _, slot := range slots {
				if slot.Kind == kind && slot.Variant == variant {
					active = true
				}
			}
			templateActive := false
			for _, slot := range templateSlots {
				if slot.Kind == kind && slot.Variant == variant {
					templateActive = true
				}
			}
			if !active && !templateActive && templateErr == nil && (variant == "first" || variant == "even") {
				entry.Verification = "not_applicable"
				entry.Reason = "slot is disabled in both template and final section/settings properties"
			}
			continue
		}
		entry.Actual = actual
		entry.Execution = "final_package_observed"
		entry.Reason = strings.Join(targets, "; ")
		// Cached field display text and chapter-specific template placeholders
		// are not literal running-text requirements.
		if property == "text" {
			if kind == "footer" && templateErr == nil {
				expectedSignatures := map[string]bool{}
				for _, slot := range templateSlots {
					if slot.Kind == kind && slot.Variant == variant && slot.Error == "" && slot.Rule.Text != "" {
						expectedSignatures[slot.TextSignature] = true
					}
				}
				if len(expectedSignatures) == 1 {
					matches := true
					checked := 0
					for _, slot := range slots {
						if slot.Kind == kind && slot.Variant == variant && slot.Rule.Text != "" {
							checked++
							if slot.Error != "" || !expectedSignatures[slot.TextSignature] {
								matches = false
							}
						}
					}
					if matches && checked > 0 {
						entry.Verification = "pass"
						entry.Reason = "template and final footer field instructions/literal text match; cached page displays excluded"
						continue
					}
				}
			}
			equal := true
			for _, got := range actual {
				if !reflect.DeepEqual(got, entry.Expected) {
					equal = false
				}
			}
			if equal && !unresolved {
				entry.Verification = "pass"
				continue
			}
			entry.Verification = "review"
			entry.Reason = "running text requires section-specific/field-aware comparison; " + entry.Reason
			continue
		}
		entry.Verification = "pass"
		if unresolved {
			entry.Verification = "review"
			entry.Reason = "incomplete section scope or unresolved formatting; " + entry.Reason
			continue
		}
		for _, got := range actual {
			if !reflect.DeepEqual(entry.Expected, got) {
				entry.Verification = "fail"
				break
			}
		}
	}
	// Preserve unrelated visual/compliance reviews, but recompute rule status
	// from observations instead of retaining the former blanket package flag.
	// An unconfigured or disabled visual service is "not assessed", not a
	// failure; it must not re-downgrade deterministic OOXML results.
	audit.NeedsReview = audit.VisualStatus != "pass" && audit.VisualStatus != "unavailable"
	for _, entry := range audit.Entries {
		if entry.Verification == "review" || entry.Verification == "fail" {
			audit.NeedsReview = true
		}
	}
	for _, result := range audit.Compliance {
		if result.Decision != "pass" {
			audit.NeedsReview = true
		}
	}
}
