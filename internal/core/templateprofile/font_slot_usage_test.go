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
		{name: "hint-free Latin ligatures exclude EastAsia", slot: "FontEastAsia", runs: []ResolvedRun{{Text: "control ﬂexibility and eﬃciency"}}, want: true},
		{name: "EastAsia hint on Latin ligatures stays relevant", slot: "FontEastAsia", runs: []ResolvedRun{{Text: "eﬃciency", Style: StyleRule{FontHint: "eastAsia"}}}, want: false},
		{name: "hint-free smart quotes stay uncertain for EastAsia", slot: "FontEastAsia", runs: []ResolvedRun{{Text: "“quote”"}}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FontSlotDefinitelyUnused(tc.slot, tc.runs); got != tc.want {
				t.Errorf("FontSlotDefinitelyUnused(%s,%+v)=%t,want %t", tc.slot, tc.runs, got, tc.want)
			}
		})
	}
}

func TestComplexScriptSlotDefinitelyUnused(t *testing.T) {
	for _, tc := range []struct {
		name string
		runs []ResolvedRun
		want bool
	}{
		{name: "empty runs"},
		{
			name: "chinese english and superscript citation unused CS",
			runs: []ResolvedRun{
				{Text: "随着互联网发展，社交网络服务（SNS）", Style: StyleRule{FontHint: "eastAsia"}},
				{Text: "[1]", Style: StyleRule{FontHint: "eastAsia", FontCS: "Times New Roman"}},
			},
			want: true,
		},
		{name: "complex font scope", runs: []ResolvedRun{{Text: "123", FontScope: "complex"}}},
		{name: "unknown font scope", runs: []ResolvedRun{{Text: "中文", FontScope: "unknown"}}},
		{name: "arabic script", runs: []ResolvedRun{{Text: "العربية"}}},
		{name: "hebrew script", runs: []ResolvedRun{{Text: "שלום"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComplexScriptSlotDefinitelyUnused(tc.runs); got != tc.want {
				t.Errorf("ComplexScriptSlotDefinitelyUnused(%+v) = %t, want %t", tc.runs, got, tc.want)
			}
		})
	}
}
