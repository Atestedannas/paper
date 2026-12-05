package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRolePlanRestoresKeywordLabelAcrossAdjacentTextRuns(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABCD1234"><w:r><w:rPr><w:color w:val="006699"/><w:b/></w:rPr><w:t>Key</w:t></w:r><w:r><w:rPr><w:u w:val="single"/><w:b/></w:rPr><w:t>words</w:t></w:r><w:r><w:rPr><w:i/><w:b/></w:rPr><w:t xml:space="preserve">: PHP; ThinkPHP</w:t></w:r></w:p>`)
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"keywords_en":      {FontASCII: "Times New Roman", FontSizeHalfPt: "24", Bold: true, BoldSet: true},
		"keywords_en_body": {FontASCII: "Times New Roman", FontSizeHalfPt: "24", BoldSet: true},
	}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "keywords_en", Text: "Keywords: PHP; ThinkPHP", Index: 0, Trusted: true, Confidence: 1}}
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(split keyword label) = %d, %v, want 1, nil", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	runs := runPattern.FindAllString(got, -1)
	if len(runs) != 4 {
		t.Fatalf("ApplyRoleFormatPlan(split keyword label) runs = %d, want 4 with only boundary run split: %s", len(runs), got)
	}
	for i, want := range []string{"Key", "words", ":", " PHP; ThinkPHP"} {
		if text := extractParagraphText(runs[i]); text != want {
			t.Errorf("ApplyRoleFormatPlan(split keyword label) run %d text = %q, want %q", i, text, want)
		}
		wantBold := i < 3
		gotBold := strings.Contains(runs[i], `<w:b/>`) || strings.Contains(runs[i], `<w:b w:val="true"/>`)
		if gotBold != wantBold || !wantBold && !strings.Contains(runs[i], `<w:b w:val="false"/>`) {
			t.Errorf("ApplyRoleFormatPlan(split keyword label) run %d = %s, want bold=%t", i, runs[i], wantBold)
		}
	}
	if !strings.Contains(runs[0], `<w:color w:val="006699"/>`) || !strings.Contains(runs[1], `<w:u w:val="single"/>`) || !strings.Contains(runs[2], `<w:i/>`) || !strings.Contains(runs[3], `<w:i/>`) {
		t.Errorf("ApplyRoleFormatPlan(split keyword label) lost original color, underline or italic: %s", got)
	}
	if text := paragraphPlainText(got); text != "Keywords: PHP; ThinkPHP" {
		t.Errorf("ApplyRoleFormatPlan(split keyword label) text = %q, want original text", text)
	}
	if changed, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 0 {
		t.Errorf("CheckRoleFormatPlan(split keyword label) = %d, %v, want 0, nil", changed, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(split keyword label) = %v, %v, want no issues", issues, err)
	}
}

func TestInlineLabelDoesNotCrossSemanticBoundaries(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"keywords_en": {Bold: true, BoldSet: true}}}
	for _, boundary := range []struct{ before, after string }{
		{before: `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`, after: `<w:r><w:fldChar w:fldCharType="end"/></w:r>`},
		{before: `<w:r><w:drawing/></w:r>`},
		{before: `<w:bookmarkStart w:id="9" w:name="between"/>`, after: `<w:bookmarkEnd w:id="9"/>`},
		{before: `<w:hyperlink w:anchor="x">`, after: `</w:hyperlink>`},
	} {
		paragraph := `<w:p><w:r><w:t>Key</w:t></w:r>` + boundary.before + `<w:r><w:t>words:</w:t></w:r>` + boundary.after + `<w:r><w:t> body</w:t></w:r></w:p>`
		if got := applyInlineLabel(paragraph, profile, "keywords_en", "Keywords:"); got != paragraph {
			t.Errorf("applyInlineLabel(boundary %s) = %s, want original paragraph", boundary.before, got)
		}
	}
	paragraph := `<w:p><w:r><w:t>body first. </w:t></w:r><w:r><w:t>Keywords: ordinary prose</w:t></w:r></w:p>`
	if got := applyInlineLabel(paragraph, profile, "keywords_en", "Keywords:"); got != paragraph {
		t.Errorf("applyInlineLabel(non-prefix label) = %s, want original prose", got)
	}
	for _, run := range []string{
		`<w:r><w:t>Key</w:t><w:t>words:</w:t></w:r>`,
		`<w:r><w:t>Key</w:t><w:tab/><w:t>words:</w:t></w:r>`,
		`<w:r><w:t>Key</w:t><w:br/><w:t>words:</w:t></w:r>`,
		`<w:r><w:rPr><w:rPrChange w:id="1"><w:rPr><w:b/></w:rPr></w:rPrChange></w:rPr><w:t>Keywords:</w:t></w:r>`,
	} {
		paragraph := `<w:p>` + run + `<w:r><w:t> body</w:t></w:r></w:p>`
		if got := applyInlineLabel(paragraph, profile, "keywords_en", "Keywords:"); got != paragraph {
			t.Errorf("applyInlineLabel(mixed run %s) = %s, want original paragraph", run, got)
		}
	}
}

func TestInlineLabelPreservesSemanticBodyAfterCompletedPrefix(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"keywords_en": {Bold: true, BoldSet: true}}}
	const tail = `<w:r><w:t xml:space="preserve"> body </w:t></w:r><w:fldSimple w:instr="REF x"><w:r><w:t>reference</w:t></w:r></w:fldSimple><w:r><w:drawing/></w:r><w:hyperlink w:anchor="x"><w:r><w:rPr><w:i/></w:rPr><w:t>linked</w:t></w:r></w:hyperlink>`
	paragraph := `<w:p><w:r><w:t>Key</w:t></w:r><w:r><w:t>words:</w:t></w:r>` + tail + `</w:p>`
	got := applyInlineLabel(paragraph, profile, "keywords_en", "Keywords:")
	if got == paragraph || !strings.HasSuffix(got, tail+`</w:p>`) {
		t.Errorf("applyInlineLabel(semantic body) = %s, want styled prefix and unchanged body XML", got)
	}
	if again := applyInlineLabel(got, profile, "keywords_en", "Keywords:"); again != got {
		t.Errorf("applyInlineLabel(second semantic-body pass) = %s, want stable result", again)
	}
}

func TestInlineLabelPreservesBookmarkAroundCompleteLabel(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"keywords_cn": {Bold: true, BoldSet: true}}}
	paragraph := `<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:bookmarkStart w:id="9" w:name="label"/><w:r><w:t>关键词：</w:t></w:r><w:bookmarkEnd w:id="9"/><w:r><w:t>正文</w:t></w:r></w:p>`
	got := applyInlineLabel(paragraph, profile, "keywords_cn", "关键词：")
	if got == paragraph || !strings.Contains(got, `<w:bookmarkStart w:id="9" w:name="label"/>`) || !strings.Contains(got, `<w:bookmarkEnd w:id="9"/>`) {
		t.Errorf("applyInlineLabel(bookmarked complete label) = %s, want styled label and original range", got)
	}
	runs := runPattern.FindAllString(got, -1)
	if len(runs) != 2 || !strings.Contains(runs[0], `<w:b/>`) || strings.Contains(runs[1], `<w:b`) {
		t.Errorf("applyInlineLabel(bookmarked complete label) = %s, want only label bold", got)
	}
}

func TestInlineLabelSplitsChineseTextWithoutDecodingBodyTwice(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"keywords_cn": {Bold: true, BoldSet: true}}}
	paragraph := `<w:p><w:r><w:rPr/><w:t>关</w:t></w:r><w:r><w:t>键词</w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>：正文 &amp;lt;</w:t></w:r></w:p>`
	got := applyInlineLabel(paragraph, profile, "keywords_cn", "关键词：")
	runs := runPattern.FindAllString(got, -1)
	if len(runs) != 4 || !strings.Contains(runs[3], `<w:t xml:space="preserve">正文 &amp;lt;</w:t>`) || strings.Contains(runs[3], `<w:b`) {
		t.Fatalf("applyInlineLabel(Chinese split label) = %s, want label/body boundary and original encoded body", got)
	}
	for i := 0; i < 3; i++ {
		if !strings.Contains(runs[i], `<w:b/>`) {
			t.Errorf("applyInlineLabel(Chinese split label) run %d = %s, want bold label", i, runs[i])
		}
	}
	if !strings.Contains(runs[2], `<w:i/>`) || !strings.Contains(runs[3], `<w:i/>`) {
		t.Errorf("applyInlineLabel(Chinese split label) lost original emphasis: %s", got)
	}
}

func TestRolePlanValidatesLabelAndBodyPropertiesIndependently(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"keywords_en":      {FontASCII: "Times New Roman", FontSizeHalfPt: "28", Bold: true, BoldSet: true},
		"keywords_en_body": {FontASCII: "Times New Roman", FontSizeHalfPt: "24", BoldSet: true, Alignment: "both", Line: "400", LineRule: "exact"},
	}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "keywords_en", Text: "Keywords: PHP", Index: 0, Trusted: true, Confidence: 1}}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABCD1234"><w:r><w:t>Keywords:</w:t></w:r><w:r><w:t xml:space="preserve"> PHP</w:t></w:r></w:p>`)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	valid := paragraphByParaID(t, readCQRWSTDocumentXML(t, path), "ABCD1234")
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan(distinct valid label/body) = %v, %v, want no issues", issues, err)
	}
	for _, tc := range []struct {
		name, target, property string
		style                  paragraphStyle
	}{
		{"label bold", "Keywords:", "label.bold", paragraphStyle{boldSet: true}},
		{"body bold", " PHP", "body.bold", paragraphStyle{bold: true, boldSet: true}},
		{"label size", "Keywords:", "label.fontSizeHalfPt", paragraphStyle{fontSize: "20"}},
		{"body size", " PHP", "body.fontSizeHalfPt", paragraphStyle{fontSize: "20"}},
		{"label font", "Keywords:", "label.font.ascii", paragraphStyle{asciiFont: "Arial"}},
		{"body font", " PHP", "body.font.ascii", paragraphStyle{asciiFont: "Arial"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tampered := runPattern.ReplaceAllStringFunc(valid, func(run string) string {
				if extractParagraphText(run) == tc.target {
					return applyRunProperties(run, tc.style)
				}
				return run
			})
			badPath := writeCQRWSTDocx(t, tampered)
			issues, err := ValidateRoleFormatPlan(context.Background(), badPath, profile, roles)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, issue := range issues {
				found = found || issue.Property == tc.property
			}
			if !found {
				t.Errorf("ValidateRoleFormatPlan(%s) = %v, want %s failure", tc.name, issues, tc.property)
			}
		})
	}
	tampered := strings.Replace(valid, `w:line="400"`, `w:line="240"`, 1)
	badPath := writeCQRWSTDocx(t, tampered)
	issues, err := ValidateRoleFormatPlan(context.Background(), badPath, profile, roles)
	found := false
	for _, issue := range issues {
		found = found || issue.Property == "line"
	}
	if err != nil || !found {
		t.Errorf("ValidateRoleFormatPlan(keyword paragraph line) = %v, %v, want paragraph line failure", issues, err)
	}
}

func TestRolePlanKeepsInterruptedLabelUnderReview(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"keywords_en":      {Bold: true, BoldSet: true},
		"keywords_en_body": {BoldSet: true},
	}}
	roles := []roleclassify.Assignment{{NodeID: "p:ABCD1234", Role: "keywords_en", Text: "Keywords: PHP", Index: 0, Trusted: true, Confidence: 1}}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABCD1234"><w:r><w:t>Key</w:t></w:r><w:bookmarkStart w:id="9" w:name="between"/><w:r><w:t>words:</w:t></w:r><w:bookmarkEnd w:id="9"/><w:r><w:t> PHP</w:t></w:r></w:p>`)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatal(err)
	}
	issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles)
	found := false
	for _, issue := range issues {
		found = found || issue.Property == "inlineLabelBoundary"
	}
	if err != nil || !found {
		t.Errorf("ValidateRoleFormatPlan(interrupted keyword label) = %v, %v, want boundary review", issues, err)
	}
}
