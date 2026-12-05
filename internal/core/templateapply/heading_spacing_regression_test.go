package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestHeadingBlankSpacingReplacesInheritedLineSpacing(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"heading_1": {BeforeTwips: "400", AfterTwips: "400"},
	}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "heading_1", Confidence: 1, Trusted: true}}
	doc := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body><w:p w14:paraId="ABC123"><w:pPr><w:spacing w:before="0" w:after="0" w:beforeLines="0" w:afterLines="0" w:beforeAutospacing="1" w:afterAutospacing="1"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`
	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	for _, want := range []string{`w:before="400"`, `w:after="400"`} {
		if !strings.Contains(got, want) {
			t.Errorf("heading spacing missing %s: %s", want, got)
		}
	}
	for _, unwanted := range []string{"w:beforeLines", "w:afterLines", "Autospacing"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("heading spacing retains overriding %s: %s", unwanted, got)
		}
	}
	if again, _ := applyRoleFormatPlanToDocumentXML(got, profile, assignments); again != got {
		t.Error("applying heading spacing twice changed the document")
	}
}

func TestExplicitZeroSpacingReplacesExistingSpacing(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"heading_1": {BeforeTwips: "0", AfterTwips: "0"},
	}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "heading_1", Confidence: 1, Trusted: true}}
	doc := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body><w:p w14:paraId="ABC123"><w:pPr><w:spacing w:before="156" w:after="240" w:beforeLines="0" w:afterLines="0" w:beforeAutospacing="1" w:afterAutospacing="1"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`
	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	for _, want := range []string{`w:before="0"`, `w:after="0"`} {
		if !strings.Contains(got, want) {
			t.Errorf("heading spacing missing %s: %s", want, got)
		}
	}
	for _, unwanted := range []string{"w:beforeLines", "w:afterLines", "Autospacing"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("heading spacing retains overriding %s: %s", unwanted, got)
		}
	}
	if again, _ := applyRoleFormatPlanToDocumentXML(got, profile, assignments); again != got {
		t.Error("applying heading spacing twice changed the document")
	}
}
