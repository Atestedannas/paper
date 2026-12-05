package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func workflowNumberedMathFixture(t *testing.T) (string, []roleclassify.Assignment) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "paper.docx")
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p w14:paraId="10000000"><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p w14:paraId="10000001"><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:firstLineChars="200"/><w:jc w:val="both"/></w:pPr><w:r><w:t>为了保持控制系统的稳定运行，公式如下：</w:t></w:r><m:oMath><m:eqArr><m:e><m:r><m:t>x=1</m:t></m:r><m:r><m:t>#</m:t></m:r><m:d><m:e><m:r><m:t>2-2</m:t></m:r></m:e></m:d></m:e></m:eqArr></m:oMath></w:p></w:body></w:document>`
	writeWorkflowDocxPackage(t, path, map[string]string{"word/document.xml": document, "word/media/keep.dat": "unchanged"})
	roles := []roleclassify.Assignment{{NodeID: "p:10000001", Role: "body", Trusted: true, Confidence: .55, Evidence: []string{"ooxml:inline_math_body_prose"}}}
	return path, roles
}

func TestWorkflowNumberedMathSplitKeepsSeparateRolesAndPendingVisual(t *testing.T) {
	path, roles := workflowNumberedMathFixture(t)
	updated, splits, err := repairWorkflowNumberedMath(t.Context(), path, roles)
	if err != nil || len(splits) != 1 || len(updated) != 2 || updated[0].NodeID != roles[0].NodeID || updated[0].Role != "body" || updated[1].Role != "formula" || updated[1].NodeID != splits[0].FormulaNodeID {
		t.Fatalf("repairWorkflowNumberedMath(fixture)=%v,%v,%v, want unchanged body plus one formula/nil", updated, splits, err)
	}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {Alignment: "both", FirstLineChars: "200", FontSizeHalfPt: "24"}}}
	if _, err := templateapply.ApplyRoleFormatPlan(t.Context(), path, profile, updated); err != nil {
		t.Fatal(err)
	}
	if issues, err := templateapply.ValidateRoleFormatPlan(t.Context(), path, profile, updated); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(split body/formula)=%v,%v, want empty/nil", issues, err)
	}
	plan := templateapply.BuildRoleFormatPlan(profile, updated)
	if !plan[0].Apply || plan[1].Apply {
		t.Errorf("BuildRoleFormatPlan(split without template formula)=%+v, want executable body and explicit missing formula rule", plan)
	}
	audit := workflowRuleAudit{}
	appendNumberedMathSplitAudit(&audit, path, splits)
	if !audit.NeedsReview || len(audit.Entries) != 2 || audit.Entries[0].Verification != "pass" || audit.Entries[1].Verification != "review" {
		t.Errorf("appendNumberedMathSplitAudit(saved)=%+v, want structural pass and pending rendered review", audit)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, again, err := repairWorkflowNumberedMath(t.Context(), path, updated); err != nil || len(again) != 0 || len(got) != len(updated) {
		t.Errorf("repairWorkflowNumberedMath(second pass)=%v,%v,%v, want original roles and no split/nil", got, again, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Errorf("repairWorkflowNumberedMath(second-pass ZIP) changed=%t,%v, want false/nil", string(before) != string(after), err)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	document, _ := pkg.Get("word/document.xml")
	if err := pkg.Set("word/document.xml", []byte(strings.Replace(string(document), `<m:t>x=1</m:t>`, `<m:t>x=2</m:t>`, 1))); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	audit = workflowRuleAudit{}
	appendNumberedMathSplitAudit(&audit, path, splits)
	if !audit.NeedsReview || audit.Entries[0].Verification != "fail" {
		t.Errorf("appendNumberedMathSplitAudit(damaged OMML)=%+v, want failure", audit)
	}
}

func TestWorkflowNumberedMathSplitCancellationPreservesOutput(t *testing.T) {
	path, roles := workflowNumberedMathFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, splits, err := repairWorkflowNumberedMath(ctx, path, roles)
	if !errors.Is(err, context.Canceled) || len(splits) != 0 {
		t.Errorf("repairWorkflowNumberedMath(canceled)=%v,%v, want empty/context.Canceled", splits, err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil || string(before) != string(after) {
		t.Errorf("repairWorkflowNumberedMath(canceled output) changed=%t,%v, want false/nil", string(before) != string(after), readErr)
	}
}
