// Package compliance makes the final format decision from typed observations.
// It never asks an LLM whether a student document is compliant.
package compliance

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/evidence"
)

const (
	Pass   = "pass"
	Fix    = "fix"
	Review = "review"
)

type Finding struct {
	Property  string   `json:"property"`
	Expected  any      `json:"expected"`
	Actual    any      `json:"actual,omitempty"`
	SourceIDs []string `json:"source_evidence_ids,omitempty"`
	Decision  string   `json:"decision"`
	Reason    string   `json:"reason"`
}

type Result struct {
	NodeID   string    `json:"node_id"`
	Role     string    `json:"role"`
	Decision string    `json:"decision"`
	Findings []Finding `json:"findings"`
}

// Verify compares a candidate rule with current OOXML/PDF/OCR observations.
// A missing required observation is review, an observed mismatch is fix. PDF
// font substitution is always review: it must not overwrite an OOXML font.
func Verify(request evidence.Request, rule evidence.CandidateRule, observations []evidence.Item) (Result, error) {
	var err error
	rule, err = evidence.NormalizeRuleCandidate(rule)
	if err != nil {
		return Result{}, err
	}
	if err := evidence.ValidateRuleCandidate(request, rule); err != nil {
		return Result{}, err
	}
	result := Result{NodeID: request.Subject.NodeID, Role: rule.Role, Decision: Pass}
	for property, expected := range flatten(rule.Constraints) {
		observation, found := observationFor(property, observations)
		if !found {
			result.Findings = append(result.Findings, Finding{Property: property, Expected: expected, Decision: Review, Reason: "required observation missing"})
			result.Decision = worst(result.Decision, Review)
			continue
		}
		actual := observationValue(property, observation)
		if equal(property, expected, actual) {
			result.Findings = append(result.Findings, Finding{Property: property, Expected: expected, Actual: actual, SourceIDs: []string{observation.EvidenceID}, Decision: Pass})
			continue
		}
		decision, reason := Fix, "observed value differs from rule"
		if strings.HasPrefix(property, "font.") && observation.SourceType == "pdf_observation" {
			decision, reason = Review, "PDF font differs from OOXML setting; renderer substitution requires review"
		}
		result.Findings = append(result.Findings, Finding{Property: property, Expected: expected, Actual: actual, SourceIDs: []string{observation.EvidenceID}, Decision: decision, Reason: reason})
		result.Decision = worst(result.Decision, decision)
	}
	if pdfFont, ok := renderedPDFFont(observations); ok {
		for property, expected := range flatten(rule.Constraints) {
			if !strings.HasPrefix(property, "font.") {
				continue
			}
			if !strings.Contains(normalizeFont(fmt.Sprint(pdfFont.RawValue)), normalizeFont(fmt.Sprint(expected))) {
				result.Findings = append(result.Findings, Finding{Property: "font.rendered", Expected: expected, Actual: pdfFont.RawValue, SourceIDs: []string{pdfFont.EvidenceID}, Decision: Review, Reason: "PDF font differs from OOXML setting; renderer substitution requires review"})
				result.Decision = worst(result.Decision, Review)
			}
			break // one rendered font is one renderer-substitution observation
		}
	}
	return result, nil
}

func renderedPDFFont(observations []evidence.Item) (evidence.Item, bool) {
	for _, item := range observations {
		if item.SourceType == "pdf_observation" && item.Property == "font.rendered" {
			return item, true
		}
	}
	return evidence.Item{}, false
}

func normalizeFont(value string) string {
	return strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(value)))
}

func flatten(constraints map[string]any) map[string]any {
	result := map[string]any{}
	for key, value := range constraints {
		if key == "font" {
			for slot, font := range value.(map[string]any) { // validated by Verify
				result["font."+slot] = font
			}
			continue
		}
		result[key] = value
	}
	return result
}

func observationFor(property string, observations []evidence.Item) (evidence.Item, bool) {
	preferred := "ooxml_observation"
	if property == "alignment" {
		preferred = "pdf_observation"
	}
	for _, item := range observations {
		if item.SourceType == preferred && item.Property == property {
			return item, true
		}
	}
	if property == "alignment" {
		for _, item := range observations {
			if item.SourceType == "ooxml_observation" && item.Property == property {
				return item, true
			}
		}
	}
	// For font substitution we deliberately accept a PDF font observation only
	// after looking for the authoritative OOXML setting.
	if strings.HasPrefix(property, "font.") {
		for _, item := range observations {
			if item.SourceType == "pdf_observation" && item.Property == property {
				return item, true
			}
		}
	}
	return evidence.Item{}, false
}

func observationValue(property string, item evidence.Item) any {
	if property == "size_pt" && item.Normalized != nil {
		return item.Normalized
	}
	if item.Normalized != nil {
		return item.Normalized
	}
	return item.RawValue
}

func equal(property string, expected, actual any) bool {
	if property == "size_pt" || strings.HasSuffix(property, "_pt") {
		left, leftOK := number(expected)
		right, rightOK := number(actual)
		return leftOK && rightOK && math.Abs(left-right) <= .25
	}
	return strings.EqualFold(strings.TrimSpace(fmt.Sprint(expected)), strings.TrimSpace(fmt.Sprint(actual)))
}

func number(value any) (float64, bool) {
	switch value := value.(type) {
	case float64:
		return value, true
	case float32:
		return float64(value), true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	case string:
		parsed, err := strconv.ParseFloat(value, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func worst(current, next string) string {
	if current == Fix || next == Fix {
		return Fix
	}
	if current == Review || next == Review {
		return Review
	}
	return Pass
}
