package templateprofile

import (
	"slices"
	"testing"
)

func TestRunHintsRemainObservationsNotUniformRequirements(t *testing.T) {
	raw := `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:hint="eastAsia"/></w:rPr><w:t>中文</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hint="default"/></w:rPr><w:t>English</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
	executable, blocked := ExecutableStyle(got)
	if slices.Contains(blocked, "FontHint") || executable.FontHint != "" || got.PropertyEvidence["FontHint"].State == "mixed" {
		t.Errorf("ExecutableStyle(mixed run hints) hint=%q evidence=%+v blocked=%v, want observational hints without uniform writer requirement", executable.FontHint, got.PropertyEvidence["FontHint"], blocked)
	}
	if got.RunStyles[0].Style.FontHint != "eastAsia" || got.RunStyles[1].Style.FontHint != "default" {
		t.Errorf("resolveEffectiveFormatting(run hints) runs=%+v, want original per-run hints", got.RunStyles)
	}
}

func TestFontSamplesUseApplicableRunsWhenAvailable(t *testing.T) {
	chinese := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Calibri"/></w:rPr><w:t>中文样例</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
	english := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Times New Roman"/></w:rPr><w:t>English +</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
	got := aggregateStyleRules("body", []StyleRule{chinese, english})
	if got.FontASCII != "Times New Roman" || got.FontEastAsia != "宋体" {
		t.Errorf("aggregateStyleRules(script-specific samples) ASCII=%q EastAsia=%q evidence=%+v, want Times New Roman/宋体", got.FontASCII, got.FontEastAsia, got.PropertyEvidence)
	}
	if chinese.FontASCII != "Calibri" || english.FontEastAsia != "黑体" {
		t.Error("aggregateStyleRules changed input evidence; want immutable samples")
	}
}

func TestApplicableFontDisagreementStillBlocks(t *testing.T) {
	samples := []StyleRule{}
	for _, font := range []string{"Times New Roman", "Calibri"} {
		samples = append(samples, resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:ascii="`+font+`"/></w:rPr><w:t>English</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil))
	}
	got := aggregateStyleRules("body", samples)
	_, blocked := ExecutableStyle(got)
	if got.FontASCII != "" || !slices.Contains(blocked, "FontASCII") {
		t.Errorf("ExecutableStyle(disagreeing actual Latin samples) ASCII=%q blocked=%v, want conflict retained", got.FontASCII, blocked)
	}
}

func TestSampleHintWithoutAggregateEvidenceIsNotWritten(t *testing.T) {
	rule := StyleRule{FontHint: "eastAsia", Sources: []StyleSource{{Text: "中文"}}}
	got, _ := ExecutableStyle(rule)
	if got.FontHint != "" {
		t.Errorf("sample hint propagated without evidence: %q", got.FontHint)
	}
}

func TestHintSensitiveScriptCannotProveFontSlotAbsent(t *testing.T) {
	samples := []StyleRule{
		{FontEastAsia: "宋体", RunStyles: []ResolvedRun{{Text: "中文"}}},
		{FontEastAsia: "黑体", RunStyles: []ResolvedRun{{Text: "α", Style: StyleRule{FontHint: "eastAsia"}}}},
	}
	got := scopeFontSamples(samples)
	if got[1].FontEastAsia != "黑体" {
		t.Error("Greek hint-sensitive candidate was incorrectly discarded")
	}
}
