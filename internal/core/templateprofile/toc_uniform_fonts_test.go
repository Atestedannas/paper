package templateprofile

import (
	"slices"
	"testing"
)

func TestExplicitUniformTOCFontsRejectsInvalidLevelKeys(t *testing.T) {
	base := StyleRule{FontASCII: "Times New Roman", PropertyEvidence: map[string]PropertyEvidence{"FontASCII": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为Times New Roman"}}}
	for _, key := range []string{"", "toc_entry", "toc_entry_0", "toc_entry_1", "toc_entry_10", "toc_entry_-2", "toc_entry_02", "toc_entry_+2", "toc_entry_2.0", "heading_2", "toc_entry_2\x00toc_entry"} {
		if rule, ok := ExplicitUniformTOCFonts(base, key); ok {
			t.Errorf("ExplicitUniformTOCFonts(key=%q) = %+v, want no executable derivation", key, rule)
		}
	}
}

func TestExplicitUniformTOCFontsKeepsPartialConflictBlocked(t *testing.T) {
	conflict := PropertyEvidence{State: "conflict", Value: "Arial", Source: "explicit_requirement: conflicting Latin font requirements"}
	base := StyleRule{FontASCII: "Arial", FontHAnsi: "Times New Roman", PropertyEvidence: map[string]PropertyEvidence{
		"FontASCII": conflict,
		"FontHAnsi": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为Times New Roman"},
	}}
	rule, ok := ExplicitUniformTOCFonts(base, "toc_entry_2")
	executable, blocked := ExecutableStyle(rule)
	if !ok || executable.FontASCII != "" || executable.FontHAnsi != "Times New Roman" || !slices.Contains(blocked, "FontASCII") || rule.PropertyEvidence["FontASCII"] != conflict {
		t.Errorf("ExecutableStyle(ExplicitUniformTOCFonts(partial conflict)) = %+v blocked:%v found:%t, want unresolved ASCII retained and only HAnsi executable", executable, blocked, ok)
	}
}

func TestExplicitUniformTOCFontsDoesNotSmuggleUnprovenSiblingProperties(t *testing.T) {
	for _, tc := range []struct{ name, source, state, value string }{
		{name: "invalid source", source: "invalid_or_missing_style", state: "resolved", value: "Arial"},
		{name: "empty requirement", source: "explicit_requirement: ", state: "resolved", value: "Arial"},
		{name: "unknown state", source: "explicit_requirement: sample font", state: "observed", value: "Arial"},
		{name: "mismatched value", source: "explicit_requirement: Latin font", state: "resolved", value: "Calibri"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := StyleRule{FontASCII: "Arial", FontHAnsi: "Times New Roman", PropertyEvidence: map[string]PropertyEvidence{
				"FontASCII": {State: tc.state, Value: tc.value, Source: tc.source},
				"FontHAnsi": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为Times New Roman"},
			}}
			rule, ok := ExplicitUniformTOCFonts(base, "toc_entry_9")
			if !ok || rule.FontASCII != "" || rule.FontHAnsi != "Times New Roman" {
				t.Errorf("ExplicitUniformTOCFonts(%s) = %+v found:%t, want only proven HAnsi", tc.name, rule, ok)
			}
		})
	}
}
