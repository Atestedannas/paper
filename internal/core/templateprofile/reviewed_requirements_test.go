package templateprofile

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReviewedRequirementsPreserveSchoolAndExecuteApprovedSubset(t *testing.T) {
	profile, pack := reviewedRequirementFixture(t)
	pack.Rules = []ReviewedRule{
		{ID: "body-font", StyleKey: "body", Role: "body", EvidencePaths: []string{"/w:document/w:body/w:p[1]"}, Properties: reviewedProperties(map[string]any{"FontASCII": "Arial", "Alignment": "left"})},
		{ID: "toc", StyleKey: "toc_entry", Role: "toc_entry", EvidencePaths: []string{"/w:document/w:body/w:p[2]"}, Properties: reviewedProperties(map[string]any{"Alignment": "both"})},
		{ID: "reference-title", StyleKey: "references_title", Role: "references_title", EvidencePaths: []string{"/w:document/w:body/w:p[3]"}, Properties: reviewedProperties(map[string]any{"Bold": false})},
	}
	if err := ApplyReviewedRequirements(profile, pack); err != nil {
		t.Fatal(err)
	}
	if got := profile.Styles["body"]; got.FontASCII != "Arial" || got.Alignment != "both" || got.FontSizeHalfPt != "24" {
		t.Errorf("ApplyReviewedRequirements(body font/alignment) = %+v, want Arial, protected both/24", got)
	}
	if got, blocked := ExecutableStyle(profile.Styles["toc_entry"]); got.Alignment != "both" || len(blocked) != 0 {
		t.Errorf("ExecutableStyle(reviewed TOC) = %+v, blocked %v; want both, no blocked fields", got, blocked)
	}
	if got := profile.Styles["references_title"]; got.Bold || !got.BoldSet || !strings.HasPrefix(got.BoldEvidence, "user_reviewed_requirement:") {
		t.Errorf("ApplyReviewedRequirements(reference false) = %+v, want explicit false user evidence", got)
	}
	if profile.ReviewedRequirements == nil || !reflect.DeepEqual(profile.ReviewedRequirements.Rules[0].BlockedProperties, []string{"Alignment"}) {
		t.Errorf("ApplyReviewedRequirements().metadata = %+v, want protected Alignment record", profile.ReviewedRequirements)
	}
	if profile.Styles["body"].PropertyEvidence["Alignment"].Source != "explicit_requirement: 学校正文两端对齐" {
		t.Error("ApplyReviewedRequirements changed school property evidence")
	}
}

func TestReviewedRequirementsScopedCopyUsesFinalUniformBase(t *testing.T) {
	profile, pack := reviewedRequirementFixture(t)
	pack.Rules = []ReviewedRule{
		{ID: "local-indent", StyleKey: "body", Role: "body", NodeID: "p:LOCAL", TextSHA256: strings.Repeat("b", 64), EvidencePaths: []string{"/w:document/w:body/w:p[4]"}, Properties: reviewedProperties(map[string]any{"FirstLineChars": "0", "FirstLineTwips": "0"})},
		{ID: "body-font", StyleKey: "body", Role: "body", EvidencePaths: []string{"/w:document/w:body/w:p[1]"}, Properties: reviewedProperties(map[string]any{"FontASCII": "Arial"})},
	}
	if err := ApplyReviewedRequirements(profile, pack); err != nil {
		t.Fatal(err)
	}
	if got := profile.Styles["reviewed:local-indent"]; got.FirstLineChars != "0" || got.FirstLineTwips != "0" || got.FontASCII != "Arial" || got.Alignment != "both" {
		t.Errorf("ApplyReviewedRequirements(scoped) = %+v, want zero indent on final Arial/both base", got)
	}
	if got := profile.Styles["body"].FirstLineChars; got != "200" {
		t.Errorf("ApplyReviewedRequirements(scoped).base indent = %q, want 200", got)
	}
	if profile.ReviewedRequirements == nil {
		t.Fatal("ApplyReviewedRequirements(scoped).metadata = nil, want applied rules")
	}
	if got := profile.ReviewedRequirements.Rules[0].RuleKey; got != "reviewed:local-indent" {
		t.Errorf("ApplyReviewedRequirements(scoped).RuleKey = %q, want reviewed:local-indent", got)
	}
	if pack.Rules[0].RuleKey != "" || len(pack.Rules[0].BlockedProperties) != 0 {
		t.Error("ApplyReviewedRequirements mutated caller approval input")
	}
}

func TestReviewedRequirementsInvalidPackIsAtomic(t *testing.T) {
	for _, invalid := range []struct {
		name   string
		mutate func(*ReviewedRulePack)
	}{
		{"wrong template", func(p *ReviewedRulePack) { p.SchoolTemplateSHA256 = strings.Repeat("c", 64) }},
		{"missing reference", func(p *ReviewedRulePack) { p.ReferencePath += ".missing" }},
		{"bad policy", func(p *ReviewedRulePack) { p.ApprovalPolicy = "override_school" }},
		{"bad version", func(p *ReviewedRulePack) { p.Version = "unsupported-version" }},
		{"missing evidence", func(p *ReviewedRulePack) { p.Rules[0].EvidencePaths = nil }},
		{"style role mismatch", func(p *ReviewedRulePack) { p.Rules[0].StyleKey = "heading_3" }},
		{"empty rules", func(p *ReviewedRulePack) { p.Rules = nil }},
		{"duplicate id", func(p *ReviewedRulePack) { p.Rules = append(p.Rules, p.Rules[0]) }},
		{"missing scope hash", func(p *ReviewedRulePack) { p.Rules[0].NodeID = "p:LOCAL" }},
		{"missing scope node", func(p *ReviewedRulePack) { p.Rules[0].TextSHA256 = strings.Repeat("b", 64) }},
		{"unknown role", func(p *ReviewedRulePack) { p.Rules[0].Role = "not-a-role" }},
		{"computed key supplied", func(p *ReviewedRulePack) { p.Rules[0].RuleKey = "body" }},
		{"computed blocked supplied", func(p *ReviewedRulePack) { p.Rules[0].BlockedProperties = []string{"FontASCII"} }},
		{"late unsupported property", func(p *ReviewedRulePack) {
			p.Rules = append(p.Rules, ReviewedRule{ID: "invalid", Role: "body", StyleKey: "body", EvidencePaths: []string{"/p[2]"}, Properties: reviewedProperties(map[string]any{"NotAFormatProperty": "x"})})
		}},
		{"incomplete indent", func(p *ReviewedRulePack) {
			p.Rules[0].Properties = reviewedProperties(map[string]any{"FirstLineChars": "0"})
		}},
		{"boolean numeric", func(p *ReviewedRulePack) { p.Rules[0].Properties = reviewedProperties(map[string]any{"Bold": 0}) }},
		{"contradictory uniform requirement", func(p *ReviewedRulePack) {
			other := p.Rules[0]
			other.ID = "other-font"
			other.Properties = reviewedProperties(map[string]any{"FontASCII": "Courier New"})
			p.Rules = append(p.Rules, other)
		}},
		{"duplicate local anchor", func(p *ReviewedRulePack) {
			p.Rules[0].NodeID = "p:LOCAL"
			p.Rules[0].TextSHA256 = strings.Repeat("b", 64)
			other := p.Rules[0]
			other.ID = "other-local"
			p.Rules = append(p.Rules, other)
		}},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			profile, pack := reviewedRequirementFixture(t)
			pack.Rules = []ReviewedRule{{ID: "body-font", StyleKey: "body", Role: "body", EvidencePaths: []string{"/p[1]"}, Properties: reviewedProperties(map[string]any{"FontASCII": "Arial"})}}
			before, err := json.Marshal(profile)
			if err != nil {
				t.Fatal(err)
			}
			invalid.mutate(pack)
			if err := ApplyReviewedRequirements(profile, pack); err == nil {
				t.Errorf("ApplyReviewedRequirements(%s) error = nil, want rejected configuration", invalid.name)
			}
			after, err := json.Marshal(profile)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Errorf("ApplyReviewedRequirements(%s) changed profile after rejected input", invalid.name)
			}
		})
	}
}

func TestReviewedRequirementsProtectCoupledSchoolPropertiesAndDerivedStyles(t *testing.T) {
	profile, pack := reviewedRequirementFixture(t)
	body := profile.Styles["body"]
	body.PropertyEvidence["FontASCIITheme"] = PropertyEvidence{State: "unresolved", Source: "explicit_requirement: conflicting font instruction"}
	body.HangingTwips = "240"
	body.PropertyEvidence["HangingTwips"] = PropertyEvidence{State: "resolved", Source: "explicit_requirement: hanging indent"}
	profile.Styles["body"] = body
	profile.Styles["figure_caption"] = StyleRule{Label: "figure_caption", FontASCII: "Arial", Alignment: "center", PropertyEvidence: map[string]PropertyEvidence{"Alignment": {State: "resolved", Source: "explicit_requirement: centered captions"}}}
	pack.Rules = []ReviewedRule{
		{ID: "body-font", StyleKey: "body", Role: "body", EvidencePaths: []string{"/p[1]"}, Properties: reviewedProperties(map[string]any{"FontASCII": "Courier New", "FirstLineChars": "0", "FirstLineTwips": "0"})},
		{ID: "caption-cn", StyleKey: "figure_caption_cn", Role: "figure_caption", EvidencePaths: []string{"/p[2]"}, Properties: reviewedProperties(map[string]any{"Alignment": "left", "FontASCII": "Times New Roman"})},
		{ID: "toc-two", StyleKey: "toc_entry_2", Role: "toc_entry", EvidencePaths: []string{"/p[3]"}, Properties: reviewedProperties(map[string]any{"Alignment": "both"})},
	}
	if err := ApplyReviewedRequirements(profile, pack); err != nil {
		t.Fatal(err)
	}
	if got := profile.Styles["body"]; got.FontASCII != "Times New Roman" || got.FirstLineChars != "200" || got.FirstLineTwips != "480" || got.HangingTwips != "240" {
		t.Errorf("ApplyReviewedRequirements(coupled school properties) = %+v, want original fonts and indent pair", got)
	}
	if got := profile.ReviewedRequirements.Rules[0].BlockedProperties; !reflect.DeepEqual(got, []string{"FirstLineChars", "FirstLineTwips", "FontASCII"}) {
		t.Errorf("ApplyReviewedRequirements(coupled school properties).blocked = %v, want both indent units and ASCII", got)
	}
	if got := profile.Styles["figure_caption_cn"]; got.Alignment != "center" || got.FontASCII != "Times New Roman" || got.Label != "figure_caption_cn" {
		t.Errorf("ApplyReviewedRequirements(derived caption) = %+v, want protected center and approved TNR", got)
	}
	if got := profile.Styles["toc_entry_2"]; got.Alignment != "both" || got.Label != "toc_entry_2" {
		t.Errorf("ApplyReviewedRequirements(derived TOC) = %+v, want approved both on level-two key", got)
	}
}

func TestLoadReviewedRulePackRejectsUnknownJSONAndChangedApprovalFile(t *testing.T) {
	profile, pack := reviewedRequirementFixture(t)
	pack.RequireNativeTOC = true
	pack.Rules = []ReviewedRule{{ID: "toc", StyleKey: "toc_entry", Role: "toc_entry", EvidencePaths: []string{"/p[1]"}, Properties: reviewedProperties(map[string]any{"Alignment": "both"})}}
	path := filepath.Join(filepath.Dir(pack.ReferencePath), "requirements.json")
	raw, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadReviewedRulePack(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.RequireNativeTOC {
		t.Error("LoadReviewedRulePack(native TOC scope) = false, want retained true")
	}
	if err := os.WriteFile(path, []byte(`{"unexpected":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadReviewedRulePack(path); err == nil {
		t.Error("LoadReviewedRulePack(unknown fields) error = nil, want rejection")
	}
	if err := ApplyReviewedRequirements(profile, loaded); err == nil {
		t.Error("ApplyReviewedRequirements(changed approval file) error = nil, want hash mismatch")
	}
	if err := os.WriteFile(path, append(raw, []byte("\n{}")...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadReviewedRulePack(path); err == nil {
		t.Error("LoadReviewedRulePack(multiple objects) error = nil, want rejection")
	}
}

func TestLoadReviewedRulePackBindsRelativeReferenceAndRechecksBytes(t *testing.T) {
	profile, pack := reviewedRequirementFixture(t)
	pack.Rules = []ReviewedRule{{ID: "toc", StyleKey: "toc_entry", Role: "toc_entry", EvidencePaths: []string{"/p[1]"}, Properties: reviewedProperties(map[string]any{"Alignment": "both"})}}
	directory := filepath.Dir(pack.ReferencePath)
	pack.ReferencePath = filepath.Base(pack.ReferencePath)
	path := filepath.Join(directory, "requirements.json")
	raw, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadReviewedRulePack(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil || !filepath.IsAbs(loaded.ReferencePath) || loaded.PackPath != path || loaded.PackSHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatalf("LoadReviewedRulePack() = %+v, want absolute reference", loaded)
	}
	if err := os.WriteFile(loaded.ReferencePath, []byte("changed reference"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyReviewedRequirements(profile, loaded); err == nil {
		t.Error("ApplyReviewedRequirements(changed reference) error = nil, want stale source rejected")
	}
}

func reviewedRequirementFixture(t *testing.T) (*Profile, *ReviewedRulePack) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "reference.docx")
	raw := []byte("synthetic reference bytes; not a human-reviewed thesis")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	profile := &Profile{TemplateSHA: strings.Repeat("a", 64), Styles: map[string]StyleRule{
		"body": {Label: "body", FontASCII: "Times New Roman", Alignment: "both", FontSizeHalfPt: "24", FirstLineChars: "200", FirstLineTwips: "480", PropertyEvidence: map[string]PropertyEvidence{
			"FontASCII":      {State: "resolved", Value: "Times New Roman", Source: "document_defaults"},
			"Alignment":      {State: "resolved", Value: "both", Source: "explicit_requirement: 学校正文两端对齐"},
			"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "explicit_requirement: 学校小四号"},
		}},
		"toc_entry":        {Label: "toc_entry", Alignment: "distribute", PropertyEvidence: map[string]PropertyEvidence{"Alignment": {State: "unresolved", Source: "manual_toc_representation"}}},
		"references_title": {Label: "references_title", Bold: true, BoldSet: true, BoldEvidence: "conflicting_samples", PropertyEvidence: map[string]PropertyEvidence{"Bold": {State: "unresolved", Source: "template_samples"}}},
	}}
	return profile, &ReviewedRulePack{Version: ReviewedRequirementsVersion, SchoolTemplateSHA256: profile.TemplateSHA,
		ReferencePath: path, ReferenceSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), ApprovalPolicy: ReviewedApprovalPolicy}
}

func reviewedProperties(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		result[key] = raw
	}
	return result
}
