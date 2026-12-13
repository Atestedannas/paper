package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestComputeFirstLineTwips_DynamicByFontSizeAndChars(t *testing.T) {
	if got := computeFirstLineTwips("200", "24"); got != 480 {
		t.Fatalf("2 chars @12pt(sz=24) = %d, want 480", got)
	}
	if got := computeFirstLineTwips("200", "21"); got != 420 {
		t.Fatalf("2 chars @10.5pt(sz=21) = %d, want 420", got)
	}
	if got := computeFirstLineTwips("200", "28"); got != 560 {
		t.Fatalf("2 chars @14pt(sz=28) = %d, want 560", got)
	}
	if got := computeFirstLineTwips("", "24"); got != 480 {
		t.Fatalf("invalid fallback = %d, want 480", got)
	}

	styleXML := buildNamedParagraphStyleXML("TestPara", "TestPara", templateprofile.StyleRule{
		FontSizeHalfPt: "21",
		FirstLineChars: "200",
	}, -1)
	if !strings.Contains(styleXML, `w:firstLineChars="200" w:firstLine="420"`) {
		t.Fatalf("expected dynamic firstLine=420 for 10.5pt font, got: %s", styleXML)
	}
}

func TestApplyThreeLineBorders_UnifiedFallbackAndProfileOverride(t *testing.T) {
	tbl := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>H</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>D</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	doc := `<w:body>` + tbl + `</w:body>`

	updatedDefault, count := applyTableRulesToDocumentXML(doc, &templateprofile.Profile{
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
	})
	if count != 1 || !strings.Contains(updatedDefault, `w:sz="8"`) {
		t.Fatalf("expected default 1pt(sz=8) header line, count=%d xml=%s", count, updatedDefault)
	}

	updatedCustom, _ := applyTableRulesToDocumentXML(doc, &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			TableStyle:                "three-line",
			TableTopBorderEighthPt:    12,
			TableHeaderBorderEighthPt: 6,
			TableBottomBorderEighthPt: 12,
		},
	})
	if !strings.Contains(updatedCustom, `w:sz="6"`) {
		t.Fatalf("expected template override sz=6, got: %s", updatedCustom)
	}
}
