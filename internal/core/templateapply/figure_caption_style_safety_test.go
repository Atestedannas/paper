package templateapply

import "testing"

func TestFigureReservationStyleSafety(t *testing.T) {
	const normal = `<w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr><w:widowControl w:val="0"/><w:bidi w:val="0"/></w:pPr></w:style>`
	const picture = `<w:style w:type="paragraph" w:styleId="Picture"><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr></w:style>`
	for _, tc := range []struct {
		name, properties, styles string
		want                     bool
	}{
		{name: "no styles part", properties: `<w:pStyle w:val="Normal"/>`, want: true},
		{name: "plain default chain", styles: normal, want: true},
		{name: "plain explicit chain", properties: `<w:pStyle w:val="Picture"/>`, styles: normal + picture, want: true},
		{name: "known inert defaults", styles: `<w:docDefaults><w:pPrDefault><w:pPr><w:suppressAutoHyphens w:val="true"/></w:pPr></w:pPrDefault></w:docDefaults>` + normal, want: true},
		{name: "disabled contextual auto spacing", properties: `<w:contextualSpacing w:val="0"/><w:spacing w:beforeAutospacing="false" w:afterAutospacing="off"/>`, styles: normal, want: true},
		{name: "direct page break", properties: `<w:pageBreakBefore/>`, styles: normal},
		{name: "inherited page break", properties: `<w:pStyle w:val="Picture"/>`, styles: `<w:style w:type="paragraph" w:styleId="Normal"><w:pPr><w:pageBreakBefore/></w:pPr></w:style>` + picture},
		{name: "default page break", styles: `<w:docDefaults><w:pPrDefault><w:pPr><w:pageBreakBefore/></w:pPr></w:pPrDefault></w:docDefaults>` + normal},
		{name: "cycle", properties: `<w:pStyle w:val="Picture"/>`, styles: `<w:style w:type="paragraph" w:styleId="Normal"><w:basedOn w:val="Picture"/></w:style>` + picture},
		{name: "missing explicit style", properties: `<w:pStyle w:val="Missing"/>`, styles: normal},
		{name: "missing based on", properties: `<w:pStyle w:val="Picture"/>`, styles: picture},
		{name: "duplicate style", styles: normal + normal},
		{name: "duplicate default", styles: normal + `<w:style w:type="paragraph" w:styleId="Other" w:default="true"/>`},
		{name: "duplicate properties", styles: `<w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr/><w:pPr/></w:style>`},
		{name: "unknown inherited property", styles: `<w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr><w:framePr/></w:pPr></w:style>`},
		{name: "contextual spacing", properties: `<w:contextualSpacing/>`, styles: normal},
		{name: "auto spacing", properties: `<w:spacing w:beforeAutospacing="1"/>`, styles: normal},
		{name: "inherited auto spacing", styles: `<w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr><w:spacing w:afterAutospacing="on"/></w:pPr></w:style>`},
		{name: "inherited disabled contextual spacing", styles: `<w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr><w:contextualSpacing w:val="false"/></w:pPr></w:style>`, want: true},
		{name: "rtl inheritance", styles: `<w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr><w:bidi/></w:pPr></w:style>`},
		{name: "invalid inert value", properties: `<w:suppressAutoHyphens w:val="unknown"/>`, styles: normal},
		{name: "invalid default value", styles: `<w:style w:type="paragraph" w:styleId="Normal" w:default="unknown"/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := map[string]string{}
			if tc.styles != "" {
				parts["word/styles.xml"] = `<w:styles xmlns:w="` + splitMathWordNS + `">` + tc.styles + `</w:styles>`
			}
			path := writeCQRWSTDocxWithEntries(t, "", parts)
			root, _, err := readSplitMathElements(`<w:p xmlns:w="` + splitMathWordNS + `"><w:pPr>` + tc.properties + `</w:pPr></w:p>`)
			if err != nil {
				t.Fatalf("readSplitMathElements(%s) error = %v, want nil", tc.name, err)
			}
			if got := figureReservationStyleSafety(path)(root); got != tc.want {
				t.Errorf("figureReservationStyleSafety(%s) = %t, want %t", tc.name, got, tc.want)
			}
		})
	}
}

func TestFigureReservationStyleSafetyRejectsMalformedStyles(t *testing.T) {
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/styles.xml": `<w:styles xmlns:w="` + splitMathWordNS + `"><w:style>`})
	p, _, err := readSplitMathElements(`<w:p xmlns:w="` + splitMathWordNS + `"/>`)
	if err != nil {
		t.Fatalf("readSplitMathElements(plain paragraph) error = %v, want nil", err)
	}
	if got := figureReservationStyleSafety(path)(p); got {
		t.Errorf("figureReservationStyleSafety(malformed styles) = %t, want false", got)
	}
}
