package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCompiledUniformTOCFontsAgreeWithSavedExecutionAndAudit(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": {
		Label: "toc_entry", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman", Alignment: "center", LeftChars: "400", Bold: true, BoldSet: true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontASCII": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为 Times New Roman"},
			"FontHAnsi": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为 Times New Roman"},
		},
	}}}
	rules := templatecontract.Build(profile)
	execution := templatecontract.ExecutionProfile(profile, rules)
	path := filepath.Join(t.TempDir(), "toc-level2.docx")
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p w14:paraId="ABC102"><w:pPr><w:ind w:leftChars="200"/><w:jc w:val="left"/></w:pPr><w:hyperlink w:anchor="section"><w:r><w:rPr><w:rFonts w:ascii="Arial" w:hAnsi="Arial"/></w:rPr><w:t>1.1 课题背景</w:t></w:r></w:hyperlink><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>PAGEREF section</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`
	writeWorkflowDocxPackage(t, path, map[string]string{"word/document.xml": doc, "customXml/retain.xml": `<data>original</data>`})
	before, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("paperast.Extract(before TOC) error = %v, want nil", err)
	}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC102", Role: "toc_entry", LogicalLevel: 2, Text: "1.1 课题背景1", Trusted: true, Confidence: 1, Index: 0}}
	plan := templateapply.BuildRoleFormatPlan(execution, assignments)
	if count, err := templateapply.ApplyRoleFormatPlan(context.Background(), path, execution, assignments); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(compiled uniform TOC) count/error = %d/%v, want 1/nil", count, err)
	}
	final, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("paperast.Extract(saved TOC) error = %v, want nil", err)
	}
	audit := buildWorkflowRuleAudit(execution, rules, plan, before, final, final, "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
	found := 0
	for _, entry := range audit.Entries {
		if entry.RuleID != "style.toc_entry_2.font_ascii" && entry.RuleID != "style.toc_entry_2.font_hansi" {
			continue
		}
		found++
		source, ok := entry.Source.(map[string]any)
		if !ok || source["origin"] != "compiled_template_rule" || entry.Verification != "pass" || entry.Expected != "Times New Roman" || entry.Actual != entry.Expected || entry.Written != entry.Expected {
			t.Errorf("buildWorkflowRuleAudit(saved TOC) = %+v, want observed font pass against compiled source-backed rule", entry)
		}
	}
	if found != 2 {
		t.Errorf("buildWorkflowRuleAudit(saved TOC) font checks = %d, want 2", found)
	}
	if issues, err := templateapply.ValidateRoleFormatPlan(context.Background(), path, execution, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved TOC) issues/error = %+v/%v, want none/nil", issues, err)
	}
	if n, err := templateapply.CheckRoleFormatPlan(context.Background(), path, execution, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(saved TOC) changed/error = %d/%v, want 0/nil", n, err)
	}
	got := readWorkflowDocumentXML(t, path)
	for _, token := range []string{`<w:ind w:leftChars="200"/>`, `<w:jc w:val="left"/>`, `<w:hyperlink w:anchor="section">`, `<w:instrText>PAGEREF section</w:instrText>`, `<w:t>1.1 课题背景</w:t>`} {
		if !strings.Contains(got, token) {
			t.Errorf("ApplyRoleFormatPlan(saved TOC) missing %s, want original geometry, content and fields", token)
		}
	}
	if got := readWorkflowDocxEntry(t, path, "customXml/retain.xml"); got != `<data>original</data>` {
		t.Errorf("ApplyRoleFormatPlan(saved TOC) unrelated part = %q, want unchanged", got)
	}
}

func TestCompiledUniformTOCFontAuditRetainsMismatchAndOverrideProtection(t *testing.T) {
	for _, tc := range []struct {
		name, finalFont, compiledFont, wantStatus string
	}{
		{name: "saved expected font", finalFont: "Times New Roman", compiledFont: "Times New Roman", wantStatus: "pass"},
		{name: "later writer regressed font", finalFont: "Arial", compiledFont: "Times New Roman", wantStatus: "fail"},
		{name: "writer differs from compiled rule", finalFont: "Times New Roman", compiledFont: "Arial", wantStatus: "review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry": {Label: "toc_entry", FontASCII: "Times New Roman", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontASCII": {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement: 英文和数字字体为Times New Roman"}}}}}
			rules := templatecontract.Build(profile)
			execution := templatecontract.ExecutionProfile(profile, rules)
			plan := templateapply.BuildRoleFormatPlan(execution, []roleclassify.Assignment{{NodeID: "p:ABC102", Role: "toc_entry", LogicalLevel: 2, Text: "1.1 Background", Trusted: true, Confidence: 1}})
			compiled := rules.Styles["toc_entry_2"]
			compiled.FontASCII = tc.compiledFont
			rules.Styles["toc_entry_2"] = compiled
			snapshot := func(font string) paperast.Snapshot {
				return paperast.Snapshot{Nodes: []paperast.Node{{NodeID: "p:ABC102", Text: "1.1 Background", SourcePart: "word/document.xml", EffectiveStyle: &templateprofile.StyleRule{FontASCII: font}}}}
			}
			audit := buildWorkflowRuleAudit(execution, rules, plan, snapshot("Arial"), snapshot("Times New Roman"), snapshot(tc.finalFont), "final", "final", &PythonVisualReport{VisualVerdict: "pass"})
			found := false
			for _, entry := range audit.Entries {
				if entry.RuleID == "style.toc_entry_2.font_ascii" {
					found = true
					if entry.Verification != tc.wantStatus {
						t.Errorf("buildWorkflowRuleAudit(%s) = %+v, want verification %q", tc.name, entry, tc.wantStatus)
					}
				}
			}
			if !found {
				t.Errorf("buildWorkflowRuleAudit(%s) omitted font trace, want recorded outcome", tc.name)
			}
		})
	}
}
