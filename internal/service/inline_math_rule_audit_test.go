package service

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestInlineMathAuditDoesNotClaimCharacterFormattingWasWritten(t *testing.T) {
	rule := templateprofile.StyleRule{FontEastAsia: "宋体", FontSizeHalfPt: "24", BoldSet: true, Alignment: "both"}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": rule}}
	plan := templateapply.BuildRoleFormatPlan(profile, []roleclassify.Assignment{{NodeID: "P:ABC123", Role: "body", Trusted: true, Evidence: []string{"ooxml:inline_math_body_prose"}}})
	snapshot := paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "P:ABC123", SourcePart: "word/document.xml", Text: "含行内公式的正文说明。", SemanticRole: "body_paragraph", EffectiveStyle: &rule}}}
	audit := buildWorkflowRuleAudit(profile, templatecontract.Build(profile), plan, snapshot, snapshot, snapshot, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	marked, layout := false, false
	for _, entry := range audit.Entries {
		if entry.RuleID == "style.body.runFormat" {
			marked = entry.Execution == "skipped" && entry.Verification == "review" && strings.Contains(entry.Reason, "preserved")
		}
		if entry.RuleID == "style.body.alignment" {
			layout = entry.Verification == "pass"
		}
		if strings.HasPrefix(entry.RuleID, "style.body.font_") || entry.RuleID == "style.body.bold" {
			t.Errorf("unexecuted character property trace: %+v", entry)
		}
	}
	if !marked || !layout || !audit.NeedsReview {
		t.Errorf("paragraph-only audit marked=%t layout=%t needsReview=%t", marked, layout, audit.NeedsReview)
	}
}
