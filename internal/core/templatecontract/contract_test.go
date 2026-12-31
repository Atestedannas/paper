package templatecontract

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestBuildCreatesExecutableRuleSetFromTemplateProfile(t *testing.T) {
	profile := &templateprofile.Profile{
		Source:      "local+deepseek",
		TemplateSHA: "abc123",
		Confidence:  0.91,
		Sections: map[string]templateprofile.SectionRule{
			"references_title": {Label: "references_title", PageBreakBefore: true, DetectedFrom: "current_paragraph"},
		},
		Styles: map[string]templateprofile.StyleRule{
			"body": {Label: "body", FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Line: "360"},
		},
		Header: templateprofile.HeaderFooterRule{Exists: true, HasDoubleLine: true},
		Footer: templateprofile.HeaderFooterRule{Exists: true, HasPageField: true, HasNumPages: true},
	}

	rules := Build(profile)

	if rules.Version != Version {
		t.Fatalf("Version = %s, want %s", rules.Version, Version)
	}
	if rules.Confirmed {
		t.Fatal("auto extracted rules must not be marked confirmed")
	}
	if rules.Verification.StrictFailurePolicy != "reject_compliance_on_any_error" {
		t.Fatalf("StrictFailurePolicy = %s", rules.Verification.StrictFailurePolicy)
	}
	if !rules.Sections["references_title"].PageBreakBefore {
		t.Fatalf("references page-break rule missing: %#v", rules.Sections)
	}
	if !rules.Header.HasDoubleLine || !rules.Footer.HasPageField {
		t.Fatalf("header/footer rules not preserved: %#v %#v", rules.Header, rules.Footer)
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(Marshal(rules)), &decoded); err != nil {
		t.Fatalf("Marshal output is invalid JSON: %v", err)
	}
	if issues := Validate(rules); len(issues) != 0 {
		t.Fatalf("Validate() issues = %#v, want none", issues)
	}
}

func TestValidateRejectsIncompleteRuleSet(t *testing.T) {
	issues := Validate(RuleSet{Version: Version})

	if len(issues) == 0 {
		t.Fatal("Validate() issues = nil, want strict policy/artifact issues")
	}
}

func TestValidateRejectsInvalidSemanticRules(t *testing.T) {
	rules := Build(&templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"body": {Label: "body", BeforeTwips: "0", BeforeLines: "120", LineRule: "unsupported"},
	}, RulePack: templateprofile.RulePack{KeywordMin: 6, KeywordMax: 3}})

	issues := Validate(rules)
	if len(issues) < 2 {
		t.Fatalf("Validate() did not reject invalid semantic rules: %#v", issues)
	}
}

func TestValidateAllowsCustomArtifactSet(t *testing.T) {
	rules := Build(&templateprofile.Profile{})
	rules.Verification.RequiredArtifacts = []string{"custom_render_report"}

	if issues := Validate(rules); len(issues) != 0 {
		t.Fatalf("custom artifact declarations should be extensible: %#v", issues)
	}
}

func TestRuleSetRoundTripPreservesHeaderFooterVariantsAndCoverage(t *testing.T) {
	orig := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{PageWidthTwips: "11906", PageHeightTwips: "16838"},
		Header:    templateprofile.HeaderFooterRule{Exists: true, Text: "毕业论文（设计）题目", HasUnderline: true},
		HeaderEven: templateprofile.HeaderFooterRule{
			Exists: true,
			Text:   "浙江大学本科生毕业论文（设计）",
		},
		HeaderFirst: templateprofile.HeaderFooterRule{Exists: true, Text: "首页页眉"},
		Footer:      templateprofile.HeaderFooterRule{Exists: true, HasPageField: true},
		FooterEven:  templateprofile.HeaderFooterRule{Exists: true, Text: "VIII"},
		FooterFirst: templateprofile.HeaderFooterRule{Exists: true, Text: ""},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:   "odd_even",
			OddHeaderText:  "毕业论文（设计）题目",
			EvenHeaderText: "浙江大学本科生毕业论文（设计）",
			TableStyle:     "three-line",
		},
		Styles: map[string]templateprofile.StyleRule{
			"body":           {Label: "body"},
			"heading_1":      {Label: "heading_1"},
			"heading_2":      {Label: "heading_2"},
			"heading_3":      {Label: "heading_3"},
			"abstract_body":  {Label: "abstract_body"},
			"references":     {Label: "references"},
			"table_caption":  {Label: "table_caption"},
			"figure_caption": {Label: "figure_caption"},
		},
	}

	rules := Build(orig)
	if issues := Validate(rules); len(issues) != 0 {
		t.Fatalf("Validate() unexpected issues: %+v", issues)
	}
	raw := Marshal(rules)
	parsed, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	execProf := ExecutionProfile(nil, parsed)
	if !execProf.HeaderEven.Exists || execProf.HeaderEven.Text != "浙江大学本科生毕业论文（设计）" {
		t.Fatalf("HeaderEven lost across round-trip: %+v", execProf.HeaderEven)
	}
	if !execProf.HeaderFirst.Exists || execProf.HeaderFirst.Text != "首页页眉" {
		t.Fatalf("HeaderFirst lost across round-trip: %+v", execProf.HeaderFirst)
	}
	if !execProf.FooterEven.Exists || execProf.FooterEven.Text != "VIII" {
		t.Fatalf("FooterEven lost across round-trip: %+v", execProf.FooterEven)
	}
	if !execProf.FooterFirst.Exists {
		t.Fatalf("FooterFirst lost across round-trip: %+v", execProf.FooterFirst)
	}

	cov := AuditCoverage(parsed)
	if cov.CoreRolesPresent != 8 || cov.CoreRolesTotal != 8 || cov.CoverageRate != 100 {
		t.Fatalf("expected 100%% coverage, got %+v", cov)
	}

	// 验证空壳 odd_even 被 Validate 拦截
	emptyOddEven := Build(&templateprofile.Profile{
		RulePack: templateprofile.RulePack{HeaderPolicy: "odd_even"},
	})
	foundConflict := false
	for _, iss := range Validate(emptyOddEven) {
		if iss.Kind == "template_rule_conflict" && strings.Contains(iss.Message, "odd_even") {
			foundConflict = true
		}
	}
	if !foundConflict {
		t.Fatalf("expected odd_even conflict issue, got %+v", Validate(emptyOddEven))
	}
}

func TestExecutionProfileDropsSampleOnlyKeepNextFalseOnHeadingsAndTableCaption(t *testing.T) {
	orig := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"heading_1": {
				Label:       "heading_1",
				KeepNext:    false,
				KeepNextSet: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext": {State: "resolved", Value: "false", Source: "explicit_requirement: 章标题单独处理"},
				},
			},
			"heading_2": {
				Label:       "heading_2",
				KeepNext:    false,
				KeepNextSet: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext": {State: "resolved", Value: "false", Source: "template_sample"},
				},
			},
			"heading_3": {
				Label:       "heading_3",
				KeepNext:    false,
				KeepNextSet: true,
			},
			"table_caption": {
				Label:       "table_caption",
				KeepNext:    false,
				KeepNextSet: true,
			},
			"figure_caption": {
				Label:       "figure_caption",
				KeepNext:    false,
				KeepNextSet: true,
			},
		},
	}

	rules := Build(orig)
	execProf := ExecutionProfile(orig, rules)

	for _, key := range []string{"heading_2", "heading_3", "table_caption"} {
		if execProf.Styles[key].KeepNextSet {
			t.Errorf("expected sample-only KeepNext=false dropped for %s, got %+v", key, execProf.Styles[key])
		}
		if _, exists := execProf.Styles[key].PropertyEvidence["KeepNext"]; exists {
			t.Errorf("expected sample KeepNext evidence dropped for %s", key)
		}
	}
	if !execProf.Styles["heading_1"].KeepNextSet || execProf.Styles["heading_1"].KeepNext {
		t.Errorf("expected explicit_requirement KeepNext=false preserved for heading_1, got %+v", execProf.Styles["heading_1"])
	}
	if !execProf.Styles["figure_caption"].KeepNextSet || execProf.Styles["figure_caption"].KeepNext {
		t.Errorf("expected figure_caption KeepNext=false preserved, got %+v", execProf.Styles["figure_caption"])
	}
}

func TestExecutionProfileDropsSampleOnlyKeepNextAndKeepLinesTrueOnBodyRoles(t *testing.T) {
	orig := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				Label:        "body",
				KeepNext:     true,
				KeepNextSet:  true,
				KeepLines:    true,
				KeepLinesSet: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext":  {State: "resolved", Value: "true", Source: "template_sample"},
					"KeepLines": {State: "resolved", Value: "true", Source: "template_sample"},
				},
			},
			"abstract_body": {
				Label:       "abstract_body",
				KeepNext:    true,
				KeepNextSet: true,
			},
			"references": {
				Label:        "references",
				KeepLines:    true,
				KeepLinesSet: true,
			},
			"appendix": {
				Label:       "appendix",
				KeepNext:    true,
				KeepNextSet: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext": {State: "resolved", Value: "true", Source: "explicit_requirement: 附录段保持同页"},
				},
			},
			"heading_1": {
				Label:       "heading_1",
				KeepNext:    true,
				KeepNextSet: true,
			},
		},
	}

	rules := Build(orig)
	execProf := ExecutionProfile(orig, rules)

	if execProf.Styles["body"].KeepNextSet || execProf.Styles["body"].KeepLinesSet {
		t.Errorf("expected sample KeepNext/KeepLines true dropped on body, got %+v", execProf.Styles["body"])
	}
	if execProf.Styles["abstract_body"].KeepNextSet {
		t.Errorf("expected sample KeepNext true dropped on abstract_body, got %+v", execProf.Styles["abstract_body"])
	}
	if execProf.Styles["references"].KeepLinesSet {
		t.Errorf("expected sample KeepLines true dropped on references, got %+v", execProf.Styles["references"])
	}
	if !execProf.Styles["appendix"].KeepNextSet || !execProf.Styles["appendix"].KeepNext {
		t.Errorf("expected explicit KeepNext=true preserved on appendix, got %+v", execProf.Styles["appendix"])
	}
	if !execProf.Styles["heading_1"].KeepNextSet || !execProf.Styles["heading_1"].KeepNext {
		t.Errorf("expected heading_1 KeepNext=true preserved, got %+v", execProf.Styles["heading_1"])
	}
	// 确认不污染 rules.Styles
	if !rules.Styles["body"].KeepNextSet || !rules.Styles["body"].KeepLinesSet {
		t.Errorf("must not mutate rules.Styles in place: %+v", rules.Styles["body"])
	}
}
