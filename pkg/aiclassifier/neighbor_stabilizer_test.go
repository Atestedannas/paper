package aiclassifier

import "testing"

func TestStabilizeClassificationByNeighborsCorrectsFormattingOutlier(t *testing.T) {
	features := []ParagraphFeature{
		{FontSizePt: 12, IsBold: true, Alignment: "left"},
		{FontSizePt: 12, IsBold: true, Alignment: "left"},
		{FontSizePt: 12, IsBold: true, Alignment: "left"},
	}
	results := []ClassifyResult{
		{Label: TypeHeading2, Confidence: 0.96},
		{Label: TypeBody, Confidence: 0.65},
		{Label: TypeHeading2, Confidence: 0.94},
	}

	got := stabilizeClassificationByNeighbors(features, results)
	if got[1].Label != TypeHeading2 || got[1].Source != "neighbor_vote" {
		t.Fatalf("middle result = %+v, want neighbor-voted heading_2", got[1])
	}
}

func TestStabilizeClassificationByNeighborsPreservesDifferentFormatting(t *testing.T) {
	features := []ParagraphFeature{
		{FontSizePt: 12, IsBold: true, Alignment: "left"},
		{FontSizePt: 12, IsBold: false, Alignment: "justify"},
		{FontSizePt: 12, IsBold: true, Alignment: "left"},
	}
	results := []ClassifyResult{
		{Label: TypeHeading2, Confidence: 0.96},
		{Label: TypeBody, Confidence: 0.65},
		{Label: TypeHeading2, Confidence: 0.94},
	}

	got := stabilizeClassificationByNeighbors(features, results)
	if got[1].Label != TypeBody {
		t.Fatalf("different-format body was changed: %+v", got[1])
	}
}
