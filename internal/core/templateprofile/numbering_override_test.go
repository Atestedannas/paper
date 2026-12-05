package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestEffectiveNumberingHonorsInstanceOverrides(t *testing.T) {
	const base = `<w:abstractNum w:abstractNumId="9"><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1.%2"/><w:pPr><w:ind w:left="400"/></w:pPr></w:lvl></w:abstractNum>`
	for _, tc := range []struct {
		name, override, indent string
		start                  int
	}{
		{"start only", `<w:lvlOverride w:ilvl="1"><w:startOverride w:val="7"/></w:lvlOverride>`, "400", 7},
		{"level definition", `<w:lvlOverride w:ilvl="1"><w:lvl w:ilvl="1"><w:start w:val="3"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1-%2"/><w:pPr><w:ind w:left="900"/></w:pPr></w:lvl></w:lvlOverride>`, "900", 3},
		{"start overrides level start", `<w:lvlOverride w:ilvl="1"><w:startOverride w:val="8"/><w:lvl w:ilvl="1"><w:start w:val="3"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1-%2"/><w:pPr><w:ind w:left="900"/></w:pPr></w:lvl></w:lvlOverride>`, "900", 8},
		{"zero start", `<w:lvlOverride w:ilvl="1"><w:startOverride w:val="0"/></w:lvlOverride>`, "400", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := ParseNumberingFromRawXML(`<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + base + `<w:num w:numId="22"><w:abstractNumId w:val="9"/>` + tc.override + `</w:num><w:num w:numId="23"><w:abstractNumId w:val="9"/></w:num></w:numbering>`)
			level, ok := profile.effectiveLevel(numberingReference{NumID: 22, NumIDSet: true, Level: 1, LevelSet: true}, "")
			if !ok || level.Start != tc.start || level.Style.LeftTwips != tc.indent {
				t.Errorf("effectiveLevel(%s)=%+v, %v, want start=%d left=%s", tc.name, level, ok, tc.start, tc.indent)
			}
			other, ok := profile.effectiveLevel(numberingReference{NumID: 23, NumIDSet: true, Level: 1, LevelSet: true}, "")
			if !ok || other.Start != 1 || other.Style.LeftTwips != "400" {
				t.Errorf("effectiveLevel(other instance)=%+v, %v, want unmodified base", other, ok)
			}
		})
	}
}

func TestNumberingInstanceMappingsDoNotCrossEmptyOrInvalidElements(t *testing.T) {
	p := ParseNumberingFromRawXML(`<w:numbering><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum><w:num w:numId="2"/><w:num w:numId="3"><w:abstractNumId w:val="1"/></w:num></w:numbering>`)
	if _, exists := p.NumToAbs[2]; exists {
		t.Errorf("NumToAbs[2]=%v, want absent, not borrowed from next num", p.NumToAbs[2])
	}
	if p.NumToAbs[3] != 1 {
		t.Errorf("NumToAbs[3]=%d, want 1", p.NumToAbs[3])
	}
}

func TestInvalidNumberingOverrideCannotFallBackToBase(t *testing.T) {
	for _, override := range []string{
		`<w:lvlOverride w:ilvl="0"><w:startOverride w:val="oops"/></w:lvlOverride>`,
		`<w:lvlOverride w:ilvl="0"><w:lvl w:ilvl="1"/></w:lvlOverride>`,
		`<w:lvlOverride w:ilvl="0"><w:startOverride w:val="3"/></w:lvlOverride><w:lvlOverride w:ilvl="0"><w:startOverride w:val="4"/></w:lvlOverride>`,
	} {
		p := ParseNumberingFromRawXML(`<w:numbering><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum><w:num w:numId="2"><w:abstractNumId w:val="1"/>` + override + `</w:num></w:numbering>`)
		if got, ok := p.effectiveLevel(numberingReference{NumID: 2, NumIDSet: true}, ""); ok {
			t.Errorf("effectiveLevel(invalid override=%s)=%+v, want unresolved", override, got)
		}
	}
}

func TestNumberingZeroSuppressesStyleFallback(t *testing.T) {
	p := ParseNumberingFromRawXML(`<w:numbering><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/><w:pStyle w:val="Heading1"/></w:lvl></w:abstractNum><w:num w:numId="0"><w:abstractNumId w:val="1"/></w:num></w:numbering>`)
	if got, ok := p.effectiveLevel(numberingReference{NumID: 0, NumIDSet: true}, "Heading1"); ok {
		t.Errorf("effectiveLevel(numId=0)=%+v, want numbering disabled", got)
	}
}

func TestNumberingParserPreservesMultilineDefinitionsAndRestartSemantics(t *testing.T) {
	for _, restart := range []string{"", `<w:lvlRestart w:val="0"/>`, `<w:lvlRestart w:val="1"/>`} {
		p := ParseNumberingFromRawXML("<w:numbering>\n<w:abstractNum w:abstractNumId=\"9\">\n<w:lvl w:ilvl=\"1\">\n<w:start w:val=\"2\"/>\n<w:numFmt w:val=\"decimal\"/>\n<w:lvlText w:val=\"%1 &amp; %2\"/>\n<w:isLgl w:val=\"false\"/>" + restart + "\n</w:lvl>\n</w:abstractNum>\n<w:num w:numId=\"22\">\n<w:abstractNumId w:val=\"9\"/>\n</w:num>\n</w:numbering>")
		if p == nil {
			t.Fatal("ParseNumberingFromRawXML(multiline)=nil, want profile")
		}
		got, ok := p.effectiveLevel(numberingReference{NumID: 22, NumIDSet: true, Level: 1, LevelSet: true}, "")
		want := -1
		if restart == `<w:lvlRestart w:val="0"/>` {
			want = 0
		}
		if restart == `<w:lvlRestart w:val="1"/>` {
			want = 1
		}
		if !ok || got.LvlRestart != want || got.LvlText != "%1 & %2" || got.IsLgl {
			t.Errorf("effectiveLevel(multiline restart=%q)=%+v, %v, want restart=%d, decoded text and legal=false", restart, got, ok, want)
		}
	}
}

func TestNumberingOverridesReachSavedTemplateFormatting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "override.docx")
	writeDocxEntries(t, path, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 Introduction</w:t></w:r></w:p></w:body></w:document>`,
		"word/styles.xml":     `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:numPr><w:numId w:val="22"/></w:numPr></w:pPr></w:style></w:styles>`,
		"word/numbering.xml": `<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:abstractNum w:abstractNumId="9"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/><w:pPr><w:ind w:left="400"/></w:pPr></w:lvl></w:abstractNum>
<w:num w:numId="22"><w:abstractNumId w:val="9"/><w:lvlOverride w:ilvl="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/><w:pPr><w:ind w:left="900"/></w:pPr></w:lvl></w:lvlOverride></w:num>
</w:numbering>`,
	})
	p, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Styles["heading_1"].LeftTwips; got != "900" {
		t.Errorf("Extract(instance override).heading_1.LeftTwips=%q, want 900", got)
	}
}
