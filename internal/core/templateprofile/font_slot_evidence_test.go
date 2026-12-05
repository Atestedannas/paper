package templateprofile

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
)

func TestEastAsianPunctuationParticipatesInFontEvidence(t *testing.T) {
	for _, text := range []string{"。", "、", "《》", "Ａ１", "（）；", "㊙", "ㄅ"} {
		t.Run(text, func(t *testing.T) {
			raw := `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t>中文</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
			got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
			_, blocked := ExecutableStyle(got)
			if got.FontEastAsia != "" || !slices.Contains(blocked, "FontEastAsia") {
				t.Errorf("resolveEffectiveFormatting(%q punctuation in 黑体) EA=%q blocked=%v, want actual Chinese-font difference retained", text, got.FontEastAsia, blocked)
			}
			if !FontSlotApplies("FontEastAsia", text) || FontSlotApplies("FontASCII", text) {
				t.Errorf("FontSlotApplies(%q) EA=%t ASCII=%t, want true/false", text, FontSlotApplies("FontEastAsia", text), FontSlotApplies("FontASCII", text))
			}
		})
	}
}

func TestFontHintScopesActualGlyphEvidence(t *testing.T) {
	for _, text := range []string{"α", "—", "①", "→", "∑"} {
		t.Run(text, func(t *testing.T) {
			raw := `<w:p><w:r><w:rPr><w:rFonts w:hAnsi="Times New Roman" w:hint="default"/></w:rPr><w:t>é</w:t></w:r><w:r><w:rPr><w:rFonts w:hAnsi="Calibri" w:eastAsia="宋体" w:hint="eastAsia"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
			got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
			if got.FontHAnsi != "Times New Roman" || got.FontEastAsia != "宋体" {
				t.Errorf("resolveEffectiveFormatting(hint-scoped %q) HAnsi=%q EA=%q, want Times New Roman/宋体", text, got.FontHAnsi, got.FontEastAsia)
			}
			first := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:hAnsi="Times New Roman" w:hint="default"/></w:rPr><w:t>é</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
			second := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:hAnsi="Calibri" w:eastAsia="宋体" w:hint="eastAsia"/></w:rPr><w:t>`+text+`</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
			combined := aggregateStyleRules("body", []StyleRule{first, second})
			if combined.FontHAnsi != "Times New Roman" {
				t.Errorf("aggregateStyleRules(hint-scoped %q) HAnsi=%q evidence=%+v, want Times New Roman from actual HAnsi glyph", text, combined.FontHAnsi, combined.PropertyEvidence["FontHAnsi"])
			}
		})
	}
}

func TestHAnsiSymbolsRemainRealFontDisagreements(t *testing.T) {
	raw := `<w:p><w:r><w:rPr><w:rFonts w:hAnsi="Times New Roman" w:hint="default"/></w:rPr><w:t>é</w:t></w:r><w:r><w:rPr><w:rFonts w:hAnsi="Courier New" w:hint="default"/></w:rPr><w:t>—</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
	if got.FontHAnsi != "" || got.PropertyEvidence["FontHAnsi"].State != "mixed" {
		t.Errorf("resolveEffectiveFormatting(HAnsi em-dash mismatch) value=%q evidence=%+v, want mixed", got.FontHAnsi, got.PropertyEvidence["FontHAnsi"])
	}
}

func TestComplexScriptFontOverrideDoesNotPolluteASCIISamples(t *testing.T) {
	for _, tc := range []struct {
		name   string
		styles string
		run    string
	}{
		{name: "direct_cs", run: `<w:cs/>`},
		{name: "direct_rtl", run: `<w:rtl/>`},
		{name: "inherited_character_cs", styles: `<w:styles><w:style w:type="character" w:styleId="Complex"><w:rPr><w:cs/></w:rPr></w:style></w:styles>`, run: `<w:rStyle w:val="Complex"/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr><w:t>English</w:t></w:r><w:r><w:rPr>` + tc.run + `<w:rFonts w:ascii="Calibri" w:cs="Arial"/></w:rPr><w:t>123</w:t></w:r></w:p>`
			got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(tc.styles), nil)
			if got.FontASCII != "Times New Roman" {
				t.Errorf("resolveEffectiveFormatting(%s) ASCII=%q evidence=%+v, want actual ASCII Times New Roman", tc.name, got.FontASCII, got.PropertyEvidence["FontASCII"])
			}
		})
	}
}

func TestUnknownFontSelectionDoesNotProveAbsence(t *testing.T) {
	for _, properties := range []string{`<w:cs w:val="invalid"/>`, `<w:rStyle w:val="Missing"/>`, `<w:rFonts w:hint="invalid"/>`} {
		raw := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr><w:t>English</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Calibri"/>` + properties + `</w:rPr><w:t>123</w:t></w:r></w:p>`
		got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
		_, blocked := ExecutableStyle(got)
		if !slices.Contains(blocked, "FontASCII") {
			t.Errorf("ExecutableStyle(uncertain selection %s) blocked=%v, want ASCII review retained", properties, blocked)
		}
	}
}

func TestNativeFontSlotEvidenceSurvivesSavedDOCXRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "punctuation.docx")
	writeDocxEntries(t, path, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t>中文</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>。</w:t></w:r></w:p></w:body></w:document>`,
	})
	got, err := ResolveDocumentEffectiveStyles(path)
	if err != nil {
		t.Fatalf("ResolveDocumentEffectiveStyles(saved DOCX) error=%v, want nil", err)
	}
	if len(got) != 1 || got[0].PropertyEvidence["FontEastAsia"].State != "mixed" {
		t.Errorf("ResolveDocumentEffectiveStyles(saved DOCX)=%+v, want one paragraph retaining punctuation font disagreement", got)
	}
}

func TestAbsentLatinSamplesDoNotInventFontRules(t *testing.T) {
	var samples []StyleRule
	for _, font := range []string{"Calibri", "宋体"} {
		samples = append(samples, resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:ascii="`+font+`" w:hAnsi="`+font+`" w:eastAsia="宋体"/></w:rPr><w:t>正文文字。</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil))
	}
	got := aggregateStyleRules("body", samples)
	_, blocked := ExecutableStyle(got)
	if !slices.Contains(blocked, "FontASCII") || !slices.Contains(blocked, "FontHAnsi") {
		t.Errorf("ExecutableStyle(pure Chinese samples with conflicting unused fonts) blocked=%v, want ASCII and HAnsi uncertainty retained", blocked)
	}
}

func TestLanguageSensitiveGlyphCannotProveFontAbsence(t *testing.T) {
	raw := `<w:p><w:r><w:rPr><w:rFonts w:hAnsi="Times New Roman" w:hint="default"/></w:rPr><w:t>é</w:t></w:r><w:r><w:rPr><w:rFonts w:hAnsi="Calibri" w:eastAsia="宋体" w:hint="eastAsia"/></w:rPr><w:t>é</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
	_, blocked := ExecutableStyle(got)
	if !slices.Contains(blocked, "FontHAnsi") {
		t.Errorf("ExecutableStyle(é with unknown East Asian language) blocked=%v, want uncertain HAnsi candidate preserved", blocked)
	}
}

func TestComplexScriptDirectOffAndHistoricalProperties(t *testing.T) {
	defs := parseStyleDefinitions(`<w:styles><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:cs/></w:rPr></w:style></w:styles>`)
	raw := `<w:p><w:pPr><w:rPr><w:cs/></w:rPr></w:pPr><w:r><w:rPr><w:cs w:val="0"/><w:rFonts w:ascii="Times New Roman"/><w:rPrChange><w:rPr><w:cs/></w:rPr></w:rPrChange></w:rPr><w:t>English</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Calibri" w:cs="Arial"/></w:rPr><w:t>123</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, defs, nil)
	if got.FontASCII != "Times New Roman" {
		t.Errorf("resolveEffectiveFormatting(direct cs=off, inherited cs=on, historical cs) ASCII=%q evidence=%+v, want actual Times New Roman", got.FontASCII, got.PropertyEvidence["FontASCII"])
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal(font selection evidence) error=%v, want nil", err)
	}
	var restored StyleRule
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatalf("json.Unmarshal(font selection evidence) error=%v, want nil", err)
	}
	if len(restored.RunStyles) != 2 || restored.RunStyles[0].FontScope != "" || restored.RunStyles[1].FontScope != "complex" {
		t.Errorf("saved run font scope=%+v, want explicit-off ordinary run and inherited-complex run", restored.RunStyles)
	}
}
