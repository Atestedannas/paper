package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestParagraphStylePreservesSelfClosingPrefix(t *testing.T) {
	target := `<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>第二部分</w:t></w:r></w:p>`
	style, ok := paragraphStyleFromTemplateProfile(templateprofile.StyleRule{LeftTwips: "420", FontSizeHalfPt: "24"})
	if !ok {
		t.Fatal("test rule must be executable")
	}
	for _, prefix := range []string{"", `<w:p/>`, `<w:p w14:paraId="AAA111" w:rsidR="12345678"/>`, strings.Repeat(`<w:p w:rsidR="12345678"/>`, 8)} {
		t.Run(prefix, func(t *testing.T) {
			input := prefix + target
			got := applyParagraphStyle(input, style)
			if !strings.HasPrefix(got, prefix) || strings.Count(got, `w:left="420"`) != 1 {
				t.Fatalf("prefix or target paragraph indent changed incorrectly: %s", got)
			}
			if again := applyParagraphStyle(got, style); again != got {
				t.Fatalf("second paragraph style pass changed XML: %s", again)
			}
		})
	}
}

func TestParagraphStyleRejectsMultiplePairedRoots(t *testing.T) {
	paragraph := `<w:p><w:r><w:t>同名正文</w:t></w:r></w:p>`
	style, _ := paragraphStyleFromTemplateProfile(templateprofile.StyleRule{LeftTwips: "420", FontSizeHalfPt: "24"})
	for _, input := range []string{paragraph + paragraph, `<w:p/>` + paragraph + paragraph, `<w:p/><w:p/>`, `<w:p/><w:tbl><w:tr/></w:tbl>`} {
		if got := applyParagraphStyle(input, style); got != input {
			t.Errorf("multiple roots must remain unchanged: got %s, want %s", got, input)
		}
		if got := applyParagraphProperties(input, style); got != input {
			t.Errorf("multiple paragraph-property roots must remain unchanged: got %s, want %s", got, input)
		}
	}
}

func TestRolePlanSelfClosingPrefixKeepsLegacyIndexAndSameTextNeighbor(t *testing.T) {
	blank := `<w:p w14:paraId="AAAA1111"/>` + strings.Repeat(`<w:p w:rsidR="12345678"/>`, 7)
	other := `<w:p w14:paraId="DDDD4444"><w:r><w:t>第二部分</w:t></w:r></w:p>`
	input := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p>` + blank +
		`<w:p w14:paraId="CCCC3333"><w:r><w:t>第二部分</w:t></w:r></w:p>` + other + `</w:body></w:document>`
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(paperast.ExtractDocumentXML(input).Nodes))
	var target []roleclassify.Assignment
	for _, assignment := range assignments {
		if assignment.NodeID == "p:CCCC3333" {
			if assignment.Index != 1 {
				t.Fatalf("legacy grouped index=%d, want 1", assignment.Index)
			}
			assignment.Index = 99 // Saved positions must still remap by stable identity.
			target = append(target, assignment)
		}
	}
	if len(target) != 1 {
		t.Fatalf("target assignments=%#v", assignments)
	}
	for _, assignment := range assignments {
		if assignment.NodeID == "p:AAAA1111" {
			t.Fatal("the empty prefix must not supply the target identity")
		}
	}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {LeftTwips: "420"}}}
	path := writeCQRWSTDocx(t, strings.TrimSuffix(strings.TrimPrefix(input, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>`), `</w:body></w:document>`))
	if count, err := ApplyRoleFormatPlan(context.Background(), path, profile, target); err != nil || count != 1 {
		t.Fatalf("apply role plan count=%d err=%v, want 1,nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, blank+`<w:p w14:paraId="CCCC3333"><w:pPr><w:ind w:left="420"/></w:pPr>`) || !strings.Contains(got, other) || strings.Count(got, `w:left="420"`) != 1 {
		t.Fatalf("target, blank prefix, or same-text neighbor changed incorrectly: %s", got)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, target); err != nil || len(issues) != 0 {
		t.Fatalf("saved role format issues=%v err=%v", issues, err)
	}
	if count, err := CheckRoleFormatPlan(context.Background(), path, profile, target); err != nil || count != 0 {
		t.Fatalf("second role plan count=%d err=%v, want 0,nil", count, err)
	}
}

func TestSelfClosingPrefixFlowAndOutlineTargetOnlyActualParagraph(t *testing.T) {
	blank := `<w:p w14:paraId="AAAA1111"/>`
	for _, tc := range []struct {
		name, text, role, want string
		profile                *templateprofile.Profile
	}{
		{"Chinese abstract flow", "摘要", "abstract_cn", `<w:pageBreakBefore/>`, &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"abstract_cn": {PageBreakBefore: true}}}},
		{"heading outline", "研究方法", "heading_1", `<w:outlineLvl w:val="0"/>`, &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "28"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCQRWSTDocx(t, blank+`<w:p w14:paraId="BBBB2222"><w:r><w:t>`+tc.text+`</w:t></w:r></w:p>`)
			assignments := []roleclassify.Assignment{{NodeID: "p:BBBB2222", Role: tc.role, Text: tc.text, Trusted: true, Confidence: 1, Index: 99}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, tc.profile, assignments); err != nil {
				t.Fatal(err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, blank+`<w:p w14:paraId="BBBB2222">`) || strings.Count(got, tc.want) != 1 {
				t.Fatalf("flow/outline must belong only to actual paragraph: %s", got)
			}
			if issues, err := ValidateRoleFormatPlan(context.Background(), path, tc.profile, assignments); err != nil || len(issues) != 0 {
				t.Fatalf("saved flow/outline issues=%v err=%v", issues, err)
			}
			if count, err := CheckRoleFormatPlan(context.Background(), path, tc.profile, assignments); err != nil || count != 0 {
				t.Fatalf("second flow/outline count=%d err=%v", count, err)
			}
		})
	}
}
