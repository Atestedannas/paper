package service

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestComparisonFlowSourceRequiresFrozenSemanticContext(t *testing.T) {
	heading, label := "3.5 系统非功能性需求", "实现原理"
	digest := sha256.Sum256([]byte(label))
	flow := templateapply.LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: heading, TextSHA256: hex.EncodeToString(digest[:]), KeepNext: true}
	assignments := []roleclassify.Assignment{{Text: heading, Role: "heading_2", Trusted: true}, {Text: label, Role: "body", Trusted: true}}
	for _, kind := range []string{"valid", "untrusted", "untrusted context", "review context", "wrong role", "wrong context", "duplicate", "school conflict"} {
		t.Run(kind, func(t *testing.T) {
			current := append([]roleclassify.Assignment(nil), assignments...)
			target := flow
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{}}
			switch kind {
			case "untrusted":
				current[1].Trusted = false
			case "untrusted context":
				current[0].Trusted = false
			case "review context":
				current[0].ReviewReason = "ambiguous_heading"
			case "wrong role":
				target.Role = "body_heading"
			case "wrong context":
				target.ContextHeading = "2.3 其他章节"
			case "duplicate":
				current = append(current, current[1])
			case "school conflict":
				profile.Styles["body"] = templateprofile.StyleRule{KeepNextSet: true, PropertyEvidence: map[string]templateprofile.PropertyEvidence{"KeepNext": {State: "resolved", Value: "false", Source: "explicit_requirement: 正文不与下段同页"}}}
			}
			err := validateComparisonFlowSource(&templateapply.LayoutQualityPlan{FlowParagraphs: []templateapply.LayoutQualityFlowParagraph{target}}, profile, current)
			if (err != nil) != (kind != "valid") {
				t.Errorf("validateComparisonFlowSource(%s) error=%v, want error=%t", kind, err, kind != "valid")
			}
		})
	}
}
