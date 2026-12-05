package templateapply

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCoverTitlePlanPreservesExplicitLegacyReviewFlag(t *testing.T) {
	source := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="AB000001"><w:r><w:t>本科生毕业设计（论文）</w:t></w:r></w:p>` +
		`<w:p w14:paraId="AB000002"><w:r><w:t>输电系统建模与控制策略研究</w:t></w:r></w:p>` +
		`<w:p w14:paraId="AB000003"><w:r><w:t>Research on Power Transmission Control</w:t></w:r></w:p>` +
		`<w:p w14:paraId="AB000004"><w:r><w:t>作者：某某</w:t></w:r></w:p></w:body></w:document>`
	profile := &templateprofile.Profile{CoverThesisTitles: map[string]templateprofile.CoverThesisTitleRule{
		"cn": {Style: templateprofile.StyleRule{FontSizeHalfPt: "30", ReviewRequired: true}},
		"en": {Style: templateprofile.StyleRule{FontSizeHalfPt: "30", ReviewRequired: true}},
	}}
	plan, err := BuildCoverThesisTitlePlan(source, profile)
	if err != nil || len(plan) != 2 {
		t.Fatalf("BuildCoverThesisTitlePlan(legacy review) = %d, %v, want 2/nil", len(plan), err)
	}
	for _, item := range plan {
		if item.Apply || !item.Expected.ReviewRequired || item.Reason == "" {
			t.Errorf("BuildCoverThesisTitlePlan(%s) = %+v, want explicit review flag to prevent automatic write", item.Target.NodeID, item)
		}
	}
}
