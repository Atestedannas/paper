package templateapply

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestChapterPaginationPreservesUnresolvedBilingualHeadingBoundary(t *testing.T) {
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{
		"heading_1": {PageBreakBefore: true, DetectedFrom: "explicit_requirement: 每一章应另起页"},
	}}
	for _, tc := range []struct {
		name, first, second string
		secondIndex         int
		wantReview          bool
	}{
		{"actual adjacent heading pair", "绪论", "1 Introduction", 1, true},
		{"opposite language order", "1 Introduction", "绪论", 1, true},
		{"different explicit chapters", "1 Introduction", "2 方法", 1, false},
		{"intervening content", "绪论", "1 Introduction", 3, false},
		{"same language", "1 Introduction", "2 Methods", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			roles := []roleclassify.Assignment{
				{NodeID: "p:3EA10462", Index: 0, Text: tc.first, Role: "heading_1", Trusted: true, Confidence: 1},
				{NodeID: "p:7595AA09", Index: tc.secondIndex, Text: tc.second, Role: "heading_1", Trusted: true, Confidence: 1},
			}
			plan := BuildRoleFormatPlan(profile, roles)
			flow := plan[1].Flow
			if flow == nil || flow.ReviewRequired != tc.wantReview || flow.PageBreakBefore == tc.wantReview {
				t.Errorf("second chapter flow = %+v, want review %t and automatic break %t", flow, tc.wantReview, !tc.wantReview)
			}
		})
	}
}
