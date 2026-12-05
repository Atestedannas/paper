package templateapply

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestReviewedLocalRequirementBindsIdentityTextAndRole(t *testing.T) {
	const text = "保留局部SNS格式"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body":           {FontASCII: "Times New Roman"},
			"heading_2":      {FontASCII: "Arial"},
			"reviewed:local": {FontASCII: "宋体"},
		},
		ReviewedRequirements: &templateprofile.ReviewedRulePack{Rules: []templateprofile.ReviewedRule{{
			ID: "local", NodeID: "p:AABBCCDD", TextSHA256: digest, Role: "body", RuleKey: "reviewed:local",
		}}},
	}
	for _, tc := range []struct {
		name, id, text, role, want string
	}{
		{"exact reference", "p:AABBCCDD", text, "body", "reviewed:local"},
		{"different node", "p:AABBCCDE", text, "body", "body"},
		{"edited text", "p:AABBCCDD", text + "变更", "body", "body"},
		{"different role", "p:AABBCCDD", text, "heading_2", "heading_2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assignment := roleclassify.Assignment{NodeID: tc.id, Role: tc.role, Text: tc.text, Trusted: true, Confidence: 1}
			plan := BuildRoleFormatPlan(profile, []roleclassify.Assignment{assignment})
			if len(plan) != 1 || plan[0].RuleKey != tc.want {
				t.Fatalf("BuildRoleFormatPlan(%s) = %+v, want key %s", tc.name, plan, tc.want)
			}
			rule, found := RoleStyleRequirementForAssignment(profile, assignment)
			if !found || rule.FontASCII != profile.Styles[tc.want].FontASCII {
				t.Errorf("RoleStyleRequirementForAssignment(%s) = %+v, %t, want same rule as plan", tc.name, rule, found)
			}
		})
	}
}
