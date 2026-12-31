package repaircontract

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestBuildCreatesDeterministicRepairContract(t *testing.T) {
	t.Setenv("CQRWST_ALLOW_CONTENT_NORMALIZATION", "false")
	rules := templatecontract.Build(&templateprofile.Profile{
		Sections: map[string]templateprofile.SectionRule{"body_start": {Label: "body_start"}},
		Styles:   map[string]templateprofile.StyleRule{"body": {Label: "body"}},
	})
	ast := paperast.Snapshot{
		Version: paperast.Version,
		Stats:   paperast.Stats{Headings: 2},
		Nodes:   []paperast.Node{{NodeID: "n_000001"}, {NodeID: "n_000002"}},
	}

	contract := Build(rules, ast)

	if contract.Version != Version {
		t.Fatalf("Version = %s, want %s", contract.Version, Version)
	}
	if len(contract.Steps) != 6 {
		t.Fatalf("Steps len = %d, want 6", len(contract.Steps))
	}
	if !hasStep(contract, "validate_go_template_rules") ||
		!hasStep(contract, "validate_openxml_schema") ||
		!hasStep(contract, "validate_content_preservation") {
		t.Fatalf("verification gate missing: %#v", contract.Steps)
	}
	if !hasBlockedActionForTest(contract, "visible_content_rewrite") {
		t.Fatalf("content rewrite must be blocked by default: %#v", contract.Blocked)
	}
	if contract.Stats["ast_nodes"] != 2 || contract.Stats["template_sections"] != 1 {
		t.Fatalf("stats not populated: %#v", contract.Stats)
	}
	if len(contract.Targets) != 2 || contract.Targets[0].NodeID != "n_000001" {
		t.Fatalf("paragraph targets not populated: %#v", contract.Targets)
	}
	if issues := Validate(contract); len(issues) != 0 {
		t.Fatalf("Validate() issues = %#v, want none", issues)
	}
}

func TestValidateVisibleContentPreservedRejectsRewriteButIgnoresTOCFields(t *testing.T) {
	before := paperast.Snapshot{Nodes: []paperast.Node{{Text: "目录条目0", SectionID: "toc"}, {Text: "正文原文", SectionID: "body"}}}
	after := paperast.Snapshot{Nodes: []paperast.Node{{Text: "目录条目12", SectionID: "toc"}, {Text: "正文被改", SectionID: "body"}}}
	issues := ValidateVisibleContentPreserved(before, after)
	if len(issues) != 1 || issues[0].Kind != "visible_content_rewrite" {
		t.Fatalf("issues = %#v", issues)
	}
}

func TestValidateVisibleContentPreservedAllowsFormatOnlyParagraphSplit(t *testing.T) {
	before := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "摘要：正文原文", SectionID: "abstract"},
		{Text: "Abstract: Objective text.", SectionID: "abstract"},
	}}
	after := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "摘要：", SectionID: "abstract"},
		{Text: "正文原文", SectionID: "abstract"},
		{Text: "Abstract:", SectionID: "abstract"},
		{Text: "Objective text.", SectionID: "abstract"},
	}}

	if issues := ValidateVisibleContentPreserved(before, after); len(issues) != 0 {
		t.Fatalf("format-only paragraph split was treated as content rewrite: %#v", issues)
	}
}

func TestValidateVisibleContentPreservedIgnoresNonBodyTemplateParts(t *testing.T) {
	before := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "Student body", SemanticRole: "body"},
		{Text: "-1-", SemanticRole: "footer"},
		{Text: "Template instruction", SemanticRole: "instruction_textbox"},
	}}
	after := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "Student body", SemanticRole: "body"},
		{Text: "Template instruction", SemanticRole: "instruction_textbox"},
		{Text: "-1-", SemanticRole: "footer"},
	}}

	if issues := ValidateVisibleContentPreserved(before, after); len(issues) != 0 {
		t.Fatalf("non-body template parts were treated as content rewrite: %#v", issues)
	}
}

func TestValidateVisibleContentPreservedRejectsInsertedText(t *testing.T) {
	before := paperast.Snapshot{Nodes: []paperast.Node{{Text: "正文原文", SectionID: "body"}}}
	after := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "模板示例残留", SectionID: "body"},
		{Text: "正文原文", SectionID: "body"},
	}}

	if issues := ValidateVisibleContentPreserved(before, after); len(issues) != 1 {
		t.Fatalf("inserted visible text was not rejected: %#v", issues)
	}
}

func TestValidateVisibleContentPreservedAllowsSelectedTemplateSkeletonText(t *testing.T) {
	before := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "1 Introduction", SectionID: "body"},
		{Text: "Student body", SectionID: "body"},
	}}
	after := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "SCHOOL TEMPLATE", SectionID: "cover"},
		{Text: "1 Introduction", SectionID: "body"},
		{Text: "References", SectionID: "references"},
		{Text: "Student body", SectionID: "body"},
	}}
	template := paperast.Snapshot{Nodes: []paperast.Node{
		{Text: "SCHOOL TEMPLATE", SectionID: "cover"},
		{Text: "References", SectionID: "references"},
	}}

	if issues := ValidateVisibleContentPreservedWithTemplate(before, after, template); len(issues) != 0 {
		t.Fatalf("selected template skeleton text was treated as a rewrite: %#v", issues)
	}
}

func TestBuildHonorsExplicitContentNormalizationOverride(t *testing.T) {
	t.Setenv("CQRWST_ALLOW_CONTENT_NORMALIZATION", "true")

	contract := Build(templatecontract.Build(nil), paperast.Snapshot{Version: paperast.Version})

	if hasBlockedActionForTest(contract, "visible_content_rewrite") {
		t.Fatalf("visible content rewrite should not be listed as blocked when explicitly enabled: %#v", contract.Blocked)
	}
	if contract.Stats["content_normalization_override"] != true {
		t.Fatalf("override flag missing: %#v", contract.Stats)
	}
}

func TestValidateRejectsContractWithoutVerificationGate(t *testing.T) {
	t.Setenv("CQRWST_ALLOW_CONTENT_NORMALIZATION", "false")

	issues := Validate(Contract{
		Version: Version,
		Mode:    "template_driven_deterministic",
		Blocked: []BlockedAction{
			{Action: "visible_content_rewrite"},
			{Action: "ai_self_certified_compliance"},
		},
		Artifacts: []string{"template_rule_json", "paper_ast_snapshot", "repair_contract", "verify_result"},
	})

	if len(issues) == 0 {
		t.Fatal("Validate() issues = nil, want missing verification gate issue")
	}
}

func hasBlockedActionForTest(contract Contract, action string) bool {
	for _, blocked := range contract.Blocked {
		if blocked.Action == action {
			return true
		}
	}
	return false
}

func TestValidateVisibleContentPreservedKeywordNormalization(t *testing.T) {
	cases := []struct {
		name      string
		before    string
		after     string
		wantAllow bool
	}{
		{
			name:      "cn_trim_trailing_semicolon",
			before:    "关键词：PHP；ThinkPHP；PHPWeb；",
			after:     "关键词：PHP；ThinkPHP；PHPWeb",
			wantAllow: true,
		},
		{
			name:      "cn_sep_semicolon_to_comma",
			before:    "关键词：柔性直流输电；模块化多电平换流器；主从控制；下垂控制",
			after:     "关键词：柔性直流输电，模块化多电平换流器，主从控制，下垂控制",
			wantAllow: true,
		},
		{
			name:      "cn_sep_semicolon_to_fullwidth_and_double_space",
			before:    "关键词：柔性直流输电；模块化多电平换流器；主从控制",
			after:     "关键词：柔性直流输电\u3000模块化多电平换流器  主从控制",
			wantAllow: true,
		},
		{
			name:      "en_sep_semicolon_to_comma_space",
			before:    "Key words: Community type 2 diabetes; Cognitive level; Influencing factors",
			after:     "Key words: Community type 2 diabetes, Cognitive level, Influencing factors",
			wantAllow: true,
		},
		{
			name:      "cn_deleted_keyword_must_reject",
			before:    "关键词：PHP；ThinkPHP；PHPWeb",
			after:     "关键词：PHP；ThinkPHP",
			wantAllow: false,
		},
		{
			name:      "cn_modified_keyword_must_reject",
			before:    "关键词：PHP；ThinkPHP；PHPWeb",
			after:     "关键词：PHP；Laravel；PHPWeb",
			wantAllow: false,
		},
		{
			name:      "plain_body_rewrite_must_reject",
			before:    "本文研究了系统架构设计；性能测试；安全评估。",
			after:     "本文研究了系统架构设计；性能测试。",
			wantAllow: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: tc.before}}}
			after := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: tc.after}}}
			issues := ValidateVisibleContentPreservedWithAuthorizedRewrites(before, after, []AuthorizedTextRewrite{
				{Before: tc.before, After: tc.after, Reason: "academic_keywords_norm"},
			})
			gotAllow := len(issues) == 0
			if gotAllow != tc.wantAllow {
				t.Errorf("allow=%v want=%v issues=%+v", gotAllow, tc.wantAllow, issues)
			}
		})
	}
}

func TestValidateVisibleContentPreservedReferenceFullwidthDotAndBrackets(t *testing.T) {
	beforeStr := "[14] Liao X ,Zhang Y ,Xu J , et al.A Narrative Review［J］.Sedimentology, 1975, 2(3): 311-386．"
	afterStr := "[14] Liao X, Zhang Y, Xu J, et al.A Narrative Review[J].Sedimentology, 1975, 2(3): 311-386."
	before := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: beforeStr}}}
	after := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: afterStr}}}
	issues := ValidateVisibleContentPreservedWithAuthorizedRewrites(before, after, []AuthorizedTextRewrite{
		{Before: beforeStr, After: afterStr, Reason: "academic_reference_gb7714_punct"},
	})
	if len(issues) != 0 {
		t.Fatalf("expected fullwidth dot/brackets and EN comma spacing rewrite allowed, got %+v", issues)
	}
}

func TestValidateVisibleContentPreservedCoverBannerDisambiguate(t *testing.T) {
	before := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: "本科毕业论文/设计"}}}
	after := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: "本科毕业论文"}}}
	if issues := ValidateVisibleContentPreservedWithAuthorizedRewrites(before, after, []AuthorizedTextRewrite{
		{Before: "本科毕业论文/设计", After: "本科毕业论文", Reason: "cover_banner_disambiguate"},
	}); len(issues) != 0 {
		t.Fatalf("expected cover_banner_disambiguate allowed, got %+v", issues)
	}
	// 伪造 Reason 企图删除其他正文文字仍必须拦截
	badBefore := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: "这是正文重要结论与实验数据"}}}
	badAfter := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: "这是正文"}}}
	if issues := ValidateVisibleContentPreservedWithAuthorizedRewrites(badBefore, badAfter, []AuthorizedTextRewrite{
		{Before: "这是正文重要结论与实验数据", After: "这是正文", Reason: "cover_banner_disambiguate"},
	}); len(issues) == 0 {
		t.Fatalf("expected arbitrary rewrite with spoofed cover_banner_disambiguate reason rejected")
	}
}

func TestValidateVisibleContentPreservedDuplicateSemicolonCollapse(t *testing.T) {
	beforeStr := "[6] 廖艳. 自我管理[C]//学会. 论文集(第四册). 广西壮族自治区南溪山医院;;2025:285-288."
	afterStr := "[6] 廖艳. 自我管理[C]//学会. 论文集(第四册). 广西壮族自治区南溪山医院;2025:285-288."
	before := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: beforeStr}}}
	after := paperast.Snapshot{Version: paperast.Version, Nodes: []paperast.Node{{NodeType: "paragraph", Text: afterStr}}}
	if issues := ValidateVisibleContentPreservedWithAuthorizedRewrites(before, after, []AuthorizedTextRewrite{
		{Before: beforeStr, After: afterStr, Reason: "academic_reference_gb7714_punct"},
	}); len(issues) != 0 {
		t.Fatalf("expected duplicate semicolon collapse allowed, got %+v", issues)
	}
}
