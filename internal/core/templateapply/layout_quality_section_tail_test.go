package templateapply

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func layoutQualitySectionTailFixture(t *testing.T, tail string) (string, LayoutQualityPlan, string) {
	t.Helper()
	caption := `<w:p><w:r><w:t>Table target</w:t></w:r></w:p>`
	table := `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Cell data</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	following := `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>4 Next chapter</w:t></w:r></w:p>`
	body := caption + table + tail + following
	filename, plan := layoutQualityFlowFixture(t, body)
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := pkg.Set("word/styles.xml", []byte(`<w:styles xmlns:w="`+splitMathWordNS+`"/>`)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(filename); err != nil {
		t.Fatal(err)
	}
	layoutQualityBind(t, filename, &plan)
	plan.SectionBlankTails = []LayoutQualitySectionBlankTail{{AfterTableCaption: "Table target", TableTextSHA256: layoutQualitySHA([]byte("Cell data")), NextHeading: "4 Next chapter", EmptyParagraphCount: 2}}
	return filename, plan, body
}

func TestLayoutQualitySectionTailRealLuPreflight(t *testing.T) {
	if os.Getenv("PAPER_LAYOUT_SECTION_TAIL_PREFLIGHT") != "1" {
		t.Skip("requires sealed local Lu V3 pilot artifact and V4 plan")
	}
	root := filepath.Join("..", "..", "..", "output", "layout-closure-20261116")
	requestData, err := os.ReadFile(filepath.Join(root, "lu-remediation-v4.json"))
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Plan LayoutQualityPlan `json:"layout_quality"`
	}
	if err := json.Unmarshal(requestData, &request); err != nil {
		t.Fatal(err)
	}
	request.Plan.Tables, request.Plan.FlowParagraphs, request.Plan.Paragraphs, request.Plan.Figures = nil, nil, nil, nil
	input := filepath.Join(root, "lu-final-v3-20261118", "inplace", "final.docx")
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "derived-lu-tail.docx")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	request.Plan.DocumentSHA256 = layoutQualitySHA(data)
	beforePackage, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	beforeDocument, _ := beforePackage.Get("word/document.xml")
	changes, err := ApplyLayoutQualityPlan(filename, request.Plan)
	if err != nil || len(changes) != 1 || changes[0].Count != 2 {
		t.Fatalf("ApplyLayoutQualityPlan(copied real Lu V3, V4 section tail only) = %v, %v, want one record/count2/nil", changes, err)
	}
	afterPackage, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	afterDocument, _ := afterPackage.Get("word/document.xml")
	_, beforeNodes, err := readSplitMathElements(string(beforeDocument))
	if err != nil {
		t.Fatal(err)
	}
	_, afterNodes, err := readSplitMathElements(string(afterDocument))
	if err != nil {
		t.Fatal(err)
	}
	beforeParagraphs := map[string]string{}
	for _, node := range beforeNodes {
		id := node.attr(splitMathIDNS, "paraId")
		if id == "2202D4F8" || id == "61B0F2F3" {
			beforeParagraphs[id] = string(beforeDocument)[node.start:node.end]
		}
	}
	restored, count := string(afterDocument), 0
	for _, node := range afterNodes {
		if original, found := beforeParagraphs[node.attr(splitMathIDNS, "paraId")]; found {
			spacing := layoutQualityChild(layoutQualityChild(node, splitMathWordNS, "pPr"), splitMathWordNS, "spacing")
			if spacing == nil || spacing.attr(splitMathWordNS, "line") != "20" || spacing.attr(splitMathWordNS, "lineRule") != "exact" {
				t.Errorf("ApplyLayoutQualityPlan(real Lu blank %s) spacing = %v, want line20/exact", node.attr(splitMathIDNS, "paraId"), spacing)
			}
			restored = strings.Replace(restored, string(afterDocument)[node.start:node.end], original, 1)
			count++
		}
	}
	if count != 2 || restored != string(beforeDocument) {
		t.Errorf("ApplyLayoutQualityPlan(real Lu V3 tail) changed %d selected paragraphs or other document bytes, want exactly two selected paragraphs", count)
	}
	for _, name := range beforePackage.Names() {
		if name == "word/document.xml" {
			continue
		}
		before, _ := beforePackage.Get(name)
		after, found := afterPackage.Get(name)
		if !found || !bytes.Equal(before, after) {
			t.Errorf("ApplyLayoutQualityPlan(real Lu section tail) changed package part %s", name)
		}
	}
	sourceAfter, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, sourceAfter) {
		t.Error("ApplyLayoutQualityPlan(copied real Lu V3 tail) changed sealed input")
	}
	t.Logf("real Lu copied V3 preflight: 2 existing blank paragraphs line20/exact; all remaining document bytes and sealed V3 input unchanged")
}

func TestLayoutQualitySectionTailRejectsUnsafeRequestsAtomically(t *testing.T) {
	blank := `<w:p><w:pPr><w:spacing w:line="400"/></w:pPr></w:p>`
	ending := `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`
	for _, tc := range []struct {
		name, old, replacement string
		count                  int
	}{
		{name: "nonempty tail", old: blank, replacement: `<w:p><w:r><w:t>Signature date</w:t></w:r></w:p>`},
		{name: "inline tab", old: blank, replacement: `<w:p><w:r><w:tab/></w:r></w:p>`},
		{name: "line break", old: blank, replacement: `<w:p><w:r><w:br/></w:r></w:p>`},
		{name: "drawing", old: blank, replacement: `<w:p><w:r><w:drawing/></w:r></w:p>`},
		{name: "bookmark", old: blank, replacement: `<w:p><w:bookmarkStart w:id="1" w:name="signature"/><w:bookmarkEnd w:id="1"/></w:p>`},
		{name: "field", old: blank, replacement: `<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:fldChar w:fldCharType="end"/></w:r></w:p>`},
		{name: "point comment", old: blank, replacement: `<w:p><w:r><w:commentReference w:id="1"/></w:r></w:p>`},
		{name: "permission range", old: blank, replacement: `<w:permStart w:id="1"/>` + blank + `<w:permEnd w:id="1"/>`},
		{name: "underline", old: blank, replacement: `<w:p><w:pPr><w:rPr><w:u w:val="single"/></w:rPr></w:pPr></w:p>`},
		{name: "paragraph border", old: blank, replacement: `<w:p><w:pPr><w:pBdr><w:bottom w:val="single"/></w:pBdr></w:pPr></w:p>`},
		{name: "visible numbering", old: blank, replacement: `<w:p><w:pPr><w:numPr><w:numId w:val="9"/></w:numPr></w:pPr></w:p>`},
		{name: "odd section", old: `w:val="nextPage"`, replacement: `w:val="oddPage"`},
		{name: "even section", old: `w:val="nextPage"`, replacement: `w:val="evenPage"`},
		{name: "continuous section", old: `w:val="nextPage"`, replacement: `w:val="continuous"`},
		{name: "missing section", old: `<w:sectPr><w:type w:val="nextPage"/></w:sectPr>`},
		{name: "duplicate section", old: `<w:sectPr><w:type w:val="nextPage"/></w:sectPr>`, replacement: `<w:sectPr/><w:sectPr/>`},
		{name: "wrong count", count: 1},
		{name: "over eight paragraphs", count: 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tail := blank + ending
			if tc.old != "" {
				tail = strings.ReplaceAll(tail, tc.old, tc.replacement)
			}
			filename, plan, _ := layoutQualitySectionTailFixture(t, tail)
			if tc.count != 0 {
				plan.SectionBlankTails[0].EmptyParagraphCount = tc.count
			}
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%s section tail) = %v, nil, want rejection", tc.name, changes)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%s section tail) changed rejected package", tc.name)
			}
		})
	}
}

func TestLayoutQualitySectionTailRejectsStaleOrDuplicateSelectorsAtomically(t *testing.T) {
	tail := `<w:p/><w:p><w:pPr><w:sectPr/></w:pPr></w:p>`
	for _, name := range []string{"invalid source binding", "stale document binding", "unapproved authority", "stale table", "stale heading", "duplicate request"} {
		t.Run(name, func(t *testing.T) {
			filename, plan, _ := layoutQualitySectionTailFixture(t, tail)
			switch name {
			case "invalid source binding":
				plan.SourceSHA256 = ""
			case "stale document binding":
				plan.DocumentSHA256 = strings.Repeat("b", 64)
			case "unapproved authority":
				plan.Authority = "school_rule"
			case "stale table":
				plan.SectionBlankTails[0].TableTextSHA256 = strings.Repeat("b", 64)
			case "stale heading":
				plan.SectionBlankTails[0].NextHeading = "Other chapter"
			case "duplicate request":
				plan.SectionBlankTails = append(plan.SectionBlankTails, plan.SectionBlankTails[0])
			}
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%s section-tail selector) = %v, nil, want rejection", name, changes)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%s section-tail selector) changed rejected package", name)
			}
		})
	}
}

func TestLayoutQualitySectionTailAddsOnlyMissingSpacing(t *testing.T) {
	for _, first := range []string{`<w:p/>`, `<w:p><w:pPr/></w:p>`, `<w:p><w:pPr><w:spacing w:before="120" w:after="80"/></w:pPr></w:p>`} {
		t.Run(first, func(t *testing.T) {
			ending := `<w:p><w:pPr><w:sectPr/></w:pPr></w:p>`
			filename, plan, body := layoutQualitySectionTailFixture(t, first+ending)
			changes, err := ApplyLayoutQualityPlan(filename, plan)
			if err != nil || len(changes) != 1 || changes[0].Count != 2 {
				t.Fatalf("ApplyLayoutQualityPlan(%s, default next-page section) = %v, %v, want one record/count2/nil", first, changes, err)
			}
			pkg, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			doc, _ := pkg.Get("word/document.xml")
			wantFirst := `<w:p><w:pPr><w:spacing w:line="20" w:lineRule="exact"/></w:pPr></w:p>`
			if strings.Contains(first, `w:before="120"`) {
				wantFirst = strings.Replace(first, `w:after="80"`, `w:after="80" w:line="20" w:lineRule="exact"`, 1)
			}
			wantEnding := strings.Replace(ending, `<w:sectPr/>`, `<w:spacing w:line="20" w:lineRule="exact"/><w:sectPr/>`, 1)
			wantBody := strings.Replace(body, first+ending, wantFirst+wantEnding, 1)
			want := `<w:document xmlns:w="` + splitMathWordNS + `"><w:body>` + wantBody + `</w:body></w:document>`
			if string(doc) != want {
				t.Errorf("ApplyLayoutQualityPlan(%s, default section) document = %s, want %s", first, doc, want)
			}
		})
	}
}

func TestLayoutQualitySectionTailChangesOnlyExistingLineSpacing(t *testing.T) {
	section := `<w:sectPr><w:type w:val="nextPage"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:left="1440" w:right="1440" w:top="1440" w:bottom="1440"/></w:sectPr>`
	tail := `<w:p><w:pPr><w:tabs><w:tab w:val="left" w:pos="7130"/></w:tabs><w:spacing w:line="400" w:lineRule="exact" w:before="120"/></w:pPr></w:p><w:p><w:pPr>` + section + `</w:pPr><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t/></w:r></w:p>`
	filename, plan, body := layoutQualitySectionTailFixture(t, tail)
	changes, err := ApplyLayoutQualityPlan(filename, plan)
	if err != nil || len(changes) != 1 || changes[0].Count != 2 {
		t.Fatalf("ApplyLayoutQualityPlan(existing section blank tail) = %v, %v, want one change record/count2/nil", changes, err)
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	want := strings.Replace(body, `<w:spacing w:line="400" w:lineRule="exact" w:before="120"/>`, `<w:spacing w:line="20" w:lineRule="exact" w:before="120"/>`, 1)
	want = strings.Replace(want, `<w:pPr>`+section, `<w:pPr><w:spacing w:line="20" w:lineRule="exact"/>`+section, 1)
	if string(doc) != `<w:document xmlns:w="`+splitMathWordNS+`"><w:body>`+want+`</w:body></w:document>` {
		t.Errorf("ApplyLayoutQualityPlan(existing section blank tail) = %s, want only two line-spacing edits", doc)
	}
	layoutQualityBind(t, filename, &plan)
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 0 {
		t.Errorf("ApplyLayoutQualityPlan(rebound section blank tail) = %v, %v, want no changes/nil", changes, err)
	}
	after, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("ApplyLayoutQualityPlan(rebound section blank tail) rewrote no-op package")
	}
}
