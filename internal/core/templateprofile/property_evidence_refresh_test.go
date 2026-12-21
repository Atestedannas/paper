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

func TestApplyFormatRulesRefreshesPropertyEvidenceAndReviewRequired(t *testing.T) {
	initial := StyleRule{
		Label:          "body_start",
		ReviewRequired: true,
		BeforeLines:    "50",
		AfterLines:     "50",
		PropertyEvidence: map[string]PropertyEvidence{
			"FontEastAsia":      {State: "conflicting_samples", Source: "template_samples"},
			"FontEastAsiaTheme": {State: "unresolved", Source: "unresolved_font_theme"},
			"FontASCII":         {State: "conflicting_samples", Source: "template_samples"},
			"FontASCIITheme":    {State: "unresolved", Source: "unresolved_font_theme"},
			"FontHAnsi":         {State: "conflicting_samples", Source: "template_samples"},
			"FontHAnsiTheme":    {State: "unresolved", Source: "unresolved_font_theme"},
			"FontSizeHalfPt":    {State: "conflicting_samples", Source: "template_samples"},
			"Bold":              {State: "conflicting_samples", Source: "template_samples"},
			"Italic":            {State: "conflicting_samples", Source: "template_samples"},
			"Alignment":         {State: "conflicting_samples", Source: "template_samples"},
			"Line":              {State: "conflicting_samples", Source: "template_samples"},
			"LineRule":          {State: "conflicting_samples", Source: "template_samples"},
			"BeforeLines":       {State: "conflicting_samples", Source: "template_samples"},
			"AfterLines":        {State: "conflicting_samples", Source: "template_samples"},
		},
	}

	t.Run("full_override_clears_review_and_refreshes_evidence", func(t *testing.T) {
		p := &Profile{Styles: map[string]StyleRule{"body_start": initial}}
		rulesJSON := `{"body":{"font_name":"宋体","font_name_latin":"Times New Roman","font_size_pt":12,"bold":false,"italic":false,"alignment":"justify","line_space":"fixed","line_space_value":20,"paragraph_before_twips":120,"paragraph_after_twips":60}}`
		if err := ApplyFormatRules(p, rulesJSON); err != nil {
			t.Fatalf("ApplyFormatRules error = %v", err)
		}
		got := p.Styles["body_start"]
		if got.ReviewRequired {
			t.Fatalf("expected ReviewRequired=false after overriding all blocked fields, got true; evidence=%+v", got.PropertyEvidence)
		}
		if got.BeforeLines != "" || got.AfterLines != "" {
			t.Fatalf("expected conflicting BeforeLines/AfterLines cleared by twips override, got %q/%q", got.BeforeLines, got.AfterLines)
		}
		if exe, blocked := ExecutableStyle(got); len(blocked) != 0 || exe.FontEastAsia != "宋体" || exe.FontASCII != "Times New Roman" || exe.FontSizeHalfPt != "24" || exe.Alignment != "both" || exe.Line != "400" || exe.LineRule != "exact" || exe.BeforeTwips != "120" || exe.AfterTwips != "60" {
			t.Fatalf("ExecutableStyle mismatch: exe=%+v blocked=%v", exe, blocked)
		}
		if !strings.HasPrefix(got.BoldEvidence, "explicit_requirement:") || !strings.HasPrefix(got.ItalicEvidence, "explicit_requirement:") {
			t.Fatalf("expected explicit Bold/Italic evidence, got bold=%q italic=%q", got.BoldEvidence, got.ItalicEvidence)
		}
		if initial.PropertyEvidence["FontEastAsia"].State != "conflicting_samples" {
			t.Fatalf("caller initial map mutated: %+v", initial.PropertyEvidence["FontEastAsia"])
		}
	})

	t.Run("partial_override_retains_unrelated_blocking", func(t *testing.T) {
		p := &Profile{Styles: map[string]StyleRule{"body_start": initial}}
		if err := ApplyFormatRules(p, `{"body":{"font_name":"黑体"}}`); err != nil {
			t.Fatalf("ApplyFormatRules error = %v", err)
		}
		got := p.Styles["body_start"]
		if !got.ReviewRequired {
			t.Fatalf("expected ReviewRequired=true when unrelated blocks remain")
		}
		if _, blocked := ExecutableStyle(got); len(blocked) == 0 {
			t.Fatalf("expected remaining blocked properties")
		}
		if got.PropertyEvidence["FontEastAsia"].State != "resolved" || got.PropertyEvidence["FontEastAsia"].Value != "黑体" {
			t.Fatalf("expected FontEastAsia resolved, got %+v", got.PropertyEvidence["FontEastAsia"])
		}
	})

	t.Run("noop_override_keeps_rule_identical", func(t *testing.T) {
		p := &Profile{Styles: map[string]StyleRule{"body_start": initial}}
		if err := ApplyFormatRules(p, `{"body":{}}`); err != nil {
			t.Fatalf("ApplyFormatRules error = %v", err)
		}
		if !reflect.DeepEqual(p.Styles["body_start"], initial) {
			t.Fatalf("expected empty override to keep rule identical, got %#v", p.Styles["body_start"])
		}
	})
}

func TestCrossCheckExplicitRulesClearsSupersededPartnersAndRefreshesReview(t *testing.T) {
	t.Run("clears_theme_and_twips_partners_and_refreshes_review", func(t *testing.T) {
		profile := &Profile{
			Styles: map[string]StyleRule{
				"body": {
					Label:          "body",
					ReviewRequired: true,
					FontEastAsia:   "黑体",
					FirstLineTwips: "420",
					HangingTwips:   "420",
					BeforeTwips:    "240",
					AfterTwips:     "240",
					PropertyEvidence: map[string]PropertyEvidence{
						"FontEastAsia":      {Value: "黑体", State: "resolved", Source: "template_samples"},
						"FontEastAsiaTheme": {State: "unresolved", Source: "unresolved_font_theme"},
						"FontASCIITheme":    {State: "unresolved", Source: "unresolved_font_theme"},
						"FontHAnsiTheme":    {State: "unresolved", Source: "unresolved_font_theme"},
						"FirstLineTwips":    {State: "conflicting_samples", Source: "template_samples"},
						"HangingTwips":      {State: "conflicting_samples", Source: "template_samples"},
						"BeforeTwips":       {State: "conflicting_samples", Source: "template_samples"},
						"AfterTwips":        {State: "conflicting_samples", Source: "template_samples"},
					},
				},
				"references": {
					Label:          "references",
					ReviewRequired: true,
					FirstLineTwips: "420",
					LeftTwips:      "420",
					PropertyEvidence: map[string]PropertyEvidence{
						"FirstLineChars": {State: "conflicting_samples", Source: "template_samples"},
						"FirstLineTwips": {State: "conflicting_samples", Source: "template_samples"},
						"LeftTwips":      {State: "conflicting_samples", Source: "template_samples"},
					},
				},
			},
		}
		bindings := []CalloutRoleBinding{
			{
				Role:        "body",
				CalloutText: "正文：宋体，Times New Roman，首行缩进2字符，悬挂缩进2字符，段前1行，段后1行",
				Parsed: CalloutParsedRule{
					FontEastAsia:   "宋体",
					FontASCII:      "Times New Roman",
					FirstLineChars: "200",
					HangingChars:   "200",
					BeforeLines:    "100",
					AfterLines:     "100",
				},
			},
			{
				Role:        "references",
				CalloutText: "参考文献：左缩进2字符",
				Parsed: CalloutParsedRule{
					LeftChars: "200",
				},
			},
		}
		CrossCheckExplicitRulesAgainstSamples(profile, bindings)

		body := profile.Styles["body"]
		if body.ReviewRequired {
			t.Fatalf("expected body ReviewRequired=false after cross-check overrides, got true; ev=%+v", body.PropertyEvidence)
		}
		if _, blocked := ExecutableStyle(body); len(blocked) != 0 {
			t.Fatalf("expected no blocked fields on body, got %v", blocked)
		}
		for _, partner := range []string{"FirstLineTwips", "HangingTwips", "BeforeTwips", "AfterTwips"} {
			if body.PropertyEvidence[partner].State != "observed" {
				t.Fatalf("expected %s downgraded to observed, got %+v", partner, body.PropertyEvidence[partner])
			}
		}

		refs := profile.Styles["references"]
		if refs.ReviewRequired {
			t.Fatalf("expected references ReviewRequired=false after LeftChars override, got true; ev=%+v", refs.PropertyEvidence)
		}
		if refs.FirstLineTwips != "" || refs.PropertyEvidence["FirstLineTwips"].State != "resolved" {
			t.Fatalf("expected references FirstLineTwips cleared & resolved, got val=%q ev=%+v", refs.FirstLineTwips, refs.PropertyEvidence["FirstLineTwips"])
		}
		if refs.PropertyEvidence["LeftTwips"].State != "observed" {
			t.Fatalf("expected references LeftTwips observed, got %+v", refs.PropertyEvidence["LeftTwips"])
		}
	})

	t.Run("protects_explicit_and_user_reviewed_partner_evidence", func(t *testing.T) {
		profile := &Profile{
			Styles: map[string]StyleRule{
				"body": {
					Label:          "body",
					ReviewRequired: true,
					FirstLineTwips: "420",
					PropertyEvidence: map[string]PropertyEvidence{
						"FirstLineTwips": {State: "conflict", Source: "explicit_requirement: 学校明文缩进冲突"},
					},
				},
				"references": {
					Label:          "references",
					LeftTwips:      "420",
					FirstLineTwips: "240",
					PropertyEvidence: map[string]PropertyEvidence{
						"LeftTwips":      {State: "unresolved", Source: "user_reviewed_requirement:r1"},
						"FirstLineTwips": {State: "resolved", Value: "240", Source: "user_reviewed_requirement:r2"},
					},
				},
			},
		}
		bindings := []CalloutRoleBinding{
			{Role: "body", CalloutText: "正文：首行缩进2字符", Parsed: CalloutParsedRule{FirstLineChars: "200"}},
			{Role: "references", CalloutText: "参考文献：左缩进2字符", Parsed: CalloutParsedRule{LeftChars: "200"}},
		}
		CrossCheckExplicitRulesAgainstSamples(profile, bindings)

		body := profile.Styles["body"]
		if !body.ReviewRequired || body.PropertyEvidence["FirstLineTwips"].State != "conflict" {
			t.Fatalf("expected explicit_requirement conflict preserved on body, got ReviewRequired=%v ev=%+v", body.ReviewRequired, body.PropertyEvidence["FirstLineTwips"])
		}
		refs := profile.Styles["references"]
		if refs.FirstLineTwips != "240" || refs.PropertyEvidence["LeftTwips"].Source != "user_reviewed_requirement:r1" {
			t.Fatalf("expected user_reviewed_requirement preserved on references, got %+v", refs)
		}
	})
}

func TestRecoverDominantRunPropertiesRefreshesBoldEvidenceAndTheme(t *testing.T) {
	rule := StyleRule{
		Label:        "body",
		BoldEvidence: "mixed_run_emphasis",
		PropertyEvidence: map[string]PropertyEvidence{
			"FontEastAsia":      {State: "mixed", Source: "run_mix"},
			"FontEastAsiaTheme": {State: "unresolved", Source: "unresolved_font_theme"},
		},
		RunStyles: []ResolvedRun{
			{Text: "这是一段很长的正文主体内容用来构成多数权重", Style: StyleRule{FontEastAsia: "宋体", BoldSet: true, Bold: false}},
			{Text: "强调", Style: StyleRule{FontEastAsia: "黑体", BoldSet: true, Bold: true}},
		},
	}
	recoverDominantRunProperties(&rule)
	if rule.FontEastAsia != "宋体" || rule.PropertyEvidence["FontEastAsiaTheme"].State != "unspecified" {
		t.Fatalf("expected dominant font recovered & theme cleared, got font=%q theme=%+v", rule.FontEastAsia, rule.PropertyEvidence["FontEastAsiaTheme"])
	}
	if !rule.BoldSet || rule.Bold || rule.BoldEvidence != "dominant_run_nonbold" {
		t.Fatalf("expected dominant nonbold recovered, got bold=%v set=%v ev=%q", rule.Bold, rule.BoldSet, rule.BoldEvidence)
	}
	if ev := rule.PropertyEvidence["Bold"]; ev.State != "resolved" || ev.Value != "false" || ev.Source != "dominant_run_nonbold" {
		t.Fatalf("expected PropertyEvidence[Bold] synced, got %+v", ev)
	}
}

func TestCalloutBindingsClearsSupersededIndentAndSpacingPartners(t *testing.T) {
	profile := &Profile{
		Styles: map[string]StyleRule{
			"body": {
				Label:          "body",
				FirstLineTwips: "420",
				BeforeTwips:    "200",
				AfterTwips:     "200",
				PropertyEvidence: map[string]PropertyEvidence{
					"FirstLineTwips": {State: "conflicting_samples", Source: "template_samples"},
					"BeforeTwips":    {State: "conflicting_samples", Source: "template_samples"},
					"AfterTwips":     {State: "conflicting_samples", Source: "template_samples"},
				},
			},
			"references": {
				Label:          "references",
				FirstLineTwips: "420",
				LeftTwips:      "420",
				HangingTwips:   "420",
				PropertyEvidence: map[string]PropertyEvidence{
					"FirstLineTwips": {State: "conflicting_samples", Source: "template_samples"},
					"LeftTwips":      {State: "conflicting_samples", Source: "template_samples"},
					"HangingTwips":   {State: "conflicting_samples", Source: "template_samples"},
				},
			},
		},
	}
	bindings := []CalloutRoleBinding{
		{
			Role:        "body",
			CalloutText: "正文：首行缩进2字符，段前1行，段后1行",
			Parsed:      CalloutParsedRule{FirstLineChars: "200", BeforeLines: "100", AfterLines: "100"},
		},
		{
			Role:        "references",
			CalloutText: "参考文献：左缩进2字符，悬挂缩进2字符",
			Parsed:      CalloutParsedRule{LeftChars: "200", HangingChars: "200"},
		},
	}
	applyCalloutBindingsToStyles(profile, bindings)

	body := profile.Styles["body"]
	for _, partner := range []string{"FirstLineTwips", "BeforeTwips", "AfterTwips"} {
		if body.PropertyEvidence[partner].State != "observed" {
			t.Fatalf("expected body %s observed, got %+v", partner, body.PropertyEvidence[partner])
		}
	}
	refs := profile.Styles["references"]
	if refs.FirstLineTwips != "" || refs.PropertyEvidence["FirstLineTwips"].State != "resolved" {
		t.Fatalf("expected refs FirstLineTwips cleared & resolved, got val=%q ev=%+v", refs.FirstLineTwips, refs.PropertyEvidence["FirstLineTwips"])
	}
	if refs.PropertyEvidence["LeftTwips"].State != "observed" || refs.PropertyEvidence["HangingTwips"].State != "observed" {
		t.Fatalf("expected refs LeftTwips/HangingTwips observed, got %+v / %+v", refs.PropertyEvidence["LeftTwips"], refs.PropertyEvidence["HangingTwips"])
	}
}

func TestSyncHeading1AndBodyStartClonesPropertyEvidenceMap(t *testing.T) {
	styles := map[string]StyleRule{
		"heading_1": {
			Label:            "heading_1",
			FontEastAsia:     "黑体",
			PropertyEvidence: map[string]PropertyEvidence{"FontEastAsia": {State: "resolved", Value: "黑体", Source: "template_samples"}},
		},
		"abstract_cn": {
			Label:            "abstract_cn",
			FontEastAsia:     "黑体",
			PropertyEvidence: map[string]PropertyEvidence{"FontEastAsia": {State: "resolved", Value: "黑体", Source: "template_samples"}},
		},
	}
	syncHeading1AndBodyStart(styles)

	bs := styles["body_start"]
	bs.PropertyEvidence["Alignment"] = PropertyEvidence{State: "resolved", Value: "center", Source: "test"}
	if _, leaked := styles["heading_1"].PropertyEvidence["Alignment"]; leaked {
		t.Fatalf("body_start PropertyEvidence map shared with heading_1")
	}

	at := styles["abstract_title"]
	at.PropertyEvidence["Alignment"] = PropertyEvidence{State: "resolved", Value: "center", Source: "test"}
	if _, leaked := styles["abstract_cn"].PropertyEvidence["Alignment"]; leaked {
		t.Fatalf("abstract_title PropertyEvidence map shared with abstract_cn")
	}
}

func TestApplyBodyRequirementsSyncsBoldAndSupersededPartners(t *testing.T) {
	t.Run("resolved_bold_and_superseded_partners", func(t *testing.T) {
		p := &Profile{
			Styles: map[string]StyleRule{
				"body": {
					Label:          "body",
					FirstLineTwips: "420",
					PropertyEvidence: map[string]PropertyEvidence{
						"FontEastAsiaTheme": {State: "unresolved", Source: "unresolved_font_theme"},
						"FirstLineTwips":    {State: "conflicting_samples", Source: "template_samples"},
					},
				},
			},
		}
		applyBodyRequirements(p, []string{"正文采用宋体小四号，首行缩进2字符，正文不加粗。"})
		body := p.Styles["body"]
		if !body.BoldSet || body.Bold || body.BoldEvidence == "" {
			t.Fatalf("expected body Bold=false, got bold=%v set=%v ev=%q", body.Bold, body.BoldSet, body.BoldEvidence)
		}
		boldEv := body.PropertyEvidence["Bold"]
		if boldEv.State != "resolved" || boldEv.Value != "false" || !strings.HasPrefix(boldEv.Source, "explicit_requirement:") {
			t.Fatalf("expected PropertyEvidence[Bold] resolved explicit_requirement, got %+v", boldEv)
		}
		if body.PropertyEvidence["FontEastAsiaTheme"].State != "unspecified" {
			t.Fatalf("expected FontEastAsiaTheme cleared, got %+v", body.PropertyEvidence["FontEastAsiaTheme"])
		}
		if body.PropertyEvidence["FirstLineTwips"].State != "observed" {
			t.Fatalf("expected FirstLineTwips observed, got %+v", body.PropertyEvidence["FirstLineTwips"])
		}
	})

	t.Run("conflicting_bold_sets_property_evidence_and_review_required", func(t *testing.T) {
		p := &Profile{
			Styles: map[string]StyleRule{
				"body": {
					Label:   "body",
					Bold:    true,
					BoldSet: true,
				},
			},
		}
		applyBodyRequirements(p, []string{"正文不加粗。"})
		body := p.Styles["body"]
		if body.BoldSet || !body.ReviewRequired || body.PropertyEvidence["Bold"].State != "conflict" {
			t.Fatalf("expected Bold conflict & ReviewRequired=true, got boldSet=%v review=%v ev=%+v", body.BoldSet, body.ReviewRequired, body.PropertyEvidence["Bold"])
		}
	})
}

func TestAnnotatedTOCConflictSetsReviewRequired(t *testing.T) {
	profile := &Profile{
		Styles: map[string]StyleRule{
			"toc_entry": {
				Label: "toc_entry",
				Sources: []StyleSource{
					{ParagraphIndex: 1},
					{ParagraphIndex: 2},
				},
			},
		},
	}
	entries := map[int]annotatedTOCEntry{
		0: {index: 0, level: 1, font: "宋体", size: "24", source: "one"},
		1: {index: 1, level: 1, font: "黑体", size: "24", source: "two"},
	}
	applyAnnotatedTOCRequirements(profile, entries)
	got := profile.Styles["toc_entry"]
	if !got.ReviewRequired {
		t.Fatalf("expected conflicting annotated TOC to set ReviewRequired=true")
	}
	if _, blocked := ExecutableStyle(got); len(blocked) == 0 {
		t.Fatalf("expected blocked properties on conflicting annotated TOC")
	}
}

func TestApplyReviewedRequirementsRefreshesReviewRequired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ref.docx")
	raw := []byte("synthetic reference bytes for review refresh test")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	refSHA := fmt.Sprintf("%x", sha256.Sum256(raw))
	tplSHA := strings.Repeat("d", 64)

	t.Run("resolving_last_blocker_clears_review_required", func(t *testing.T) {
		profile := &Profile{
			TemplateSHA: tplSHA,
			Styles: map[string]StyleRule{
				"toc_entry": {
					Label:          "toc_entry",
					ReviewRequired: true,
					Alignment:      "distribute",
					PropertyEvidence: map[string]PropertyEvidence{
						"Alignment": {State: "unresolved", Source: "manual_toc_representation"},
					},
				},
			},
		}
		pack := &ReviewedRulePack{
			Version:              ReviewedRequirementsVersion,
			SchoolTemplateSHA256: tplSHA,
			ReferencePath:        path,
			ReferenceSHA256:      refSHA,
			ApprovalPolicy:       ReviewedApprovalPolicy,
			Rules: []ReviewedRule{
				{
					ID:            "fix-toc-align",
					StyleKey:      "toc_entry",
					Role:          "toc_entry",
					EvidencePaths: []string{"/w:document/w:body/w:p[1]"},
					Properties:    map[string]json.RawMessage{"Alignment": json.RawMessage(`"both"`)},
				},
			},
		}
		if err := ApplyReviewedRequirements(profile, pack); err != nil {
			t.Fatalf("ApplyReviewedRequirements error = %v", err)
		}
		if profile.Styles["toc_entry"].ReviewRequired {
			t.Fatalf("expected ReviewRequired=false after resolving last blocker, got true; ev=%+v", profile.Styles["toc_entry"].PropertyEvidence)
		}
	})

	t.Run("retains_review_required_when_other_blocker_remains", func(t *testing.T) {
		profile := &Profile{
			TemplateSHA: tplSHA,
			Styles: map[string]StyleRule{
				"toc_entry": {
					Label:          "toc_entry",
					ReviewRequired: true,
					Alignment:      "distribute",
					PropertyEvidence: map[string]PropertyEvidence{
						"Alignment":      {State: "unresolved", Source: "manual_toc_representation"},
						"FontSizeHalfPt": {State: "conflicting_samples", Source: "template_samples"},
					},
				},
			},
		}
		pack := &ReviewedRulePack{
			Version:              ReviewedRequirementsVersion,
			SchoolTemplateSHA256: tplSHA,
			ReferencePath:        path,
			ReferenceSHA256:      refSHA,
			ApprovalPolicy:       ReviewedApprovalPolicy,
			Rules: []ReviewedRule{
				{
					ID:            "fix-toc-align",
					StyleKey:      "toc_entry",
					Role:          "toc_entry",
					EvidencePaths: []string{"/w:document/w:body/w:p[1]"},
					Properties:    map[string]json.RawMessage{"Alignment": json.RawMessage(`"both"`)},
				},
			},
		}
		if err := ApplyReviewedRequirements(profile, pack); err != nil {
			t.Fatalf("ApplyReviewedRequirements error = %v", err)
		}
		if !profile.Styles["toc_entry"].ReviewRequired {
			t.Fatalf("expected ReviewRequired=true when FontSizeHalfPt conflict remains")
		}
	})
}
