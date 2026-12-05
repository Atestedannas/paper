package templateapply

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func layoutQualityFixture(t *testing.T) (string, LayoutQualityPlan) {
	t.Helper()
	p := func(text string) string {
		return `<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	cell := func(text, extra string) string {
		return `<w:tc><w:tcPr><w:tcW w:w="2200" w:type="dxa"/>` + extra + `</w:tcPr>` + p(text) + `</w:tc>`
	}
	row := func(cells string) string {
		return `<w:tr><w:trPr><w:trHeight w:val="450" w:hRule="atLeast"/></w:trPr>` + cells + `</w:tr>`
	}
	table := `<w:tbl><w:tblGrid><w:gridCol w:w="2200"/><w:gridCol w:w="2200"/></w:tblGrid>` + row(cell("Column A", "")+cell("Column B", "")) + row(cell("Penultimate", "")+cell("Data A", "")) + row(cell("Last", "")+cell("Data B", "")) + `</w:tbl>`
	merged := `<w:tbl><w:tblGrid><w:gridCol w:w="2200"/><w:gridCol w:w="2200"/></w:tblGrid>` + row(`<w:tc><w:tcPr><w:tcW w:w="4400" w:type="dxa"/><w:gridSpan w:val="2"/></w:tcPr>`+p("Test title")+`</w:tc>`) + row(cell("用例设计", `<w:vMerge w:val="restart"/>`)+cell("Purpose", "")) + row(cell("", `<w:vMerge/>`)+cell("Result", "")) + `</w:tbl>`
	drawing := `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="3600000" cy="3000000"/><a:graphic><a:blip r:embed="image"/><a:srcRect b="5000"/><a:xfrm><a:ext cx="3600000" cy="3000000"/></a:xfrm></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	section := `<w:sectPr><w:pgSz w:w="12000" w:h="16800"/><w:pgMar w:top="1000" w:bottom="1000" w:left="1000" w:right="1000"/></w:sectPr>`
	body := p("Table A") + table + p("Table B") + merged + drawing + p("Figure A") + p("7 结 论") + p("Complete conclusion paragraph.") + section
	doc := `<w:document xmlns:w="` + splitMathWordNS + `" xmlns:wp="` + figureWPNS + `" xmlns:a="` + figureANS + `" xmlns:r="` + figureRelNS + `"><w:body>` + body + `</w:body></w:document>`
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 20, 10))); err != nil {
		t.Fatal(err)
	}
	filename := writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml": doc, "word/styles.xml": "preserved style bytes", "word/media/image.png": raster.String(),
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="image" Target="media/image.png"/></Relationships>`,
	})
	root, _, err := readSplitMathElements(doc)
	if err != nil {
		t.Fatal(err)
	}
	tables := layoutQualityChildren(layoutQualityChild(root, splitMathWordNS, "body"), "tbl")
	plan := LayoutQualityPlan{Authority: "user_requested_layout_quality", SourceSHA256: strings.Repeat("a", 64), MaxGroupHeightTwips: 10000,
		Tables: []LayoutQualityTable{{Caption: "Table A", TextSHA256: layoutQualitySHA([]byte(splitMathText(tables[0]))), LayoutSHA256: layoutQualityTableSHA(tables[0]), RepeatHeader: true, KeepTailRows: 2},
			{Caption: "Table B", TextSHA256: layoutQualitySHA([]byte(splitMathText(tables[1]))), LayoutSHA256: layoutQualityTableSHA(tables[1]), KeepMergedLabel: "用例设计"}},
		Paragraphs: []LayoutQualityParagraph{{Role: "conclusion_tail", Heading: "7 结 论", TextSHA256: layoutQualitySHA([]byte("Complete conclusion paragraph.")), WidowControl: true}},
		Figures:    []LayoutQualityFigure{{Caption: "Figure A", MediaSHA256: layoutQualitySHA(raster.Bytes()), ClearBottomCrop: true, RestoreSourceAspect: true}}}
	layoutQualityBind(t, filename, &plan)
	return filename, plan
}

func layoutQualityBind(t *testing.T, filename string, plan *LayoutQualityPlan) {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	plan.DocumentSHA256 = layoutQualitySHA(data)
}

func TestLayoutQualityPreservesContentAndLimitsPaginationGroups(t *testing.T) {
	filename, plan := layoutQualityFixture(t)
	before, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string][]byte{}
	for _, name := range before.Names() {
		parts[name], _ = before.Get(name)
	}
	changes, err := ApplyLayoutQualityPlan(filename, plan)
	if err != nil || len(changes) == 0 {
		t.Fatalf("ApplyLayoutQualityPlan() = %+v, %v, want scoped changes", changes, err)
	}
	after, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	for name, original := range parts {
		current, ok := after.Get(name)
		if !ok {
			t.Fatalf("missing original member %s", name)
		}
		if name != "word/document.xml" && !bytes.Equal(original, current) {
			t.Errorf("changed protected member %s", name)
		}
	}
	updated, _ := after.Get("word/document.xml")
	got := string(updated)
	if strings.Count(got, `<w:tblHeader/>`) != 1 || strings.Count(got, `<w:cantSplit/>`) != 5 || strings.Count(got, `<w:keepNext/>`) != 6 || !strings.Contains(got, `<w:widowControl/>`) {
		t.Errorf("scoped pagination guards not written as expected: %s", got)
	}
	if !strings.Contains(got, `<a:srcRect b="0"/>`) || strings.Count(got, `cy="1800000"`) != 2 {
		t.Errorf("figure presentation = %s, want full source and native aspect", got)
	}
	a, _, err := readSplitMathElements(string(parts["word/document.xml"]))
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := readSplitMathElements(got)
	if err != nil {
		t.Fatal(err)
	}
	if splitMathText(a) != splitMathText(b) {
		t.Error("student text changed")
	}
	for i, original := range layoutQualityChildren(layoutQualityChild(a, splitMathWordNS, "body"), "tbl") {
		current := layoutQualityChildren(layoutQualityChild(b, splitMathWordNS, "body"), "tbl")[i]
		if layoutQualityTableSHA(original) != layoutQualityTableSHA(current) {
			t.Errorf("table %d topology changed", i)
		}
	}
	layoutQualityBind(t, filename, &plan)
	stable, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 0 {
		t.Fatalf("idempotent call = %+v, %v", changes, err)
	}
	current, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stable, current) {
		t.Error("idempotent call rewrote package")
	}
}

func TestLayoutQualityRejectsUnsafePlansAtomically(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*LayoutQualityPlan)
	}{
		{"stale document", func(p *LayoutQualityPlan) { p.DocumentSHA256 = strings.Repeat("b", 64) }},
		{"missing source", func(p *LayoutQualityPlan) { p.SourceSHA256 = "" }},
		{"invented school authority", func(p *LayoutQualityPlan) { p.Authority = "school_official" }},
		{"changed cell topology", func(p *LayoutQualityPlan) { p.Tables[1].LayoutSHA256 = strings.Repeat("b", 64) }},
		{"missing caption", func(p *LayoutQualityPlan) { p.Tables[1].Caption = "Absent" }},
		{"oversized group", func(p *LayoutQualityPlan) { p.MaxGroupHeightTwips = 1000 }},
		{"invalid page bound", func(p *LayoutQualityPlan) { p.MaxGroupHeightTwips = 20000 }},
		{"wrong paragraph role", func(p *LayoutQualityPlan) { p.Paragraphs[0].Role = "body" }},
		{"stale media", func(p *LayoutQualityPlan) { p.Figures[0].MediaSHA256 = strings.Repeat("b", 64) }},
		{"overlapping table request", func(p *LayoutQualityPlan) { p.Tables = append(p.Tables, p.Tables[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename, plan := layoutQualityFixture(t)
			tc.change(&plan)
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Fatal("unsafe plan accepted")
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Error("rejected plan partially changed package")
			}
		})
	}
}

func TestLayoutQualityRejectsNestedAndLargeCodeTables(t *testing.T) {
	for _, replacement := range []string{`<w:tbl><w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`, `<w:p><w:r><w:t>` + strings.Repeat("code() { value++; } ", 300) + `</w:t></w:r></w:p>`} {
		filename, plan := layoutQualityFixture(t)
		pkg, err := ooxmlpkg.Open(filename)
		if err != nil {
			t.Fatal(err)
		}
		doc, _ := pkg.Get("word/document.xml")
		changed := strings.Replace(string(doc), `<w:t>Last</w:t>`, `<w:t>Last</w:t>`+replacement, 1)
		if err := pkg.Set("word/document.xml", []byte(changed)); err != nil {
			t.Fatal(err)
		}
		if err := pkg.Write(filename); err != nil {
			t.Fatal(err)
		}
		root, _, err := readSplitMathElements(changed)
		if err != nil {
			t.Fatal(err)
		}
		table := layoutQualityChildren(layoutQualityChild(root, splitMathWordNS, "body"), "tbl")[0]
		plan.Tables[0].TextSHA256 = layoutQualitySHA([]byte(splitMathText(table)))
		plan.Tables[0].LayoutSHA256 = layoutQualityTableSHA(table)
		layoutQualityBind(t, filename, &plan)
		before, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
			t.Fatal("nested/large code table accepted")
		}
		after, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Error("unsupported table modified")
		}
	}
}

func TestLayoutQualityRejectsCollidingRowPropertyInsertions(t *testing.T) {
	filename, plan := layoutQualityFixture(t)
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing fixture document")
	}
	root, _, err := readSplitMathElements(string(document))
	if err != nil {
		t.Fatal(err)
	}
	body := layoutQualityChild(root, splitMathWordNS, "body")
	table := layoutQualityChildren(body, "tbl")[1]
	row := layoutQualityChildren(table, "tr")[0]
	properties := layoutQualityChild(row, splitMathWordNS, "trPr")
	changed := string(document[:properties.start]) + string(document[properties.end:])
	if err := pkg.Set("word/document.xml", []byte(changed)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(filename); err != nil {
		t.Fatal(err)
	}
	root, _, err = readSplitMathElements(changed)
	if err != nil {
		t.Fatal(err)
	}
	table = layoutQualityChildren(layoutQualityChild(root, splitMathWordNS, "body"), "tbl")[1]
	plan.Tables[1].RepeatHeader = true
	plan.Tables[1].LayoutSHA256 = layoutQualityTableSHA(table)
	layoutQualityBind(t, filename, &plan)
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
		t.Fatal("colliding header/cantSplit insertions accepted on a row without trPr")
	}
	after, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("rejected insertion collision changed the package")
	}
}

func TestLayoutQualityCurrentSHACheckRejectsChangedInput(t *testing.T) {
	filename, plan := layoutQualityFixture(t)
	if err := layoutQualityCheckCurrentSHA(filename, plan.DocumentSHA256); err != nil {
		t.Fatalf("unchanged candidate rejected: %v", err)
	}
	const externalChange = "candidate changed after initial validation"
	if err := os.WriteFile(filename, []byte(externalChange), 0600); err != nil {
		t.Fatal(err)
	}
	if err := layoutQualityCheckCurrentSHA(filename, plan.DocumentSHA256); err == nil {
		t.Fatal("commit guard accepted a changed candidate")
	}
	current, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if string(current) != externalChange {
		t.Error("commit guard overwrote the external change")
	}
}
