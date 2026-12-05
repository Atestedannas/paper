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

func layoutQualityInlineFixture(t *testing.T) (string, LayoutQualityPlan) {
	t.Helper()
	filename, plan := layoutQualityFixture(t)
	plan.Tables, plan.Paragraphs = nil, nil
	plan.Figures[0].ClearBottomCrop, plan.Figures[0].RestoreSourceAspect, plan.Figures[0].KeepWithCaption = false, false, true
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	styles := `<w:styles xmlns:w="` + splitMathWordNS + `"><w:style w:type="paragraph" w:styleId="Normal" w:default="1"><w:pPr><w:keepNext w:val="0"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="SimSun"/><w:sz w:val="24"/></w:rPr></w:style></w:styles>`
	if err := pkg.Set("word/styles.xml", []byte(styles)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(filename); err != nil {
		t.Fatal(err)
	}
	layoutQualityBind(t, filename, &plan)
	return filename, plan
}

func TestLayoutQualityInlineCaptionKeepsOnlyBoundPair(t *testing.T) {
	filename, plan := layoutQualityInlineFixture(t)
	before, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := ApplyLayoutQualityPlan(filename, plan)
	if err != nil || len(changes) != 1 || changes[0].Property != "keep_with_caption" || changes[0].Count != 2 {
		t.Fatalf("ApplyLayoutQualityPlan(inline pair) = %v, %v, want two scoped paragraph properties", changes, err)
	}
	after, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range before.Names() {
		original, _ := before.Get(name)
		current, ok := after.Get(name)
		if !ok || name != "word/document.xml" && !bytes.Equal(original, current) {
			t.Errorf("ApplyLayoutQualityPlan(inline pair) part %s preserved = %t, want true", name, ok && bytes.Equal(original, current))
		}
	}
	original, _ := before.Get("word/document.xml")
	current, _ := after.Get("word/document.xml")
	want := strings.Replace(string(original), `<w:p><w:r><w:drawing>`, `<w:p><w:pPr><w:keepNext/></w:pPr><w:r><w:drawing>`, 1)
	want = strings.Replace(want, `<w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t>Figure A`, `<w:p><w:pPr><w:keepNext w:val="0"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t>Figure A`, 1)
	if string(current) != want {
		t.Errorf("ApplyLayoutQualityPlan(inline pair) document = %s, want only image/caption keepNext edits %s", current, want)
	}
	layoutQualityBind(t, filename, &plan)
	stable, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	changes, err = ApplyLayoutQualityPlan(filename, plan)
	if err != nil || len(changes) != 0 {
		t.Errorf("ApplyLayoutQualityPlan(rebound inline pair) = %v, %v, want no changes/nil", changes, err)
	}
	currentPackage, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stable, currentPackage) {
		t.Error("ApplyLayoutQualityPlan(rebound inline pair) rewrote package, want byte-identical no-op")
	}
}

func TestLayoutQualityInlineCaptionRejectsUnsafePairsAtomically(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement string
	}{
		{name: "floating drawing", old: "wp:inline", replacement: "wp:anchor"},
		{name: "oversized height", old: `cy="3000000"`, replacement: `cy="9000000"`},
		{name: "height rounding overflow", old: `cy="3000000"`, replacement: `cy="9223372036854775807"`},
		{name: "oversized width", old: `cx="3600000"`, replacement: `cx="9000000"`},
		{name: "duplicate caption", old: `<w:t>7 结 论</w:t>`, replacement: `<w:t>Figure A</w:t>`},
		{name: "permission range", old: `<w:p><w:r><w:drawing>`, replacement: `<w:permStart w:id="4"/><w:p><w:r><w:drawing>`},
		{name: "caption field", old: `<w:t>Figure A</w:t>`, replacement: `<w:fldChar w:fldCharType="begin"/><w:t>Figure A</w:t><w:fldChar w:fldCharType="end"/>`},
		{name: "second drawing", old: `</wp:inline>`, replacement: `</wp:inline><wp:inline/>`},
		{name: "mixed picture text", old: `<w:drawing>`, replacement: `<w:t>additional text</w:t><w:drawing>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename, plan := layoutQualityInlineFixture(t)
			pkg, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			document, _ := pkg.Get("word/document.xml")
			if err := pkg.Set("word/document.xml", []byte(strings.ReplaceAll(string(document), tc.old, tc.replacement))); err != nil {
				t.Fatal(err)
			}
			if err := pkg.Write(filename); err != nil {
				t.Fatal(err)
			}
			layoutQualityBind(t, filename, &plan)
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%s) = %v, nil, want rejection", tc.name, changes)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%s) changed rejected package, want byte-identical", tc.name)
			}
		})
	}
}

func TestLayoutQualityInlineCaptionRejectsMixedPresentation(t *testing.T) {
	filename, plan := layoutQualityInlineFixture(t)
	plan.Figures[0].ClearBottomCrop = true
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
		t.Errorf("ApplyLayoutQualityPlan(mixed pagination/crop) = %v, nil, want rejection", changes)
	}
}

func layoutQualityInlinePrefix(t *testing.T, prefix string) (string, LayoutQualityPlan) {
	t.Helper()
	filename, plan := layoutQualityInlineFixture(t)
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	document, _ := pkg.Get("word/document.xml")
	if err := pkg.Set("word/document.xml", []byte(strings.Replace(string(document), `<w:p><w:r><w:drawing>`, prefix+`<w:p><w:r><w:drawing>`, 1))); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(filename); err != nil {
		t.Fatal(err)
	}
	layoutQualityBind(t, filename, &plan)
	return filename, plan
}

func TestLayoutQualityInlineCaptionRejectsCombinedFlowOverflow(t *testing.T) {
	filename, plan := layoutQualityInlinePrefix(t, `<w:p><w:pPr><w:spacing w:line="8000" w:lineRule="exact"/></w:pPr><w:r><w:t>Prefix</w:t></w:r></w:p>`)
	plan.FlowParagraphs = []LayoutQualityFlowParagraph{{Role: "body_label", ContextHeading: "Prefix", TextSHA256: layoutQualitySHA([]byte("Prefix")), KeepNext: true}}
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
		t.Errorf("ApplyLayoutQualityPlan(combined flow/figure overflow) = %v, nil, want rejection", changes)
	}
	after, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("ApplyLayoutQualityPlan(combined flow/figure overflow) changed rejected package, want byte-identical")
	}
}

func TestLayoutQualityInlineCaptionCountsPrefixAcrossBodyBookmarks(t *testing.T) {
	filename, plan := layoutQualityInlinePrefix(t, `<w:p><w:pPr><w:keepNext/><w:spacing w:line="8000" w:lineRule="exact"/></w:pPr><w:r><w:t>Prefix</w:t></w:r></w:p><w:bookmarkStart w:id="44" w:name="ordinary"/><w:bookmarkEnd w:id="44"/>`)
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
		t.Errorf("ApplyLayoutQualityPlan(bookmark-separated incoming overflow) = %v, nil, want rejection", changes)
	}
}

func TestLayoutQualityInlineCaptionRejectsFitRequiringIndentChange(t *testing.T) {
	filename, plan := layoutQualityInlinePrefix(t, "")
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	document, _ := pkg.Get("word/document.xml")
	changed := strings.Replace(string(document), `<w:p><w:r><w:drawing>`, `<w:p><w:pPr><w:ind w:hanging="1000"/></w:pPr><w:r><w:drawing>`, 1)
	if err := pkg.Set("word/document.xml", []byte(changed)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(filename); err != nil {
		t.Fatal(err)
	}
	layoutQualityBind(t, filename, &plan)
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
		t.Errorf("ApplyLayoutQualityPlan(fit requiring hanging-indent correction) = %v, nil, want rejection", changes)
	}
}

func TestLayoutQualityInlineCaptionLuV3Preflight(t *testing.T) {
	source := os.Getenv("PAPER_LAYOUT_INLINE_LU_V3")
	if source == "" {
		t.Skip("set PAPER_LAYOUT_INLINE_LU_V3 to inspect a copied Lu V3 candidate")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	request, err := os.ReadFile(os.Getenv("PAPER_LAYOUT_INLINE_LU_REQUEST"))
	if err != nil {
		t.Fatal(err)
	}
	var remediation struct {
		LayoutQuality LayoutQualityPlan `json:"layout_quality"`
	}
	if err := json.Unmarshal(request, &remediation); err != nil {
		t.Fatal(err)
	}
	plan := remediation.LayoutQuality
	plan.Tables, plan.Paragraphs, plan.FlowParagraphs, plan.SectionBlankTails = nil, nil, nil, nil
	for _, target := range plan.Figures {
		t.Run(target.Caption, func(t *testing.T) {
			selected := plan
			selected.Figures = []LayoutQualityFigure{target}
			filename := filepath.Join(t.TempDir(), "lu-v3-inline-caption.docx")
			if err := os.WriteFile(filename, data, 0600); err != nil {
				t.Fatal(err)
			}
			layoutQualityBind(t, filename, &selected)
			if changes, err := ApplyLayoutQualityPlan(filename, selected); err != nil {
				t.Errorf("ApplyLayoutQualityPlan(copied Lu V3, %s) = %v, %v, want bounded figure pagination", target.Caption, changes, err)
			} else {
				t.Logf("ApplyLayoutQualityPlan(copied Lu V3, %s) = %v", target.Caption, changes)
			}
		})
	}
}
