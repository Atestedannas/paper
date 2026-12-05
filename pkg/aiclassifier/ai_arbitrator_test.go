package aiclassifier

import "testing"

func TestMergeAIResultsUsesOriginalParagraphIndex(t *testing.T) {
	results := []ClassifyResult{
		{Label: TypeBody},
		{Label: TypeBody},
		{Label: TypeBody},
		{Label: TypeBody},
		{Label: TypeBody},
	}
	indexMap := map[int]int{1: 1, 4: 4}
	updated := mergeAIResults(results, indexMap, []aiResultItem{
		{Index: 4, Label: TypeHeading2, Confidence: 0.96},
		{Index: 1, Label: TypeAbstractTitle, Confidence: 0.99},
	})

	if updated != 2 {
		t.Fatalf("updated = %d, want 2", updated)
	}
	if results[4].Label != TypeHeading2 || results[4].Level != 2 || results[4].Source != "ai" {
		t.Fatalf("paragraph 4 = %+v, want heading_2", results[4])
	}
	if results[1].Label != TypeAbstractTitle || results[1].Source != "ai" {
		t.Fatalf("paragraph 1 = %+v, want abstract_title", results[1])
	}
	if results[0].Label != TypeBody || results[2].Label != TypeBody || results[3].Label != TypeBody {
		t.Fatalf("unclassified paragraphs changed: %+v", results)
	}
}

func TestBuildArbitrationItemsIncludesFormattingAndContext(t *testing.T) {
	features := []ParagraphFeature{
		{Text: "封面", FontSizePt: 18, IsBold: true, Alignment: "center"},
		{Text: "1.1 研究背景", FontSizePt: 12, IsBold: true, Alignment: "left"},
	}
	results := []ClassifyResult{
		{Label: TypeCover, Confidence: 0.98},
		{Label: TypeBody, Confidence: 0.70},
	}

	items, indexMap := buildArbitrationItems(features, results)
	if len(items) != 1 || indexMap[1] != 1 {
		t.Fatalf("items = %+v, indexMap = %+v", items, indexMap)
	}
	item := items[0]
	if item.FontSizePt != 12 || !item.Bold || item.Alignment != "left" ||
		item.PrevLabel != TypeCover || item.RuleLabel != TypeBody {
		t.Fatalf("format context missing: %+v", item)
	}
}

func TestMergeAIResultsDoesNotReplaceHigherConfidenceLocalResult(t *testing.T) {
	results := []ClassifyResult{{Label: TypeHeading2, Confidence: 0.88, Source: "rule"}}
	updated := mergeAIResults(results, map[int]int{0: 0}, []aiResultItem{
		{Index: 0, Label: TypeBody, Confidence: 0.70},
	})
	if updated != 0 || results[0].Label != TypeHeading2 {
		t.Fatalf("lower-confidence AI result replaced local result: %+v", results[0])
	}
}
