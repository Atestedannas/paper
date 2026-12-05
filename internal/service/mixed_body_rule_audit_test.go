package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMixedBodyAuditRetainsUnusedFontRequirementAsNotApplicable(t *testing.T) {
	rule := templateprofile.StyleRule{FontHAnsi: "Times New Roman"}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": rule}}
	actual := templateprofile.StyleRule{FontHAnsi: "Courier New", RunStyles: []templateprofile.ResolvedRun{{Text: "中文 JavaScript16。"}}}
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:A", Text: "中文 JavaScript16。", SourcePart: "word/document.xml", EffectiveStyle: &actual}}}
	plan := []templateapply.FormatPlanItem{{NodeID: "P:A", Role: "body", RuleKey: "body", Apply: true, PreserveRunSemantics: true}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "", nil)
	if len(audit.Entries) != 1 {
		t.Fatalf("buildWorkflowRuleAudit(unused HAnsi) entries=%+v, want one retained requirement", audit.Entries)
	}
	entry := audit.Entries[0]
	if entry.Verification != "not_applicable" || entry.Expected != "Times New Roman" || entry.Actual != "Courier New" || entry.Reason == "" {
		t.Errorf("buildWorkflowRuleAudit(unused HAnsi) entry=%+v, want not_applicable retaining expected/actual and reason", entry)
	}
	if source, ok := entry.Source.(map[string]any); !ok || source["font_slot_evidence"] == nil {
		t.Errorf("buildWorkflowRuleAudit(unused HAnsi) source=%+v, want applicability evidence retained", entry.Source)
	}
}

func TestMixedBodyAuditDoesNotWaiveWrongOrUncertainFonts(t *testing.T) {
	for _, tc := range []struct {
		name, key, wantStatus string
		mixed                 bool
		expected, actual      templateprofile.StyleRule
	}{
		{name: "real high ANSI error", key: "font_hansi", wantStatus: "fail", mixed: true, expected: templateprofile.StyleRule{FontHAnsi: "Times New Roman"}, actual: templateprofile.StyleRule{FontHAnsi: "Courier New", RunStyles: []templateprofile.ResolvedRun{{Text: "café —", Style: templateprofile.StyleRule{FontHint: "default"}}}}},
		{name: "unknown scope", key: "font_hansi", wantStatus: "review", mixed: true, expected: templateprofile.StyleRule{FontHAnsi: "Times New Roman"}, actual: templateprofile.StyleRule{RunStyles: []templateprofile.ResolvedRun{{Text: "中文", FontScope: "unknown"}}}},
		{name: "unknown script", key: "font_hansi", wantStatus: "review", mixed: true, expected: templateprofile.StyleRule{FontHAnsi: "Times New Roman"}, actual: templateprofile.StyleRule{RunStyles: []templateprofile.ResolvedRun{{Text: "العربية"}}}},
		{name: "language-sensitive accent", key: "font_hansi", wantStatus: "review", mixed: true, expected: templateprofile.StyleRule{FontHAnsi: "Times New Roman"}, actual: templateprofile.StyleRule{RunStyles: []templateprofile.ResolvedRun{{Text: "é", Style: templateprofile.StyleRule{FontHint: "eastAsia"}}}}},
		{name: "TNR reroutes Chinese", key: "font_east_asia", wantStatus: "fail", mixed: true, expected: templateprofile.StyleRule{FontEastAsia: "宋体"}, actual: templateprofile.StyleRule{FontEastAsia: "Times New Roman", RunStyles: []templateprofile.ResolvedRun{{Text: "中文", Style: templateprofile.StyleRule{FontEastAsia: "Times New Roman", FontASCII: "Calibri", FontHAnsi: "Calibri"}}}}},
		{name: "missing run observations", key: "font_hansi", wantStatus: "review", mixed: true, expected: templateprofile.StyleRule{FontHAnsi: "Times New Roman"}},
		{name: "ordinary plan unchanged", key: "font_hansi", wantStatus: "fail", expected: templateprofile.StyleRule{FontHAnsi: "Times New Roman"}, actual: templateprofile.StyleRule{FontHAnsi: "Courier New", RunStyles: []templateprofile.ResolvedRun{{Text: "中文"}}}},
		{name: "complex slot unchanged", key: "font_cs", wantStatus: "fail", mixed: true, expected: templateprofile.StyleRule{FontCS: "Arial"}, actual: templateprofile.StyleRule{FontCS: "Calibri", RunStyles: []templateprofile.ResolvedRun{{Text: "123", FontScope: "complex"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": tc.expected}}
			snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:A", Text: "unchanged text", SourcePart: "word/document.xml", EffectiveStyle: &tc.actual}}}
			plan := []templateapply.FormatPlanItem{{NodeID: "P:A", Role: "body", RuleKey: "body", Apply: true, PreserveRunSemantics: tc.mixed}}
			audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "", nil)
			if len(audit.Entries) != 1 || audit.Entries[0].RuleID != "style.body."+tc.key || audit.Entries[0].Verification != tc.wantStatus {
				t.Errorf("buildWorkflowRuleAudit(%s) entries=%+v, want %s=%s", tc.name, audit.Entries, tc.key, tc.wantStatus)
			}
		})
	}
}

func TestMixedBodyAuditKeepsUnwrittenEmphasisAndHintUnderReview(t *testing.T) {
	for _, actualBold := range []bool{false, true} {
		rule := templateprofile.StyleRule{BoldSet: true, ItalicSet: true, FontHint: "eastAsia"}
		actual := templateprofile.StyleRule{Bold: actualBold, BoldSet: true, ItalicSet: true, FontHint: "eastAsia"}
		profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": rule}}
		snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:A", Text: "局部强调 English", SourcePart: "word/document.xml", EffectiveStyle: &actual}}}
		plan := []templateapply.FormatPlanItem{{NodeID: "P:A", Role: "body", RuleKey: "body", Apply: true, PreserveRunSemantics: true}}
		audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "", nil)
		if len(audit.Entries) != 3 {
			t.Fatalf("buildWorkflowRuleAudit(preserved emphasis/hint) entries=%+v, want three retained requirements", audit.Entries)
		}
		for _, entry := range audit.Entries {
			if entry.Verification != "review" || entry.Reason == "" || entry.Expected == nil || entry.Actual == nil {
				t.Errorf("buildWorkflowRuleAudit(preserved emphasis/hint, bold=%t)=%+v, want review even when the aggregate happens to match", actualBold, entry)
			}
		}
	}
}

// This opt-in check uses the private converted CQIE sample and reviewed template,
// with hashes bound to the archived user provenance. It is not human acceptance.
func TestRealCQIEMixedFontRuleAudit(t *testing.T) {
	input, template, output, reportPath := os.Getenv("PAPER_CQIE_AUDIT_INPUT"), os.Getenv("PAPER_CQIE_AUDIT_TEMPLATE"), os.Getenv("PAPER_CQIE_AUDIT_OUTPUT"), os.Getenv("PAPER_CQIE_AUDIT_REPORT")
	if input == "" && template == "" && output == "" && reportPath == "" {
		t.Skip("set PAPER_CQIE_AUDIT_INPUT, TEMPLATE, OUTPUT and REPORT to the bound local CQIE artifacts")
	}
	if input == "" || template == "" || output == "" || reportPath == "" {
		t.Fatal("all four PAPER_CQIE_AUDIT paths are required")
	}
	hash := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if got := hash(input); got != "170f3b6433ff87796f5c8e5473b680c92c619267af6bbf35df13bff567c4687c" {
		t.Fatalf("CQIE source SHA256=%s, want provenance-bound converted original", got)
	}
	if got := hash(template); got != "9d0b07c8ef72a1b26f0ce6b3ebde2891c19ef2d46ff0c49ebf91f33275fd0c1b" {
		t.Fatalf("CQIE template SHA256=%s, want user-reviewed template", got)
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	before, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	final, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	plan := templateapply.BuildRoleFormatPlan(profile, roleclassify.Freeze(roleclassify.EnforceDocumentTree(before.Nodes)))
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, before, final, final, hash(output), "", nil)
	former := map[string][]string{
		"p:9cf8ca06ae80:002": {"font_hansi"}, "p:6067f48d16aa:001": {"font_hansi"}, "p:514b8b81bebc:001": {"font_hansi"},
		"p:8e8606a31ad9:001": {"font_hansi"}, "p:d93a57f623aa:001": {"font_hansi"}, "p:9960c2763629:001": {"font_hansi"},
		"p:9569ab3c395a:001": {"font_hansi"}, "p:8bac4349ec29:001": {"font_hansi"}, "p:eb280791e156:001": {"font_hansi"},
		"p:f8b46b61f628:001": {"font_hansi"}, "p:10ab09d2c5fd:001": {"font_hansi"}, "p:835f593b67cc:001": {"font_hansi"},
		"p:67f298f04bd4:001": {"font_ascii", "font_hansi"},
	}
	matched := []workflowRuleTrace{}
	for nodeID, keys := range former {
		for _, key := range keys {
			found := 0
			for _, entry := range audit.Entries {
				if entry.NodeID == nodeID && entry.RuleID == "style.body."+key {
					found++
					matched = append(matched, entry)
					if entry.Verification != "not_applicable" || entry.Expected != "Times New Roman" || entry.Reason == "" {
						t.Errorf("CQIE former font trace %s/%s=%+v, want retained not_applicable requirement", nodeID, key, entry)
					}
				}
			}
			if found != 1 {
				t.Errorf("CQIE former font trace %s/%s count=%d, want exactly one", nodeID, key, found)
			}
		}
	}
	for _, entry := range audit.Entries {
		if entry.Plan != nil && entry.Plan.PreserveRunSemantics && (strings.HasSuffix(entry.RuleID, ".bold") || strings.HasSuffix(entry.RuleID, ".italic") || strings.HasSuffix(entry.RuleID, ".font_hint")) && entry.Verification != "review" {
			t.Errorf("CQIE preserved emphasis/hint=%+v, want review", entry)
		}
	}
	report := map[string]any{"scope": "real_CQIE_service_audit_consistency_not_human_acceptance", "source": input, "source_sha256": hash(input), "template": template, "template_sha256": hash(template), "output": output, "output_sha256": hash(output), "former_font_traces": matched, "audit": audit, "production_accuracy_claim": false, "native_rendering_run": false}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reportPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("CQIE retained former font traces=%d not_applicable; needs_review=%v; no native rendering", len(matched), audit.NeedsReview)
}
