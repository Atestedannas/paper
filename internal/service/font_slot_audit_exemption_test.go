package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFontSlotAuditExemptionForUnusedNonExplicitSlots(t *testing.T) {
	makeProfile := func(hansiSource string) *templateprofile.Profile {
		return &templateprofile.Profile{
			Styles: map[string]templateprofile.StyleRule{
				"heading_2": {
					Label:          "heading_2",
					FontEastAsia:   "黑体",
					FontASCII:      "Times New Roman",
					FontSizeHalfPt: "30",
					ReviewRequired: true,
					PropertyEvidence: map[string]templateprofile.PropertyEvidence{
						"FontEastAsia":   {Value: "黑体", State: "resolved", Source: "template_samples"},
						"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "template_samples"},
						"FontSizeHalfPt": {Value: "30", State: "resolved", Source: "template_samples"},
						"FontHAnsi":      {State: "unresolved", Source: hansiSource},
					},
				},
			},
		}
	}
	makeSnapshot := func(text string) paperast.Snapshot {
		return paperast.Snapshot{
			Nodes: []paperast.Node{
				{
					NodeID:       "P:H201",
					SourcePart:   "word/document.xml",
					Text:         text,
					SemanticRole: "heading_2",
					EffectiveStyle: &templateprofile.StyleRule{
						FontEastAsia:   "黑体",
						FontASCII:      "Times New Roman",
						FontSizeHalfPt: "30",
						RunStyles: []templateprofile.ResolvedRun{
							{Text: text},
						},
					},
				},
			},
		}
	}

	t.Run("unused_template_samples_hansi_becomes_not_applicable", func(t *testing.T) {
		profile := makeProfile("template_samples")
		plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{
			{NodeID: "P:H201", Role: "heading_2", Trusted: true},
		})
		snap := makeSnapshot("1.1 研究背景与意义")
		audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snap, snap, snap, "sha1", "sha1", &PythonVisualReport{VisualVerdict: "pass"})

		foundHansi := false
		for _, e := range audit.Entries {
			if e.RuleID == "style.heading_2.FontHAnsi" {
				foundHansi = true
				if e.Verification != "not_applicable" || e.Execution != "skipped" {
					t.Fatalf("expected FontHAnsi verification=not_applicable/skipped, got %+v", e)
				}
			}
		}
		if !foundHansi {
			t.Fatalf("expected style.heading_2.FontHAnsi entry in audit")
		}
		if audit.NeedsReview {
			t.Fatalf("expected audit.NeedsReview=false when only unused template_samples FontHAnsi is blocked; entries=%+v", audit.Entries)
		}
	})

	t.Run("real_high_ansi_glyph_remains_review", func(t *testing.T) {
		profile := makeProfile("template_samples")
		plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{
			{NodeID: "P:H201", Role: "heading_2", Trusted: true},
		})
		snap := makeSnapshot("1.1 café 系统分析")
		audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snap, snap, snap, "sha1", "sha1", &PythonVisualReport{VisualVerdict: "pass"})

		for _, e := range audit.Entries {
			if e.RuleID == "style.heading_2.FontHAnsi" {
				if e.Verification != "review" {
					t.Fatalf("expected café paragraph FontHAnsi verification=review, got %+v", e)
				}
				return
			}
		}
		t.Fatalf("expected style.heading_2.FontHAnsi entry")
	})

	t.Run("explicit_or_user_reviewed_conflict_remains_review", func(t *testing.T) {
		for _, src := range []string{"explicit_requirement: 西文字体冲突", "user_reviewed_requirement:r1"} {
			profile := makeProfile(src)
			plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{
				{NodeID: "P:H201", Role: "heading_2", Trusted: true},
			})
			snap := makeSnapshot("1.1 研究背景")
			audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snap, snap, snap, "sha1", "sha1", &PythonVisualReport{VisualVerdict: "pass"})

			matched := false
			for _, e := range audit.Entries {
				if e.RuleID == "style.heading_2.FontHAnsi" {
					matched = true
					if e.Verification != "review" {
						t.Fatalf("source %q: expected FontHAnsi verification=review, got %+v", src, e)
					}
				}
			}
			if !matched || !audit.NeedsReview {
				t.Fatalf("source %q: expected review retained, matched=%v needsReview=%v", src, matched, audit.NeedsReview)
			}
		}
	})
}
