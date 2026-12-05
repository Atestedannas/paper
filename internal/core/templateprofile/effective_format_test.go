package templateprofile

import (
	"testing"
)

func TestDirectFontDisplacesUnresolvedInheritedThemeEvidence(t *testing.T) {
	defs := parseStyleDefinitions(`<w:styles><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:asciiTheme="minorAscii" w:hAnsiTheme="minorHAnsi" w:eastAsiaTheme="minorEastAsia" w:cstheme="minorBidi"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`)
	raw := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体" w:cs="Arial"/></w:rPr><w:t>中文 English é</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, defs, nil)
	_, blocked := ExecutableStyle(got)
	for _, name := range blocked {
		if name == "FontASCIITheme" || name == "FontHAnsiTheme" || name == "FontEastAsiaTheme" || name == "FontCSTheme" {
			t.Errorf("ExecutableStyle(direct fonts over inherited themes) blocked %s with evidence %#v, want displaced theme not blocked", name, got.PropertyEvidence[name])
		}
	}
	if got.FontASCII != "Times New Roman" || got.FontEastAsia != "宋体" {
		t.Errorf("resolveEffectiveFormatting(direct fonts) = ASCII:%q EastAsia:%q, want Times New Roman/宋体", got.FontASCII, got.FontEastAsia)
	}
}

func TestEffectiveFormattingIncludesASCIISymbolRuns(t *testing.T) {
	for _, symbol := range []string{"()", "[1]", "+=", ".,;:"} {
		t.Run(symbol, func(t *testing.T) {
			for _, symbolFont := range []string{"Times New Roman", "Courier New"} {
				raw := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr><w:t>English</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="` + symbolFont + `"/></w:rPr><w:t>` + symbol + `</w:t></w:r></w:p>`
				got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
				wantValue, wantState := "Times New Roman", "resolved"
				if symbolFont != wantValue {
					wantValue, wantState = "", "mixed"
				}
				if got.FontASCII != wantValue || got.PropertyEvidence["FontASCII"].State != wantState {
					t.Errorf("resolveEffectiveFormatting(symbol=%q, font=%q) ASCII=%q state=%q, want %q/%q", symbol, symbolFont, got.FontASCII, got.PropertyEvidence["FontASCII"].State, wantValue, wantState)
				}
			}
		})
	}
}

func TestEffectiveFormattingUsesTextNotParagraphMark(t *testing.T) {
	defs := parseStyleDefinitions(`<w:styles><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:firstLineChars="200"/></w:pPr></w:style></w:styles>`)
	raw := `<w:p><w:pPr><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="48"/></w:rPr></w:pPr><w:r><w:t>普通正文</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, defs, nil)
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.Line != "360" || got.FirstLineChars != "200" {
		t.Fatalf("effective formatting=%#v, want default Song12 and inherited 1.5 line/2char indent", got)
	}
	if got.PropertyEvidence["FontEastAsia"].Source != "document_defaults" {
		t.Fatalf("font source=%#v", got.PropertyEvidence["FontEastAsia"])
	}
}

func TestMixedScriptFontsRemainSeparate(t *testing.T) {
	raw := `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>中文</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>English</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
	if got.FontEastAsia != "宋体" || got.FontASCII != "Times New Roman" || got.FontSizeHalfPt != "24" || len(got.RunStyles) != 2 {
		t.Fatalf("mixed-script formatting=%#v", got)
	}
}

func TestMixedFontCannotBeDecidedByLongestRun(t *testing.T) {
	raw := `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t>这是一段较长的普通文字</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>强调</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
	if got.FontEastAsia != "" || got.PropertyEvidence["FontEastAsia"].State != "mixed" {
		t.Fatalf("mixed font=%#v, want mixed without uniform font", got)
	}
	if got.RunStyles[1].Style.FontEastAsia != "黑体" {
		t.Fatal("individual run formatting was lost")
	}
}

func TestMissingFormattingStyleIsNotAnImplicitDefault(t *testing.T) {
	raw := `<w:p><w:pPr><w:pStyle w:val="Missing"/></w:pPr><w:r><w:t>正文</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{FontSizeHalfPt: "24"}, raw, parseStyleDefinitions(""), nil)
	if got.FontSizeHalfPt != "" || got.PropertyEvidence["FontSizeHalfPt"].State != "unresolved" {
		t.Fatalf("missing style=%#v, want unresolved", got)
	}
}

func TestDirectParagraphFormattingSurvivesUnresolvedInheritance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		styles string
	}{
		{name: "missing_style"},
		{name: "cyclic_style", styles: `<w:styles><w:style w:type="paragraph" w:styleId="Unresolved"><w:basedOn w:val="Unresolved"/><w:pPr><w:spacing w:before="240"/></w:pPr></w:style></w:styles>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<w:p><w:pPr><w:pStyle w:val="Unresolved"/><w:jc w:val="both"/><w:spacing w:line="340" w:lineRule="exact"/><w:outlineLvl w:val="2"/></w:pPr><w:r><w:t>模板中的直接段落格式</w:t></w:r></w:p>`
			got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(tc.styles), nil)
			if got.Alignment != "both" || got.Line != "340" || got.LineRule != "exact" || got.OutlineLevel != "2" {
				t.Errorf("resolveEffectiveFormatting(%s) direct properties = alignment:%q line:%q rule:%q outline:%q, want both/340/exact/2", tc.name, got.Alignment, got.Line, got.LineRule, got.OutlineLevel)
			}
			for _, name := range []string{"Alignment", "Line", "LineRule", "OutlineLevel"} {
				if evidence := got.PropertyEvidence[name]; evidence.State != "resolved" || evidence.Source != "direct_paragraph" {
					t.Errorf("resolveEffectiveFormatting(%s) evidence[%s] = %#v, want resolved direct_paragraph", tc.name, name, evidence)
				}
			}
			if got.BeforeTwips != "" || got.PropertyEvidence["BeforeTwips"].State != "unresolved" || got.FontSizeHalfPt != "" {
				t.Errorf("resolveEffectiveFormatting(%s) inherited properties = before:%q evidence:%#v size:%q, want unresolved without guessed values", tc.name, got.BeforeTwips, got.PropertyEvidence["BeforeTwips"], got.FontSizeHalfPt)
			}
		})
	}
}

func TestEffectiveFormattingKeepsNativeUnitsAndComplexSizeSeparate(t *testing.T) {
	raw := `<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact" w:beforeLines="100"/><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:szCs w:val="36"/></w:rPr><w:t>正文</w:t></w:r></w:p>`
	got := resolveEffectiveFormatting(StyleRule{}, raw, parseStyleDefinitions(""), nil)
	if got.FontSizeHalfPt != "" || got.ComplexSizeHalfPt != "36" || got.Line != "400" || got.LineRule != "exact" || got.BeforeLines != "100" || got.BeforeTwips != "" || got.FirstLineChars != "200" {
		t.Fatalf("native units=%#v", got)
	}
}

func TestFormattingConsensusDoesNotInventACombination(t *testing.T) {
	// Independent modes would invent A/24/left, which none of these uses.
	samples := []StyleRule{
		{FontEastAsia: "A", FontSizeHalfPt: "24", Alignment: "center"},
		{FontEastAsia: "A", FontSizeHalfPt: "28", Alignment: "left"},
		{FontEastAsia: "B", FontSizeHalfPt: "24", Alignment: "left"},
	}
	got := aggregateStyleRules("body", samples)
	if !got.ReviewRequired || got.FontEastAsia != "" || got.FontSizeHalfPt != "" || got.Alignment != "" {
		t.Fatalf("synthetic consensus=%#v, want conflict/review", got)
	}
}

func TestUnresolvedHeadingSampleCannotBeDroppedBySizeFilter(t *testing.T) {
	unknown := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:pPr><w:pStyle w:val="Missing"/></w:pPr><w:r><w:t>1 标题</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
	got := aggregateStyleRules("heading_1", []StyleRule{{FontSizeHalfPt: "28"}, unknown})
	if !got.ReviewRequired || got.SampleCount != 2 {
		t.Fatalf("heading consensus=%#v, want both samples retained and review", got)
	}
}

func TestEffectiveItalicUsesInheritanceAndDirectOverride(t *testing.T) {
	defs := parseStyleDefinitions(`<w:styles><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:i/></w:rPr></w:style></w:styles>`)
	for _, tc := range []struct {
		properties string
		want       bool
	}{{"", true}, {`<w:rPr><w:i w:val="0"/></w:rPr>`, false}} {
		raw := `<w:p><w:pPr><w:rPr><w:i w:val="0"/></w:rPr></w:pPr><w:r>` + tc.properties + `<w:t>文字</w:t></w:r></w:p>`
		got, known, reason := resolveParagraphEmphasis(raw, defs, true)
		if !known || got != tc.want {
			t.Errorf("italic(%s)=%t known=%t reason=%s, want %t known", tc.properties, got, known, reason, tc.want)
		}
	}
}

func TestExplicitBodyWordingProvidesPropertiesWithoutVisualLeak(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"body": {FontSizeHalfPt: "24", BoldSet: true}}}
	applyBodyRequirements(p, []string{"字体用宋体小四号、首行缩进两个字，两端对齐，1.5倍行距。"})
	got := p.Styles["body"]
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.Alignment != "both" || got.Line != "360" || got.FirstLineChars != "200" || got.Bold {
		t.Fatalf("explicit properties=%#v", got)
	}
	applyBodyRequirements(p, []string{"字体用黑体小四号。"})
	if len(p.Conflicts) != 1 || !p.Styles["body"].ReviewRequired || p.Styles["body"].FontEastAsia != "" {
		t.Fatalf("conflicting explicit font=%#v", p)
	}
}
