package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCPointSpacingOverridesInheritedLineUnits(t *testing.T) {
	const styles = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Shared"><w:pPr><w:spacing w:beforeLines="50" w:afterLines="50" w:beforeAutospacing="1" w:afterAutospacing="1"/><w:keepNext/></w:pPr><w:rPr><w:b/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/><w:basedOn w:val="Shared"/></w:style><w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:basedOn w:val="TOC1"/></w:style></w:styles>`
	const content = `<w:hyperlink w:anchor="chapter"><w:r><w:rPr></w:rPr><w:t>Chapter</w:t></w:r></w:hyperlink><w:r><w:rPr></w:rPr><w:tab/></w:r><w:r><w:rPr></w:rPr><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:rPr></w:rPr><w:instrText> PAGEREF chapter </w:instrText></w:r><w:r><w:rPr></w:rPr><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:rPr></w:rPr><w:t>3</w:t></w:r><w:r><w:rPr></w:rPr><w:fldChar w:fldCharType="end"/></w:r>`
	const foreign = `<w:p w14:paraId="ABC103"><w:pPr><w:pStyle w:val="Shared"/><w:spacing w:line="420" w:lineRule="exact"/></w:pPr><w:r><w:t>Foreign prose</w:t></w:r></w:p>`
	const media = "unchanged image bytes"
	const relationships = `<Relationships><Relationship Id="image1" Target="media/image1.png"/></Relationships>`
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"toc_entry":   tocPointSpacingRule("120", "120"),
		"toc_entry_2": tocPointSpacingRule("0", "0"),
	}}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABC101", Role: "toc_entry", Text: "Chapter3", LogicalLevel: 1, Trusted: true, Index: 0},
		{NodeID: "p:ABC102", Role: "toc_entry", Text: "Section3", LogicalLevel: 2, Trusted: true, Index: 1},
	}
	for _, api := range []string{"role", "legacy"} {
		t.Run(api, func(t *testing.T) {
			body := `<w:p w14:paraId="ABC101"><w:pPr><w:pStyle w:val="TOC1"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr>` + content + `</w:p>` +
				`<w:p w14:paraId="ABC102"><w:pPr><w:pStyle w:val="TOC2"/></w:pPr>` + strings.Replace(content, "Chapter", "Section", 1) + `</w:p>` + foreign
			path := writeCQRWSTDocxWithEntries(t, body, map[string]string{"word/styles.xml": styles, "word/media/image1.png": media, "word/_rels/document.xml.rels": relationships})
			apply := func() (int, error) {
				if api == "legacy" {
					return ApplyTemplateProfileTOCStyles(context.Background(), path, profile)
				}
				return ApplyRoleFormatPlan(context.Background(), path, profile, assignments)
			}
			if count, err := apply(); err != nil || count != 2 {
				t.Fatalf("ApplyTOC(%s, inherited units) = %d, %v, want 2, nil", api, count, err)
			}
			got := readCQRWSTDocumentXML(t, path)
			for _, target := range []struct{ text, points string }{{"Chapter", "120"}, {"Section", "0"}} {
				paragraph := paragraphContaining(got, target.text)
				for _, want := range []string{`w:before="` + target.points + `"`, `w:after="` + target.points + `"`, `w:beforeLines="0"`, `w:afterLines="0"`, `w:beforeAutospacing="false"`, `w:afterAutospacing="false"`} {
					if !strings.Contains(paragraph, want) {
						t.Errorf("ApplyTOC(%s, %s) paragraph = %s, want %s", api, target.text, paragraph, want)
					}
				}
			}
			for _, want := range []string{content, strings.Replace(content, "Chapter", "Section", 1), foreign, `w:line="400" w:lineRule="exact"`} {
				if !strings.Contains(got, want) {
					t.Errorf("ApplyTOC(%s) document = %s, want unchanged %s", api, got, want)
				}
			}
			for name, want := range map[string]string{"word/styles.xml": styles, "word/media/image1.png": media, "word/_rels/document.xml.rels": relationships} {
				if part := readCQRWSTEntry(t, path, name); part != want {
					t.Errorf("ApplyTOC(%s) part %s = %q, want unchanged %q", api, name, part, want)
				}
			}
			if count, err := apply(); err != nil || count != 0 {
				t.Errorf("ApplyTOC(%s, second pass) = %d, %v, want 0, nil", api, count, err)
			}
			if again := readCQRWSTDocumentXML(t, path); again != got {
				t.Errorf("ApplyTOC(%s, second pass) document = %s, want unchanged %s", api, again, got)
			}
		})
	}
}

func TestTOCPointSpacingResetRequiresResolvedNativeUnits(t *testing.T) {
	const foreign = `<w:p w14:paraId="ABC102"><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:r><w:t>Foreign prose</w:t></w:r></w:p>`
	const paragraph = `<w:p w14:paraId="ABC101"><w:pPr><w:pStyle w:val="TOC1"/><w:spacing w:beforeLines="50" w:afterLines="75" w:beforeAutospacing="1" w:afterAutospacing="1" w:line="400"/><w:pPrChange w:id="1"><w:pPr><w:spacing w:beforeLines="90"/></w:pPr></w:pPrChange></w:pPr><w:r><w:rPr><w:spacing w:val="10"/></w:rPr><w:t>Chapter</w:t></w:r></w:p>`
	beforeOnly := tocPointSpacingRule("120", "")
	optional := tocPointSpacingRule("", "")
	optional.FontSizeHalfPt = "24"
	conflict := tocPointSpacingRule("120", "")
	conflict.FontSizeHalfPt = "24"
	conflict.PropertyEvidence["BeforeLines"] = templateprofile.PropertyEvidence{State: "conflict", Source: "sample_units_conflict"}
	explicitLines := tocPointSpacingRule("120", "")
	explicitLines.BeforeLines = "0"
	explicitLines.PropertyEvidence["BeforeLines"] = templateprofile.PropertyEvidence{State: "resolved", Value: "0", Source: "explicit_requirement: same guide"}
	for _, tc := range []struct {
		name string
		rule templateprofile.StyleRule
		want []string
	}{
		{name: "before only", rule: beforeOnly, want: []string{`w:before="120"`, `w:beforeLines="0"`, `w:beforeAutospacing="false"`, `w:afterLines="75"`, `w:afterAutospacing="1"`}},
		{name: "optional units", rule: optional, want: []string{`w:beforeLines="50"`, `w:afterLines="75"`, `w:beforeAutospacing="1"`, `w:afterAutospacing="1"`}},
		{name: "conflicting units", rule: conflict, want: []string{`w:beforeLines="50"`, `w:afterLines="75"`, `w:beforeAutospacing="1"`, `w:afterAutospacing="1"`}},
		{name: "explicit zero lines", rule: explicitLines, want: []string{`w:before="120"`, `w:beforeLines="0"`, `w:beforeAutospacing="1"`, `w:afterLines="75"`, `w:afterAutospacing="1"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": tc.rule}}
			roles := []roleclassify.Assignment{{NodeID: "p:ABC101", Role: "toc_entry", Text: "Chapter", LogicalLevel: 1, Trusted: true}}
			doc := `<w:document><w:body>` + paragraph + foreign + `</w:body></w:document>`
			got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, roles)
			for _, want := range append(tc.want, foreign, `<w:pPrChange w:id="1"><w:pPr><w:spacing w:beforeLines="90"/></w:pPr></w:pPrChange>`, `<w:spacing w:val="10"/>`, `w:line="400"`) {
				if !strings.Contains(got, want) {
					t.Errorf("ApplyRoleFormatPlan(%s) document = %s, want unchanged or required %s", tc.name, got, want)
				}
			}
		})
	}
}

func tocPointSpacingRule(before, after string) templateprofile.StyleRule {
	rule := templateprofile.StyleRule{BeforeTwips: before, AfterTwips: after, PropertyEvidence: map[string]templateprofile.PropertyEvidence{}}
	for side, value := range map[string]string{"Before": before, "After": after} {
		if value != "" {
			rule.PropertyEvidence[side+"Twips"] = templateprofile.PropertyEvidence{State: "resolved", Value: value, Source: "explicit_requirement: same guide"}
			rule.PropertyEvidence[side+"Lines"] = templateprofile.PropertyEvidence{State: "resolved", Value: "", Source: "explicit_requirement: same guide"}
		}
	}
	return rule
}
