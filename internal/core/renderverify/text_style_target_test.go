package renderverify

import (
	"context"
	"strings"
	"testing"
)

func TestRenderedStyleDoesNotAcceptAmbiguousOrIncompleteTargets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		spans []TextSpan
		kind  string
	}{
		{
			name: "second occurrence lacks usable geometry",
			text: "摘要",
			spans: []TextSpan{
				{Page: 1, Text: "摘要", Font: "SimHei", FontSize: 15},
				{Page: 2, Text: "摘", Font: "SimSun", FontSize: 12, X: 100, Y: 700, Width: 12},
				{Page: 2, Text: "要", Font: "SimSun", FontSize: 12, X: 400, Y: 700, Width: 12},
			},
			kind: "rendered_style_target_ambiguous",
		},
		{
			name: "directory and chapter share a title",
			text: "参考文献",
			spans: []TextSpan{
				{Page: 1, Text: "参考文献", Font: "SimHei", FontSize: 15},
				{Page: 3, Text: "参考文献", Font: "SimSun", FontSize: 12},
			},
			kind: "rendered_style_target_ambiguous",
		},
		{
			name: "same line repeats the target",
			text: "参考文献",
			spans: []TextSpan{
				{Page: 1, Text: "参考文献参考文献", Font: "SimHei", FontSize: 15},
			},
			kind: "rendered_style_target_ambiguous",
		},
		{
			name:  "only a fragment exists",
			text:  "摘要",
			spans: []TextSpan{{Page: 1, Text: "摘", Font: "SimHei", FontSize: 15}},
			kind:  "rendered_style_target_missing",
		},
		{
			name:  "empty target",
			spans: []TextSpan{{Page: 1, Text: "正文", Font: "SimHei", FontSize: 15}},
			kind:  "rendered_style_target_missing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := checkRenderedStyleTarget(t, tc.spans, TextStyleRule{Name: tc.name, Text: tc.text, FontContains: "SimHei", FontSize: 15})
			if result.Passed || len(result.Issues) != 1 || result.Issues[0].Kind != tc.kind {
				t.Errorf("Check(text=%q, spans=%+v) = passed:%t issues:%+v, want false/%s", tc.text, tc.spans, result.Passed, result.Issues, tc.kind)
			}
		})
	}
}

func TestRenderedStyleChecksEveryTargetRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		font string
		size float64
		kind string
	}{
		{name: "later run has wrong font", font: "SimSun", size: 15, kind: "rendered_font_mismatch"},
		{name: "later run has wrong size", font: "SimHei", size: 12, kind: "rendered_font_size_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spans := []TextSpan{
				{Page: 1, Text: "摘", Font: "SimHei", FontSize: 15, X: 250, Y: 700, Width: 15, PageWidth: 595},
				{Page: 1, Text: "要", Font: tc.font, FontSize: tc.size, X: 265, Y: 700, Width: 15, PageWidth: 595},
			}
			result := checkRenderedStyleTarget(t, spans, TextStyleRule{Name: "abstract", Text: "摘要", FontContains: "SimHei", FontSize: 15})
			if result.Passed || len(result.Issues) != 1 || result.Issues[0].Kind != tc.kind {
				t.Errorf("Check(multi-run=%+v) = passed:%t issues:%+v, want false/%s", spans, result.Passed, result.Issues, tc.kind)
			}
		})
	}
}

func TestRenderedStyleUsesOnlyTargetRunsAndCombinedBounds(t *testing.T) {
	spans := []TextSpan{
		{Page: 1, Text: "摘", Font: "SimHei", FontSize: 15, X: 280, Y: 700, Width: 15, PageWidth: 590},
		{Page: 1, Text: "要", Font: "SimHei", FontSize: 15, X: 295, Y: 700, Width: 15, PageWidth: 590},
		{Page: 1, Text: " unrelated", Font: "Arial", FontSize: 9, X: 310, Y: 700, Width: 70, PageWidth: 590},
	}
	result := checkRenderedStyleTarget(t, spans, TextStyleRule{Name: "abstract", Text: "摘 要", FontContains: "SimHei", FontSize: 15, Alignment: "center"})
	if !result.Passed {
		t.Errorf("Check(split centered target and unrelated span) = %+v, want pass", result.Issues)
	}
}

func TestRenderedStyleDoesNotJoinIndependentTextObjects(t *testing.T) {
	for _, tc := range []struct {
		name   string
		second TextSpan
	}{
		{name: "another page", second: TextSpan{Page: 2, X: 265, Y: 700, Width: 15}},
		{name: "another line", second: TextSpan{Page: 1, X: 265, Y: 680, Width: 15}},
		{name: "another column", second: TextSpan{Page: 1, X: 465, Y: 700, Width: 15}},
		{name: "missing run bounds", second: TextSpan{Page: 1, X: 265, Y: 700}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := tc.second
			second.Text, second.Font, second.FontSize = "要", "SimHei", 15
			spans := []TextSpan{{Page: 1, Text: "摘", Font: "SimHei", FontSize: 15, X: 250, Y: 700, Width: 15}, second}
			result := checkRenderedStyleTarget(t, spans, TextStyleRule{Name: tc.name, Text: "摘要", FontContains: "SimHei", FontSize: 15})
			if result.Passed || len(result.Issues) != 1 || result.Issues[0].Kind != "rendered_style_target_missing" {
				t.Errorf("Check(independent objects=%+v) = passed:%t issues:%+v, want missing target", spans, result.Passed, result.Issues)
			}
		})
	}
}

func TestRenderedStyleDoesNotGuessAlignmentWithoutTargetBounds(t *testing.T) {
	for _, span := range []TextSpan{
		{Page: 1, Text: "摘要", FontSize: 15},
		{Page: 1, Text: "摘要和正文", FontSize: 15, X: 260, Width: 70, PageWidth: 590},
	} {
		result := checkRenderedStyleTarget(t, []TextSpan{span}, TextStyleRule{Name: "abstract", Text: "摘要", FontSize: 15, Alignment: "center"})
		if result.Passed || len(result.Issues) != 1 || result.Issues[0].Kind != "rendered_alignment_target_unresolved" {
			t.Errorf("Check(target bounds=%+v) = passed:%t issues:%+v, want unresolved alignment", span, result.Passed, result.Issues)
		}
	}
}

func checkRenderedStyleTarget(t *testing.T, spans []TextSpan, rule TextStyleRule) Result {
	t.Helper()
	pageCount := 1
	for _, span := range spans {
		pageCount = max(pageCount, span.Page)
	}
	pages := make([]string, pageCount)
	for _, span := range spans {
		pages[max(1, span.Page)-1] += span.Text
	}
	for i := range pages {
		if strings.TrimSpace(pages[i]) == "" {
			pages[i] = "unrelated rendered text"
		}
	}
	result, err := Check(context.Background(), renderSource(t), Options{
		Enabled:        true,
		Strict:         true,
		Renderer:       fakeRenderer{},
		TextExtractor:  fakeLayoutExtractor{pages: pages, spans: spans},
		TextStyleRules: []TextStyleRule{rule},
	})
	if err != nil {
		t.Fatalf("Check(style=%+v) error = %v", rule, err)
	}
	return result
}
