package templateprofile

import "testing"

func TestTabStopsAreAdditiveAndClearIsPositionSpecific(t *testing.T) {
	styles := `<w:styles><w:docDefaults><w:pPrDefault><w:pPr><w:tabs><w:tab w:val="left" w:pos="300"/></w:tabs></w:pPr></w:pPrDefault></w:docDefaults><w:style w:styleId="Base"><w:pPr><w:tabs><w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:leader="dot" w:pos="8296"/></w:tabs></w:pPr></w:style><w:style w:styleId="TOC1"><w:basedOn w:val="Base"/><w:pPr><w:tabs><w:tab w:val="clear" w:pos="300"/></w:tabs></w:pPr></w:style></w:styles>`
	for _, direct := range []string{"", `<w:tabs><w:tab w:val="clear" w:pos="960"/></w:tabs>`, `<w:tabs><w:tab w:val="left" w:pos="8296"/></w:tabs>`} {
		doc := `<w:p><w:pPr><w:pStyle w:val="TOC1"/>` + direct + `</w:pPr><w:r><w:t>References</w:t></w:r></w:p>`
		got := ResolveDocumentTabStops(doc, styles)[0]
		want := 2
		if direct == `<w:tabs><w:tab w:val="clear" w:pos="960"/></w:tabs>` {
			want = 1
		}
		if got.State != "resolved" || len(got.Stops) != want {
			t.Fatalf("ResolveDocumentTabStops(direct=%s)=%+v, want %d resolved stops", direct, got, want)
		}
		last := got.Stops[len(got.Stops)-1]
		align := "right"
		if direct == `<w:tabs><w:tab w:val="left" w:pos="8296"/></w:tabs>` {
			align = "left"
		}
		if last.Position != 8296 || last.Alignment != align {
			t.Errorf("effective final stop=%+v, want %s at8296", last, align)
		}
	}
}

func TestTabStopsDoNotGuessMissingStylesCyclesOrMalformedPositions(t *testing.T) {
	for _, styles := range []string{
		`<w:styles/>`,
		`<w:styles><w:style w:styleId="TOC1"><w:basedOn w:val="TOC1"/></w:style></w:styles>`,
		`<w:styles><w:style w:styleId="TOC1"><w:pPr><w:tabs><w:tab w:val="right" w:pos="oops"/></w:tabs></w:pPr></w:style></w:styles>`,
		`<w:styles><w:style w:styleId="TOC1"><w:pPr><w:bidi/><w:tabs><w:tab w:val="right" w:pos="8296"/></w:tabs></w:pPr></w:style></w:styles>`,
		`<w:styles><w:style w:styleId="TOC1"><w:pPr><w:tabs><w:tab w:val="left" w:pos="960"/><w:tab w:val="right" w:pos="960"/></w:tabs></w:pPr></w:style></w:styles>`,
		`<w:styles><w:style w:styleId="TOC1"><w:pPr><w:tabs><w:tab w:val="right" w:pos="8296" w:leader="invalid"/></w:tabs></w:pPr></w:style></w:styles>`,
	} {
		got := ResolveDocumentTabStops(`<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr></w:p>`, styles)[0]
		if got.State != "unresolved" || len(got.Stops) != 0 {
			t.Errorf("ResolveDocumentTabStops(invalid source)=%+v, want unresolved", got)
		}
	}
}
