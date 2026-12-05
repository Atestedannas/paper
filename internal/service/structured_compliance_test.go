package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/compliance"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestStructuredComplianceMixedBodyPreservesEmphasisReview(t *testing.T) {
	rule := templateprofile.StyleRule{FontASCII: "Times New Roman", FontEastAsia: "宋体", FontSizeHalfPt: "24", BoldSet: true}
	actual := templateprofile.StyleRule{FontASCII: "Arial", FontEastAsia: "宋体", FontSizeHalfPt: "24", Bold: true, BoldSet: true, RunStyles: []templateprofile.ResolvedRun{{Text: "局部强调", Style: templateprofile.StyleRule{Bold: true, BoldSet: true}}}}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": rule}}
	ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:1", Text: "局部强调", SemanticRole: "body_paragraph", EffectiveStyle: &actual}}}
	plan := []templateapply.FormatPlanItem{{NodeID: "P:1", Role: "body", RuleKey: "body", Apply: true, PreserveRunSemantics: true}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, ast, ast, ast, "final", "", nil)
	if len(audit.Compliance) != 1 || audit.Compliance[0].Decision != compliance.Review {
		t.Fatalf("buildWorkflowRuleAudit(preserved mixed emphasis) compliance=%+v, want one review without unused ASCII failure", audit.Compliance)
	}
	boldReview := false
	for _, finding := range audit.Compliance[0].Findings {
		if finding.Property == "font.ascii" || finding.Decision == compliance.Fix {
			t.Errorf("buildWorkflowRuleAudit(preserved mixed emphasis) finding=%+v, want unused ASCII unassessed and no fix", finding)
		}
		if finding.Property == "bold" && finding.Decision == compliance.Review && finding.Reason != "" && len(finding.SourceIDs) > 0 {
			boldReview = true
		}
	}
	if !boldReview {
		t.Errorf("buildWorkflowRuleAudit(preserved mixed emphasis) findings=%+v, want bold explicitly retained for review", audit.Compliance[0].Findings)
	}
}

func TestStructuredComplianceMixedBodyRetainsApplicableAndUncertainFonts(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rule       templateprofile.StyleRule
		actual     templateprofile.StyleRule
		mixed      bool
		wantStatus string
	}{
		{name: "actual ASCII error", rule: templateprofile.StyleRule{FontASCII: "Times New Roman"}, actual: templateprofile.StyleRule{FontASCII: "Arial", RunStyles: []templateprofile.ResolvedRun{{Text: "JavaScript"}}}, mixed: true, wantStatus: compliance.Fix},
		{name: "unknown scope", rule: templateprofile.StyleRule{FontASCII: "Times New Roman"}, actual: templateprofile.StyleRule{RunStyles: []templateprofile.ResolvedRun{{Text: "中文", FontScope: "unknown"}}}, mixed: true, wantStatus: compliance.Review},
		{name: "missing run observations", rule: templateprofile.StyleRule{FontASCII: "Times New Roman"}, actual: templateprofile.StyleRule{FontASCII: "Arial"}, mixed: true, wantStatus: compliance.Fix},
		{name: "TNR cannot hide Chinese error", rule: templateprofile.StyleRule{FontEastAsia: "宋体"}, actual: templateprofile.StyleRule{FontEastAsia: "Times New Roman", RunStyles: []templateprofile.ResolvedRun{{Text: "中文", Style: templateprofile.StyleRule{FontEastAsia: "Times New Roman", FontASCII: "Calibri", FontHAnsi: "Calibri"}}}}, mixed: true, wantStatus: compliance.Fix},
		{name: "ordinary plan unchanged", rule: templateprofile.StyleRule{FontASCII: "Times New Roman"}, actual: templateprofile.StyleRule{FontASCII: "Arial", RunStyles: []templateprofile.ResolvedRun{{Text: "中文"}}}, wantStatus: compliance.Fix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": tc.rule}}
			ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:1", Text: "正文", SemanticRole: "body_paragraph", EffectiveStyle: &tc.actual}}}
			plan := []templateapply.FormatPlanItem{{NodeID: "P:1", Role: "body", RuleKey: "body", Apply: true, PreserveRunSemantics: tc.mixed}}
			audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, ast, ast, ast, "final", "", nil)
			if len(audit.Compliance) != 1 || audit.Compliance[0].Decision != tc.wantStatus {
				t.Errorf("buildWorkflowRuleAudit(%s) compliance=%+v, want one %s", tc.name, audit.Compliance, tc.wantStatus)
			}
		})
	}
}

func TestStructuredComplianceWithoutPlanRemainsConservative(t *testing.T) {
	actual := templateprofile.StyleRule{FontASCII: "Arial", RunStyles: []templateprofile.ResolvedRun{{Text: "中文"}}}
	ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:1", Text: "中文", SemanticRole: "body_paragraph", EffectiveStyle: &actual}}}
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{"body": {FontASCII: "Times New Roman"}}}
	got := EvaluateStructuredCompliance("doc", ast, rules, nil)
	if len(got) != 1 || got[0].Decision != compliance.Fix {
		t.Errorf("EvaluateStructuredCompliance(no role plan)=%+v, want one fix", got)
	}
}

func TestComplianceUsesBodyRuleForInlineAbstract(t *testing.T) {
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{
		"abstract_cn":      {FontSizeHalfPt: "32", Alignment: "center"},
		"abstract_body":    {FontSizeHalfPt: "24", Alignment: "both"},
		"abstract_en":      {FontSizeHalfPt: "32", Alignment: "center"},
		"abstract_en_body": {FontSizeHalfPt: "24", Alignment: "both"},
	}}
	for role, text := range map[string]string{"abstract_cn": "摘要：正文内容", "abstract_en": "Abstract: Body text"} {
		ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:1", SemanticRole: role, Text: text, EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: "24", Alignment: "both"}}}}
		got := EvaluateStructuredCompliance("doc", ast, rules, nil)
		if len(got) != 1 || got[0].Decision != compliance.Pass {
			t.Fatalf("inline %s compliance = %#v, want pass", role, got)
		}
	}
}

func TestEvaluateStructuredComplianceUsesOOXMLAndRenderedFontSeparately(t *testing.T) {
	ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "p:1", Text: "标题", SemanticRole: "heading", LogicalLevel: 1, EffectiveStyle: &templateprofile.StyleRule{FontEastAsia: "黑体", FontSizeHalfPt: "32"}}}}
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontEastAsia: "黑体", FontSizeHalfPt: "32"}}}
	visual := &PythonVisualReport{Observations: []PythonVisualObservation{{EvidenceID: "pdf:1:font", SourceType: "pdf_observation", SourceNodeID: "p:1", Property: "font.rendered", Value: "NotoSans-Regular"}}}
	got := EvaluateStructuredCompliance("doc", ast, rules, visual)
	if len(got) != 1 || got[0].Decision != compliance.Review {
		t.Fatalf("results = %#v", got)
	}
}

func TestEvaluateStructuredComplianceChecksEveryOOXMLPageSection(t *testing.T) {
	ast := paperast.Snapshot{Sections: []paperast.PageSection{{ID: "section:1", PageWidthTwips: "11906", PageHeightTwips: "16838", MarginTopTwips: "1417", MarginRightTwips: "1417", MarginBottomTwips: "1417", MarginLeftTwips: "1200", HeaderMarginTwips: "907", FooterMarginTwips: "1191"}}}
	rules := templatecontract.RuleSet{PageSetup: templateprofile.PageSetupRule{PageWidthTwips: "11906", PageHeightTwips: "16838", MarginTopTwips: "1417", MarginRightTwips: "1417", MarginBottomTwips: "1417", MarginLeftTwips: "1417", HeaderMarginTwips: "907", FooterMarginTwips: "1191"}}
	decisions := EvaluateStructuredCompliance("doc", ast, rules, nil)
	if len(decisions) != 1 || decisions[0].NodeID != "section:1" || decisions[0].Decision != compliance.Fix {
		t.Fatalf("page setup decisions=%#v", decisions)
	}
	for _, finding := range decisions[0].Findings {
		if finding.Property == "margin_left_twips" && finding.Decision == compliance.Fix {
			return
		}
	}
	t.Fatalf("missing page setup mismatch: %#v", decisions[0])
}

func TestEvaluateStructuredComplianceChecksParagraphLayout(t *testing.T) {
	ast := paperast.Snapshot{Nodes: []paperast.Node{{
		NodeID: "p:1", Text: "正文", SemanticRole: "body_paragraph",
		EffectiveStyle: &templateprofile.StyleRule{BeforeTwips: "0", AfterTwips: "0", Line: "360", LineRule: "exact"},
	}}}
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{
		"body": {BeforeTwips: "0", AfterTwips: "0", Line: "400", LineRule: "exact"},
	}}
	got := EvaluateStructuredCompliance("doc", ast, rules, nil)
	if len(got) != 1 || got[0].Decision != compliance.Fix {
		t.Fatalf("results = %#v", got)
	}
	for _, finding := range got[0].Findings {
		if finding.Property == "line_spacing_pt" && finding.Decision == compliance.Fix {
			return
		}
	}
	t.Fatalf("line-spacing mismatch was not checked: %#v", got[0].Findings)
}

func TestEvaluateStructuredComplianceUsesPDFCenteringWhenAvailable(t *testing.T) {
	ast := paperast.Snapshot{Nodes: []paperast.Node{{
		NodeID: "p:1", Text: "标题", SemanticRole: "heading", LogicalLevel: 1,
		EffectiveStyle: &templateprofile.StyleRule{Alignment: "left"},
	}}}
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{"heading_1": {Alignment: "center"}}}
	visual := &PythonVisualReport{Observations: []PythonVisualObservation{{
		EvidenceID: "pdf:1:alignment", SourceType: "pdf_observation", SourceNodeID: "p:1", Property: "alignment", Value: "left",
	}}}
	got := EvaluateStructuredCompliance("doc", ast, rules, visual)
	if len(got) != 1 || got[0].Decision != compliance.Fix {
		t.Fatalf("results = %#v", got)
	}
}

func TestEvaluateStructuredComplianceDoesNotInventRulesFromSchoolName(t *testing.T) {
	ast := paperast.Snapshot{Nodes: []paperast.Node{
		{
			NodeID: "p:title", Text: "社区2型糖尿病患者疾病知识认知现状及影响因素分析", SemanticRole: "title",
			EffectiveStyle: &templateprofile.StyleRule{FontEastAsia: "黑体", FontSizeHalfPt: "72", Bold: true, BoldSet: true, Alignment: "center"},
		},
		{
			NodeID: "p:h1", Text: "1 绪论", SemanticRole: "heading", LogicalLevel: 1,
			EffectiveStyle: &templateprofile.StyleRule{FontEastAsia: "宋体", FontSizeHalfPt: "32", Bold: true, BoldSet: true, Alignment: "center", Line: "400", LineRule: "exact", BeforeTwips: "0", AfterTwips: "0", FirstLineChars: "0"},
		},
		{
			NodeID: "p:abstract", Text: "摘要正文", SemanticRole: "abstract_body",
			EffectiveStyle: &templateprofile.StyleRule{FontEastAsia: "宋体", FontSizeHalfPt: "36", Bold: true, BoldSet: true, Alignment: "both", Line: "400", LineRule: "exact", FirstLineChars: "200"},
		},
	}}
	got := EvaluateStructuredCompliance("doc", ast, templatecontract.RuleSet{
		Header: templateprofile.HeaderFooterRule{Text: "重庆工程学院本科生毕业设计（论文）"},
		Styles: map[string]templateprofile.StyleRule{},
	}, nil)
	if len(got) != 0 {
		t.Fatalf("school name alone produced rules: %#v", got)
	}
}

// A property blocked by conflicting template evidence is preserved by the role
// plan. Structured compliance must not turn the same property into a Fix.
func TestEvaluateStructuredComplianceIgnoresBlockedProperties(t *testing.T) {
	ast := paperast.Snapshot{Nodes: []paperast.Node{{
		NodeID: "p:1", Text: "正文", SemanticRole: "body_paragraph",
		EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: "24", Line: "400", LineRule: "exact"},
	}}}
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{
		"body": {
			FontSizeHalfPt: "24",
			Line:           "300",
			LineRule:       "exact",
			PropertyEvidence: map[string]templateprofile.PropertyEvidence{
				"Line":     {State: "conflict", Source: "template_samples"},
				"LineRule": {State: "conflict", Source: "template_samples"},
			},
		},
	}}
	for _, decision := range EvaluateStructuredCompliance("doc", ast, rules, nil) {
		if decision.Decision != compliance.Pass {
			t.Fatalf("blocked line spacing produced %s: %#v", decision.Decision, decision)
		}
	}
}

func TestComplianceKeepsTOCLevel(t *testing.T) {
	rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{"toc_entry": {FontSizeHalfPt: "28"}, "toc_entry_2": {FontSizeHalfPt: "22"}}}
	for _, size := range []string{"22", "28"} {
		ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:1", SemanticRole: "toc_entry", LogicalLevel: 2, Text: "Methods", EffectiveStyle: &templateprofile.StyleRule{FontSizeHalfPt: size}}}}
		got := EvaluateStructuredCompliance("doc", ast, rules, nil)
		want := compliance.Pass
		if size == "28" {
			want = compliance.Fix
		}
		if len(got) != 1 || got[0].Decision != want {
			t.Errorf("TOC level 2 size %s: got %#v, want %v", size, got, want)
		}
	}
}

func TestComplianceChecksNativeIndents(t *testing.T) {
	for _, actual := range []string{"720", "360"} {
		rules := templatecontract.RuleSet{Styles: map[string]templateprofile.StyleRule{"toc_entry_2": {LeftTwips: "720", HangingChars: "100"}}}
		ast := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:1", Text: "Methods", SemanticRole: "toc_entry", LogicalLevel: 2, EffectiveStyle: &templateprofile.StyleRule{LeftTwips: actual, HangingChars: "100"}}}}
		results := EvaluateStructuredCompliance("doc", ast, rules, nil)
		want := compliance.Pass
		if actual != "720" {
			want = compliance.Fix
		}
		if len(results) != 1 || results[0].Decision != want {
			t.Fatalf("native indent %s: results=%+v want %v", actual, results, want)
		}
	}
}
