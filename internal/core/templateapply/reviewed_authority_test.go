package templateapply

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMixedBodyLocalReviewedAuthorityDoesNotNeedUnrelatedSchoolRequirement(t *testing.T) {
	const text = "正文SNS"
	for _, tc := range []struct {
		name, id, text string
		wantRepair     bool
	}{
		{"exact local approval", "p:ABC12345", text, true},
		{"wrong identity", "p:ABC12346", text, false},
		{"edited text", "p:ABC12345", text + "变更", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{
				Styles: map[string]templateprofile.StyleRule{
					"body":           {FontASCII: "Times New Roman", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontASCII": {State: "resolved", Value: "Times New Roman", Source: "document_defaults"}}},
					"reviewed:local": {FontASCII: "宋体", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontASCII": {State: "resolved", Value: "宋体", Source: "user_reviewed_requirement:local@reference-sha"}}},
				},
				ReviewedRequirements: &templateprofile.ReviewedRulePack{Rules: []templateprofile.ReviewedRule{{
					ID: "local", Role: "body", NodeID: "p:ABC12345", TextSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), RuleKey: "reviewed:local",
				}}},
			}
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="`+strings.TrimPrefix(tc.id, "p:")+`"><w:r><w:rPr><w:rFonts w:ascii="Arial"/><w:b/></w:rPr><w:t>`+tc.text+`</w:t></w:r></w:p>`)
			roles := []roleclassify.Assignment{{NodeID: tc.id, Role: "body", Text: tc.text, Confidence: .55, ReviewReason: "mixed_body_formatting_preserve_original"}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
				t.Fatal(err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if repaired := strings.Contains(got, `w:ascii="宋体"`); repaired != tc.wantRepair {
				t.Errorf("ApplyRoleFormatPlan(%s) repaired=%t, want %t; XML=%s", tc.name, repaired, tc.wantRepair, got)
			}
			if !strings.Contains(got, `<w:b/>`) {
				t.Errorf("ApplyRoleFormatPlan(%s) changed original emphasis: %s", tc.name, got)
			}
		})
	}
}

func TestMixedBodyExecutesReviewedRequirementWithoutBorrowingSampleProperties(t *testing.T) {
	for _, tc := range []struct {
		name, state, source string
		wantRepair          bool
	}{
		{"approved reference", "resolved", "user_reviewed_requirement:local-font@reference-sha", true},
		{"pending reference", "unresolved", "user_reviewed_requirement:local-font@reference-sha", false},
		{"sample is not approval", "resolved", "document_defaults", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
				FontASCII: "宋体", Alignment: "both", PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontASCII": {Value: "宋体", State: tc.state, Source: tc.source},
					"Alignment": {Value: "both", State: "resolved", Source: "direct_paragraph"},
				},
			}}}
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC12345"><w:pPr><w:jc w:val="right"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Arial"/><w:b/></w:rPr><w:t>正文SNS</w:t></w:r></w:p>`)
			roles := []roleclassify.Assignment{{NodeID: "p:ABC12345", Role: "body", Text: "正文SNS", Confidence: .55, ReviewReason: "mixed_body_formatting_preserve_original"}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
				t.Fatal(err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if repaired := strings.Contains(got, `w:ascii="宋体"`); repaired != tc.wantRepair {
				t.Errorf("ApplyRoleFormatPlan(%s) repaired = %t, want %t; XML=%s", tc.name, repaired, tc.wantRepair, got)
			}
			if !strings.Contains(got, `<w:b/>`) || !strings.Contains(got, `<w:jc w:val="right"/>`) {
				t.Errorf("ApplyRoleFormatPlan(%s) = %s, want emphasis and unapproved alignment preserved", tc.name, got)
			}
		})
	}
}
