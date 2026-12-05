package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// Expected decisions and output properties are fixed by the fixture author,
// not computed by the resolver being tested. Review cases remain in the total.
func TestFormattingAccuracyCorpus(t *testing.T) {
	cases := []struct {
		name, properties, runs string
		conflict, apply        bool
	}{
		{name: "ordinary_body", runs: `<w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>普通正文</w:t></w:r>`, apply: true},
		{name: "uniform_wrong_bold", runs: `<w:r><w:rPr><w:b/></w:rPr><w:t>全部错误加粗的正文</w:t></w:r>`, apply: true},
		{name: "local_bold", runs: `<w:r><w:t>普通内容</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>强调</w:t></w:r>`},
		{name: "local_italic", runs: `<w:r><w:t>普通内容</w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>强调</w:t></w:r>`},
		{name: "local_font", runs: `<w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t>正文</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>强调</w:t></w:r>`},
		{name: "missing_style", properties: `<w:pPr><w:pStyle w:val="Missing"/></w:pPr>`, runs: `<w:r><w:t>正文</w:t></w:r>`},
		{name: "template_conflict", conflict: true, runs: `<w:r><w:t>正文</w:t></w:r>`},
	}
	correct, wrong, applied, reviewed := 0, 0, 0, 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<w:p w14:paraId="ABC123">` + tc.properties + tc.runs + `</w:p>`
			path := writeCQRWSTDocx(t, raw)
			observations, err := templateprofile.ResolveDocumentEffectiveStyles(path)
			if err != nil {
				t.Fatal(err)
			}
			observed := observations[0]
			assignments := roleclassify.Freeze([]paperast.Node{{NodeID: "p:ABC123", NodeType: "paragraph", SemanticRole: "body_paragraph", SectionID: "body", Confidence: 1, EffectiveStyle: &observed}})
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
				FontEastAsia: "宋体", FontSizeHalfPt: "24", BoldSet: true, ItalicSet: true, ReviewRequired: tc.conflict,
			}}}
			plan := BuildRoleFormatPlan(profile, assignments)
			if len(plan) != 1 {
				t.Fatalf("BuildRoleFormatPlan(%s) length=%d, want 1", tc.name, len(plan))
			}
			if plan[0].Apply {
				applied++
			} else {
				reviewed++
			}
			if plan[0].Apply != tc.apply {
				wrong++
				t.Fatalf("BuildRoleFormatPlan(%s).Apply=%t, want %t; reason=%s", tc.name, plan[0].Apply, tc.apply, plan[0].Reason)
			}
			doc := readCQRWSTDocumentXML(t, path)
			output, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
			if !tc.apply {
				if output != doc || plan[0].Reason == "" {
					wrong++
					t.Fatalf("review case %s changed original XML or omitted reason", tc.name)
				}
			} else {
				for _, expected := range []string{`w:eastAsia="宋体"`, `<w:sz w:val="24"`, `<w:b w:val="false"`} {
					if !strings.Contains(output, expected) {
						wrong++
						t.Fatalf("output(%s) missing independently specified %s: %s", tc.name, expected, output)
					}
				}
			}
			correct++
		})
	}
	t.Logf("fixture outcomes: total=%d correct=%d wrong=%d auto_applied=%d review=%d (review included in total; not a production accuracy estimate)", len(cases), correct, wrong, applied, reviewed)
}
