package templateprofile

import "testing"

func TestFontSlotDefinitelyUnusedRequiresCertainScriptAbsence(t *testing.T) {
	for _, tc := range []struct {
		name, slot string
		runs       []ResolvedRun
		want       bool
	}{
		{name: "no run evidence", slot: "FontASCII"},
		{name: "pure Chinese has no high ANSI", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "中文。"}}, want: true},
		{name: "pure Chinese has no ASCII", slot: "FontASCII", runs: []ResolvedRun{{Text: "中文。"}}, want: true},
		{name: "EastAsia hint routes smart quotes away from high ANSI", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "“中文”", Style: StyleRule{FontHint: "eastAsia"}}, {Text: "YAG"}}, want: true},
		{name: "hint-free smart quotes stay uncertain", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "“中文”"}}},
		{name: "TNR shortcut cannot resolve language-sensitive accent", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "café", Style: StyleRule{FontHint: "eastAsia", FontEastAsia: "Times New Roman", FontASCII: "Calibri", FontHAnsi: "Calibri"}}}},
		{name: "TNR shortcut cannot resolve supplementary script", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "𝛼", Style: StyleRule{FontHint: "eastAsia", FontEastAsia: "Times New Roman", FontASCII: "Calibri", FontHAnsi: "Calibri"}}}},
		{name: "visible Chinese remains relevant", slot: "FontEastAsia", runs: []ResolvedRun{{Text: "中文。"}}},
		{name: "actual high ANSI", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "café"}}},
		{name: "language-sensitive accent", slot: "FontHAnsi", runs: []ResolvedRun{{Text: "é", Style: StyleRule{FontHint: "eastAsia"}}}},
		{name: "unknown scope", slot: "FontASCII", runs: []ResolvedRun{{Text: "中文。", FontScope: "unknown"}}},
		{name: "TNR can route Chinese to ASCII", slot: "FontASCII", runs: []ResolvedRun{{Text: "中文。", Style: StyleRule{FontEastAsia: "Times New Roman", FontASCII: "Calibri", FontHAnsi: "Calibri"}}}},
		{name: "TNR cannot erase Chinese requirement", slot: "FontEastAsia", runs: []ResolvedRun{{Text: "中文。", Style: StyleRule{FontEastAsia: "Times New Roman", FontASCII: "Calibri", FontHAnsi: "Calibri"}}}},
		{name: "complex slot unsupported", slot: "FontCS", runs: []ResolvedRun{{Text: "English"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FontSlotDefinitelyUnused(tc.slot, tc.runs); got != tc.want {
				t.Errorf("FontSlotDefinitelyUnused(%s,%+v)=%t,want %t", tc.slot, tc.runs, got, tc.want)
			}
		})
	}
}
