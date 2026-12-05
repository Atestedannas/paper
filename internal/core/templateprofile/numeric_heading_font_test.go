package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractNumericHeadingPrefixFontRequiresUnanimousLiteralSamples(t *testing.T) {
	prefix := func(font, text string) string {
		return `<w:r><w:rPr><w:rFonts w:ascii="` + font + `"/></w:rPr><w:t>` + text + `</w:t></w:r>`
	}
	title := prefix("黑体", " Nd:YAG标题")
	wrap := func(raw string) string { return `<w:p>` + raw + title + `</w:p>` }
	for _, tc := range []struct {
		name, body, want string
	}{
		{"default numeric font", wrap(`<w:r><w:t>1.3.3</w:t></w:r>`), "Times New Roman"},
		{"actual numeric font is not hardcoded", wrap(prefix("Arial", "1.3.3")), "Arial"},
		{"samples disagree", wrap(prefix("Times New Roman", "1.3.3")) + wrap(prefix("Arial", "2.3.4")), ""},
		{"prefix characters disagree", wrap(prefix("Times New Roman", "1.3") + prefix("Arial", ".3")), ""},
		{"complex-script prefix character", wrap(prefix("Times New Roman", "1.3.") + `<w:r><w:rPr><w:cs/><w:rFonts w:ascii="Times New Roman" w:cs="Courier New"/></w:rPr><w:t>3</w:t></w:r>`), ""},
		{"RTL prefix character", wrap(prefix("Times New Roman", "1.3.") + `<w:r><w:rPr><w:rtl/><w:rFonts w:ascii="Times New Roman" w:cs="Courier New"/></w:rPr><w:t>3</w:t></w:r>`), ""},
		{"prefix inherited from missing style", wrap(`<w:r><w:rPr><w:rStyle w:val="missing"/></w:rPr><w:t>1.3.3</w:t></w:r>`), ""},
		{"native numbering", `<w:p><w:pPr><w:numPr><w:ilvl w:val="2"/><w:numId w:val="7"/></w:numPr></w:pPr>` + prefix("Times New Roman", "1.3.3") + title + `</w:p>`, ""},
		{"field numbering", wrap(`<w:fldSimple w:instr="SEQ heading"><w:r><w:t>1.3.3</w:t></w:r></w:fldSimple>`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "template.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tc.body + `</w:body></w:document>`,
				"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			variant, found := profile.Styles[numericHeadingASCIIKey]
			if found != (tc.want != "") || variant.FontASCII != tc.want {
				t.Errorf("Extract(%s) numeric ASCII = %q, exists %t; want %q", tc.name, variant.FontASCII, found, tc.want)
			}
			if found {
				evidence := variant.PropertyEvidence["FontASCII"]
				if evidence.State != "resolved" || !strings.Contains(evidence.Source, "word/document.xml/p[1]/run[1]") {
					t.Errorf("Extract(%s) numeric source = %+v, want resolved paragraph/run path", tc.name, evidence)
				}
				if base := profile.Styles["heading_3"]; base.FontASCII != "" || base.PropertyEvidence["FontASCII"].State != "unresolved" {
					t.Errorf("Extract(%s) base ASCII = %q, %+v; want original unresolved conflict", tc.name, base.FontASCII, base.PropertyEvidence["FontASCII"])
				}
			}
		})
	}
}

func TestNumericHeadingVariantPreservesOtherFieldsAndAuthority(t *testing.T) {
	for _, source := range []string{"template_samples", "explicit_requirement:font_conflict", "invalid_or_missing_style"} {
		base := StyleRule{Label: "heading_3", Alignment: "center", FontEastAsia: "黑体", FontSizeHalfPt: "28", Line: "400", LineRule: "exact", RightChars: "200", Bold: true, BoldSet: true, PropertyEvidence: map[string]PropertyEvidence{
			"FontASCII": {State: "unresolved", Source: source}, "Alignment": {Value: "center", State: "resolved", Source: "explicit_requirement:center"},
		}}
		profile := &Profile{Styles: map[string]StyleRule{"heading_3": base}}
		sample := StyleRule{Sources: []StyleSource{{Part: "word/document.xml", ParagraphIndex: 1}}, RunStyles: []ResolvedRun{{Text: "1.3.3", Style: StyleRule{FontASCII: "Times New Roman", PropertyEvidence: map[string]PropertyEvidence{"FontASCII": {Value: "Times New Roman", State: "resolved", Source: "document_defaults"}}}}}}
		deriveNumericHeadingFontStyle(profile, []StyleRule{sample}, []paragraph{{XML: `<w:p><w:r><w:t>1.3.3 标题</w:t></w:r></w:p>`}}, emptyStyleDefinitionSet())
		variant, found := profile.Styles[numericHeadingASCIIKey]
		if found != (source == "template_samples") {
			t.Errorf("deriveNumericHeadingFontStyle(%s) exists = %t, want %t", source, found, source == "template_samples")
		}
		if found && (variant.Alignment != base.Alignment || variant.FontEastAsia != base.FontEastAsia || variant.FontSizeHalfPt != base.FontSizeHalfPt || variant.Line != base.Line || variant.LineRule != base.LineRule || variant.RightChars != base.RightChars || !variant.Bold || !variant.BoldSet) {
			t.Errorf("deriveNumericHeadingFontStyle(%s) = %+v, want unchanged non-ASCII base requirements", source, variant)
		}
		if profile.Styles["heading_3"].PropertyEvidence["FontASCII"].State != "unresolved" {
			t.Errorf("deriveNumericHeadingFontStyle(%s) mutated original property evidence", source)
		}
	}
}

func TestNumericHeadingRejectsHiddenSourceEvidence(t *testing.T) {
	for _, tc := range []struct{ name, prefixProperties, paragraphProperties, defaults, styles string }{
		{name: "direct vanish", prefixProperties: `<w:vanish/>`},
		{name: "direct web hidden", prefixProperties: `<w:webHidden/>`},
		{name: "character style hidden", prefixProperties: `<w:rStyle w:val="Hidden"/>`, styles: `<w:style w:type="character" w:styleId="Hidden"><w:rPr><w:vanish/></w:rPr></w:style>`},
		{name: "character parent hidden", prefixProperties: `<w:rStyle w:val="Child"/>`, styles: `<w:style w:type="character" w:styleId="Child"><w:basedOn w:val="Parent"/></w:style><w:style w:type="character" w:styleId="Parent"><w:rPr><w:vanish/></w:rPr></w:style>`},
		{name: "paragraph style hidden", paragraphProperties: `<w:pStyle w:val="HiddenP"/>`, styles: `<w:style w:type="paragraph" w:styleId="HiddenP"><w:rPr><w:vanish/></w:rPr></w:style>`},
		{name: "document default hidden", defaults: `<w:vanish/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hidden.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr>` + tc.paragraphProperties + `</w:pPr><w:r><w:rPr>` + tc.prefixProperties + `</w:rPr><w:t>1.3.3</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="黑体"/></w:rPr><w:t> Nd标题</w:t></w:r></w:p></w:body></w:document>`,
				"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman"/>` + tc.defaults + `</w:rPr></w:rPrDefault></w:docDefaults>` + tc.styles + `</w:styles>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			if got, exists := profile.Styles[numericHeadingASCIIKey]; exists {
				t.Errorf("Extract(%s) derived hidden numeric font %q, want no derived rule", tc.name, got.FontASCII)
			}
		})
	}
}
