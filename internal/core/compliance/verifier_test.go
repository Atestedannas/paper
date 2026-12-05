package compliance

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/evidence"
)

func ruleRequest() evidence.Request {
	return evidence.CompileRuleRequest("template", "heading_1", "humanities", "p:1", "一 标题", []evidence.Item{{EvidenceID: "ev:requirement", SourceType: "requirement_text"}})
}

func rule() evidence.CandidateRule {
	return evidence.CandidateRule{RuleID: "CQIE.H1", Role: "heading_1", Variant: "humanities", Constraints: map[string]any{"font": map[string]any{"east_asia": "黑体"}, "size_pt": 16.0, "alignment": "center"}, SourceEvidenceIDs: []string{"ev:requirement"}, Confidence: .98}
}

func TestVerifySeparatesFixFromRendererSubstitution(t *testing.T) {
	result, err := Verify(ruleRequest(), rule(), []evidence.Item{
		{EvidenceID: "ev:ooxml-font", SourceType: "ooxml_observation", Property: "font.east_asia", RawValue: "黑体"},
		{EvidenceID: "ev:ooxml-size", SourceType: "ooxml_observation", Property: "size_pt", Normalized: 16.0, Unit: "pt"},
		{EvidenceID: "ev:pdf-align", SourceType: "pdf_observation", Property: "alignment", RawValue: "left"},
	})
	if err != nil || result.Decision != Fix {
		t.Fatalf("Verify() = %#v, %v", result, err)
	}
}

func TestVerifyRequiresEvidenceInsteadOfPassing(t *testing.T) {
	result, err := Verify(ruleRequest(), rule(), nil)
	if err != nil || result.Decision != Review {
		t.Fatalf("Verify() = %#v, %v", result, err)
	}
}

func TestVerifyMarksRenderedFontSubstitutionForReview(t *testing.T) {
	ruleWithBothFontSlots := rule()
	ruleWithBothFontSlots.Constraints["font"] = map[string]any{"east_asia": "黑体", "ascii": "Times New Roman"}
	result, err := Verify(ruleRequest(), ruleWithBothFontSlots, []evidence.Item{
		{EvidenceID: "ev:ooxml-font", SourceType: "ooxml_observation", Property: "font.east_asia", RawValue: "黑体"},
		{EvidenceID: "ev:ooxml-font-ascii", SourceType: "ooxml_observation", Property: "font.ascii", RawValue: "Times New Roman"},
		{EvidenceID: "ev:ooxml-size", SourceType: "ooxml_observation", Property: "size_pt", Normalized: 16.0},
		{EvidenceID: "ev:pdf-align", SourceType: "pdf_observation", Property: "alignment", RawValue: "center"},
		{EvidenceID: "ev:pdf-font", SourceType: "pdf_observation", Property: "font.rendered", RawValue: "NotoSans-Regular"},
	})
	if err != nil || result.Decision != Review {
		t.Fatalf("Verify() = %#v, %v", result, err)
	}
	renderedFontFindings := 0
	for _, finding := range result.Findings {
		if finding.Property == "font.rendered" {
			renderedFontFindings++
		}
	}
	if renderedFontFindings != 1 {
		t.Fatalf("rendered font findings = %d, want 1; result = %#v", renderedFontFindings, result)
	}
}
