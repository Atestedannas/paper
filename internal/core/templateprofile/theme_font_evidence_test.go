package templateprofile

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestUnresolvedThemeFontCannotUseStaleConcrete(t *testing.T) {
	for _, tc := range []struct {
		font, theme, attribute, reference string
	}{
		{"FontASCII", "FontASCIITheme", "ascii", "minorAscii"},
		{"FontHAnsi", "FontHAnsiTheme", "hAnsi", "minorHAnsi"},
		{"FontEastAsia", "FontEastAsiaTheme", "eastAsia", "minorEastAsia"},
		{"FontCS", "FontCSTheme", "cs", "minorBidi"},
	} {
		t.Run(tc.font, func(t *testing.T) {
			themeAttribute := tc.attribute + "Theme"
			if tc.attribute == "cs" {
				themeAttribute = "cstheme"
			}
			raw := `<w:r><w:rPr><w:rFonts w:` + tc.attribute + `="Ignored Font" w:` + themeAttribute + `="` + tc.reference + `"/></w:rPr><w:t>中文 English é</w:t></w:r>`
			got, valid := declaredFormatting(materializeThemeFonts(raw, themeFontResolver{}), "direct_run")
			if !valid {
				t.Fatal("declaredFormatting(valid XML) valid=false, want true")
			}
			v := reflect.ValueOf(got)
			if value := v.FieldByName(tc.font).String(); value != "" {
				t.Errorf("declaredFormatting(unresolved theme) %s=%q, want no stale concrete font", tc.font, value)
			}
			if value := v.FieldByName(tc.theme).String(); value != tc.reference {
				t.Errorf("declaredFormatting(unresolved theme) %s=%q, want reference %q retained for review", tc.theme, value, tc.reference)
			}
			for _, name := range []string{tc.font, tc.theme} {
				if evidence := got.PropertyEvidence[name]; evidence.State != "unresolved" || evidence.Source != "unresolved_font_theme" {
					t.Errorf("declaredFormatting(unresolved theme) evidence[%s]=%+v, want unresolved_font_theme", name, evidence)
				}
			}
			observed := resolveEffectiveFormatting(StyleRule{}, `<w:p>`+materializeThemeFonts(raw, themeFontResolver{})+`</w:p>`, parseStyleDefinitions(""), nil)
			_, blocked := ExecutableStyle(observed)
			for _, name := range []string{tc.font, tc.theme} {
				if !slices.Contains(blocked, name) {
					t.Errorf("ExecutableStyle(unresolved theme) blocked=%v, want %s requiring review", blocked, name)
				}
			}
		})
	}
}

func TestResolvedThemeFontRetainsConcreteEvidence(t *testing.T) {
	resolver := themeFontResolver{Minor: themeFontFamily{Latin: "Actual Latin", EastAsia: "Actual Chinese", Complex: "Actual Complex"}}
	raw := `<w:r><w:rPr><w:rFonts w:ascii="Ignored Font" w:asciiTheme="minorAscii" w:hAnsiTheme="minorHAnsi" w:eastAsiaTheme="minorEastAsia" w:cstheme="minorBidi"/></w:rPr><w:t>中文 English é</w:t></w:r>`
	got, valid := declaredFormatting(materializeThemeFonts(raw, resolver), "direct_run")
	if !valid {
		t.Fatal("declaredFormatting(valid resolved theme XML) valid=false, want true")
	}
	for name, want := range map[string]string{"FontASCII": "Actual Latin", "FontHAnsi": "Actual Latin", "FontEastAsia": "Actual Chinese", "FontCS": "Actual Complex"} {
		if value := reflect.ValueOf(got).FieldByName(name).String(); value != want || got.PropertyEvidence[name].State != "resolved" {
			t.Errorf("declaredFormatting(resolved theme) %s=%q evidence=%+v, want %q resolved", name, value, got.PropertyEvidence[name], want)
		}
	}
}

func TestUnresolvedThemeInheritanceAndDirectOverride(t *testing.T) {
	const concrete = `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体" w:cs="Arial"/>`
	const themes = `<w:rFonts w:asciiTheme="minorAscii" w:hAnsiTheme="minorHAnsi" w:eastAsiaTheme="minorEastAsia" w:cstheme="minorBidi"/>`
	for _, tc := range []struct {
		name, inherited, direct string
		wantResolved            bool
	}{
		{"direct_concrete_over_unresolved_theme", themes, concrete, true},
		{"direct_unresolved_theme_over_concrete", concrete, themes, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defs := parseStyleDefinitions(`<w:styles><w:docDefaults><w:rPrDefault><w:rPr>` + tc.inherited + `</w:rPr></w:rPrDefault></w:docDefaults></w:styles>`)
			raw := `<w:p><w:r><w:rPr>` + tc.direct + `</w:rPr><w:t>中文 English é</w:t></w:r></w:p>`
			got := resolveEffectiveFormatting(StyleRule{}, raw, defs, nil)
			_, blocked := ExecutableStyle(got)
			for _, name := range []string{"FontASCII", "FontHAnsi", "FontEastAsia", "FontCS"} {
				value := reflect.ValueOf(got).FieldByName(name).String()
				if tc.wantResolved {
					if value == "" || slices.Contains(blocked, name) || slices.Contains(blocked, name+"Theme") {
						t.Errorf("resolveEffectiveFormatting(%s) %s=%q blocked=%v, want concrete overriding inherited unresolved theme", tc.name, name, value, blocked)
					}
				} else if value != "" || !slices.Contains(blocked, name) || !slices.Contains(blocked, name+"Theme") {
					t.Errorf("resolveEffectiveFormatting(%s) %s=%q blocked=%v, want unresolved theme overriding inherited concrete", tc.name, name, value, blocked)
				}
			}
		})
	}
}

func TestUnresolvedThemeSampleBlocksConcreteConsensus(t *testing.T) {
	unknown := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:asciiTheme="minorAscii"/></w:rPr><w:t>English</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
	known := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr><w:t>English</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
	for _, samples := range [][]StyleRule{{unknown, known}, {known, unknown}} {
		got := aggregateStyleRules("body", samples)
		_, blocked := ExecutableStyle(got)
		if got.FontASCII != "" || !slices.Contains(blocked, "FontASCII") {
			t.Errorf("aggregateStyleRules(unresolved theme and concrete samples) font=%q blocked=%v, want unknown template font retained for review", got.FontASCII, blocked)
		}
	}
}

func TestUnresolvedThemeFontSurvivesSavedDOCXRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unresolved-theme.docx")
	writeDocxEntries(t, path, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:rPr><w:rFonts w:ascii="Ignored Font" w:asciiTheme="minorAscii"/></w:rPr><w:t>English</w:t></w:r></w:p></w:body></w:document>`,
	})
	got, err := ResolveDocumentEffectiveStyles(path)
	if err != nil {
		t.Fatalf("ResolveDocumentEffectiveStyles(saved DOCX) error=%v, want nil", err)
	}
	if len(got) != 1 {
		t.Fatalf("ResolveDocumentEffectiveStyles(saved DOCX) paragraphs=%d, want 1", len(got))
	}
	_, blocked := ExecutableStyle(got[0])
	if got[0].FontASCII != "" || !slices.Contains(blocked, "FontASCII") || !slices.Contains(blocked, "FontASCIITheme") {
		t.Errorf("ResolveDocumentEffectiveStyles(saved unresolved-theme DOCX) font=%q blocked=%v, want unresolved font and theme review", got[0].FontASCII, blocked)
	}
}
