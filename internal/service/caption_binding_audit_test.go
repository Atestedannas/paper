package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
)

func TestPositionOnlyTableCaptionAuditRequiresActualSavedBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "position-only-table-caption.docx")
	caption := `<w:p w14:paraId="ABC123"><w:r><w:rPr><w:rFonts w:ascii="Arial"/><w:sz w:val="28"/></w:rPr><w:t>Table 2-2 Working states</w:t></w:r></w:p>`
	table := `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>unchanged cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + caption + table + `</w:body></w:document>`
	writeWorkflowDocxPackage(t, path, map[string]string{"word/document.xml": doc})
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: "above"}, Styles: map[string]templateprofile.StyleRule{"table_caption": {Label: "table_caption", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"CaptionPosition": {State: "resolved", Value: "above", Source: "explicit_layout_requirement: 表题置于表的上方"}}}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "table_caption", Text: "Table 2-2 Working states", Trusted: true, Index: 0}}
	assertAudit := func(want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		final, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		audit := workflowRuleAudit{OutputSHA: fmt.Sprintf("%x", sha256.Sum256(data))}
		appendCaptionBindingAudit(&audit, path, profile, assignments, final)
		if len(audit.Entries) != 1 || audit.Entries[0].Verification != want {
			t.Errorf("appendCaptionBindingAudit(position only) = %+v, want %q from saved XML", audit.Entries, want)
		}
	}
	assertAudit("fail")
	if count, err := templateapply.ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(position only) = %d/%v, want 1/nil", count, err)
	}
	assertAudit("pass")
	// A later writer removing the safeguard must restore the hard failure.
	writeWorkflowDocxPackage(t, path, map[string]string{"word/document.xml": doc})
	assertAudit("fail")
}

func TestCaptionBindingAuditKeepsFloatingPositionsUnderReview(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "floating-caption.docx")
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><w:body><w:p w14:paraId="ABC123"><w:r><w:t>图4.4 用户表</w:t></w:r></w:p><w:p><w:r><w:drawing><wp:anchor><wp:wrapNone/></wp:anchor></w:drawing></w:r></w:p></w:body></w:document>`
	writeWorkflowDocxPackage(t, filename, map[string]string{"word/document.xml": doc})
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}, Styles: map[string]templateprofile.StyleRule{"figure_caption": {}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true, Index: 0}}
	final := paperast.ExtractDocumentXML(doc)
	for _, fingerprint := range []string{hash, "stale"} {
		audit := workflowRuleAudit{OutputSHA: fingerprint}
		appendCaptionBindingAudit(&audit, filename, profile, assignments, final)
		if len(audit.Entries) != 1 || audit.Entries[0].Verification != "review" || !audit.NeedsReview {
			t.Fatalf("appendCaptionBindingAudit(hash=%q) = %+v, want one pending position observation", fingerprint, audit)
		}
		if summary := buildWorkflowJobSummary(audit, verify.Result{}); summary.RulesReview != 1 || summary.RulesFailed != 0 || summary.RulesPassed != 0 || summary.TotalChanges != 0 {
			t.Errorf("buildWorkflowJobSummary(floating observation) = %+v, want one review and no fail, pass or claimed changes", summary)
		}
		if fingerprint == hash {
			observation, ok := audit.Entries[0].Actual.(templateapply.CaptionBindingObservation)
			if !ok || observation.Actual != "above" || observation.Expected != "below" || !observation.Floating || audit.Entries[0].OfficePath == "" {
				t.Errorf("appendCaptionBindingAudit(valid hash) actual = %+v, want located above/below floating mismatch under review", audit.Entries[0])
			}
		} else if audit.Entries[0].Actual != nil {
			t.Error("appendCaptionBindingAudit(stale hash) trusted position observations, want no actual values")
		}
	}
	if after, err := os.ReadFile(filename); err != nil || sha256.Sum256(after) != sha256.Sum256(data) {
		t.Errorf("appendCaptionBindingAudit changed final DOCX or made it unreadable: %v", err)
	}
}
