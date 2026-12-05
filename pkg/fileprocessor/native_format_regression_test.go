package fileprocessor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/schema/soo/ofc/sharedTypes"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTemplateLoaderReadsReplacedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "template.docx")
	loader := NewTemplateFormatLoader(NewEnhancedProcessor())
	for _, size := range []uint64{24, 28} {
		doc := document.New()
		run := doc.AddParagraph().AddRun()
		run.AddText("1 绪论")
		run.Properties()
		run.X().RPr.Sz = wml.NewCT_HpsMeasure()
		run.X().RPr.Sz.ValAttr.ST_UnsignedDecimalNumber = &size
		if err := doc.SaveToFile(path); err != nil {
			t.Fatal(err)
		}
		specs, err := loader.LoadSampledFromFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if specs["heading_1"].FontSizeHalfPt != size {
			t.Fatalf("expected current size %d, got %+v", size, specs)
		}
	}
}

func TestFirstLineNativeUnits(t *testing.T) {
	for _, tc := range []struct {
		name             string
		expected, actual ParagraphFormatSpec
		mismatch         bool
	}{
		{"character_precedence", ParagraphFormatSpec{FirstLineChars: 200, FirstLineCharsSet: true, FirstLineIndent: 480}, ParagraphFormatSpec{FirstLineChars: 200, FirstLineCharsSet: true, FirstLineIndent: 240}, false},
		{"character_overrides_twips", ParagraphFormatSpec{FirstLineIndent: 480}, ParagraphFormatSpec{FirstLineIndent: 480, FirstLineChars: 100, FirstLineCharsSet: true}, true},
		{"missing_explicit_zero", ParagraphFormatSpec{FirstLineCharsSet: true}, ParagraphFormatSpec{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, compare := range []func(ParagraphFormatSpec, ParagraphFormatSpec) []SpecDiff{DiffSpec, DiffSpecExact} {
				if diffs := compare(tc.expected, tc.actual); (len(diffs) > 0) != tc.mismatch {
					t.Fatalf("unexpected differences: %+v", diffs)
				}
			}
		})
	}
}

func TestOfficialTemplateFinalVerification(t *testing.T) {
	dir := os.Getenv("PAPER_OFFICIAL_TEMPLATE_DIR")
	if dir == "" {
		t.Skip("set PAPER_OFFICIAL_TEMPLATE_DIR; first run internal/eval TestOfficialTemplateBodyRepair")
	}
	for _, name := range []string{"sicnu-self-study-2026", "cqwu-electrical-2024"} {
		t.Run(name, func(t *testing.T) {
			processor := NewEnhancedProcessor()
			template := filepath.Join(dir, name+".docx")
			input := filepath.Join(dir, name+"-probe-input.docx")
			processor.SetTemplatePath(template)
			output, err := processor.ApplyCorrectionsV2(context.Background(), input, []map[string]interface{}{{"template_path": template}})
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyDOCXContentPreserved(processor, mustCaptureDOCXContent(t, processor, input), output); err != nil {
				t.Fatal(err)
			}
			diffs, err := processor.countTemplateSpecDiffs(output, template, nil)
			if err != nil {
				t.Fatal(err)
			}
			if diffs != 0 {
				t.Fatalf("final verification has %d differences", diffs)
			}
			t.Logf("final template differences: %d; content preserved", diffs)
		})
	}
}

func TestNativeTemplateFormatRoundTrip(t *testing.T) {
	for _, chars := range []string{"200", "0"} {
		t.Run(chars, func(t *testing.T) {
			spec, ok := styleRuleToFormatSpec(templateprofile.StyleRule{
				FontSizeHalfPt: "24", FirstLineChars: chars, BoldSet: true,
			})
			if !ok {
				t.Fatal("template spec rejected")
			}
			doc := document.New()
			para := doc.AddParagraph()
			run := para.AddRun()
			run.AddText("保留这段正文")
			run.Properties()
			off := false
			run.X().RPr.B = &wml.CT_OnOff{ValAttr: &sharedTypes.ST_OnOff{Bool: &off}}
			para.Properties()
			wrong := int64(100)
			para.X().PPr.Ind = wml.NewCT_Ind()
			para.X().PPr.Ind.FirstLineCharsAttr = &wrong
			if diffs := DiffSpecExact(spec, extractParaFormatSpec(para)); len(diffs) == 0 {
				t.Fatal("wrong character indent passed verification")
			}
			NewAIFormatApplier(nil).ApplySpecToPara(para, spec)
			path := t.TempDir() + "/repaired.docx"
			if err := doc.SaveToFile(path); err != nil {
				t.Fatal(err)
			}
			saved, err := document.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			actual := extractParaFormatSpec(saved.Paragraphs()[0])
			if diffs := DiffSpecExact(spec, actual); len(diffs) != 0 {
				t.Fatalf("saved repair differs: %+v", diffs)
			}
			ind := saved.Paragraphs()[0].X().PPr.Ind
			want := int64(200)
			if chars == "0" {
				want = 0
			}
			if ind.FirstLineCharsAttr == nil || *ind.FirstLineCharsAttr != want {
				t.Fatalf("native character indent not repaired: %+v", ind)
			}
			if actual.Bold || !actual.BoldSet {
				t.Fatalf("explicit bold off was lost: %+v", actual)
			}
			if saved.Paragraphs()[0].Runs()[0].Text() != "保留这段正文" {
				t.Fatal("text changed")
			}
		})
	}
}
