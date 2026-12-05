package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestChineseCaptionRuleSavedAndAuditedWithoutEnglishOrTranslationInference(t *testing.T) {
	ctx := context.Background()
	guidePath := filepath.Join(t.TempDir(), "caption-guide.docx")
	const guide = "图题置于图的下方。若有英文图题，另起一行置于中文图题下方。中文图题采用宋体（英文采用Times New Roman体）11pt，加粗，居中书写，单倍行距，段前6磅，段后0磅。"
	writeWorkflowDocxPackage(t, guidePath, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>排版说明</w:t></w:r></w:p><w:p><w:r><w:t>` + guide + `</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := templateprofile.Extract(guidePath)
	if err != nil {
		t.Fatal(err)
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)
	paragraph := func(id, text string) string {
		return `<w:p w14:paraId="` + id + `"><w:pPr><w:jc w:val="left"/><w:ind w:left="160"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="楷体" w:ascii="Arial"/><w:sz w:val="28"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	cn := paragraph("ABC101", "图　2-1 主文控制结构")
	en := paragraph("ABC102", "Figure 2-1 Converter topology")
	body := paragraph("ABC103", "这是正文内容。")
	translated := paragraph("ABC104", "图2-1 附录翻译控制结构")
	path := filepath.Join(t.TempDir(), "caption-output.docx")
	writeWorkflowDocxPackage(t, path, map[string]string{
		"word/document.xml":  `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + cn + en + body + translated + `</w:body></w:document>`,
		"customXml/keep.xml": `<data>unchanged</data>`,
	})
	before, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	structure, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABC101", Role: "figure_caption", Text: "图　2-1 主文控制结构", Trusted: true, Index: 0},
		{NodeID: "p:ABC102", Role: "figure_caption", Text: "Figure 2-1 Converter topology", Trusted: true, Index: 1},
		{NodeID: "p:ABC103", Role: "body", Text: "这是正文内容。", Trusted: true, Index: 2},
		{NodeID: "p:ABC104", Role: "figure_caption", Text: "图2-1 附录翻译控制结构", ReviewReason: "translation_contract_missing_preserve_original", Index: 3},
	}
	plan := templateapply.BuildRoleFormatPlan(profile, assignments)
	if count, err := templateapply.ApplyTemplateProfileCaptionStyles(ctx, path, profile); err != nil || count != 0 {
		t.Fatalf("legacy caption pass(cn-only rules) = %d/%v, want no language-blind edits", count, err)
	}
	if count, err := templateapply.ApplyRoleFormatPlan(ctx, path, profile, assignments); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(cn-only rules) = %d/%v, want one Chinese main caption", count, err)
	}
	final, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	audit := buildWorkflowRuleAudit(profile, rules, plan, before, final, final, "final-caption-bytes", "", nil)
	checked := 0
	for _, entry := range audit.Entries {
		if !strings.HasPrefix(entry.RuleID, "style.figure_caption_cn.") {
			continue
		}
		checked++
		source, ok := entry.Source.(map[string]any)
		if !ok || source["origin"] != "compiled_template_rule" || entry.Verification != "pass" {
			t.Errorf("buildWorkflowRuleAudit(saved cn caption) = %+v, want source-backed compiled rule pass", entry)
		}
	}
	if checked < 8 {
		t.Errorf("buildWorkflowRuleAudit(saved cn caption) checked = %d, want observed font and paragraph properties", checked)
	}
	got := readWorkflowDocumentXML(t, path)
	for _, unchanged := range []string{en, body, translated} {
		if !strings.Contains(got, unchanged) {
			t.Errorf("ApplyRoleFormatPlan(cn-only rule) changed %s, want exact original paragraph", unchanged)
		}
	}
	if got := readWorkflowDocxEntry(t, path, "customXml/keep.xml"); got != `<data>unchanged</data>` {
		t.Errorf("ApplyRoleFormatPlan(cn-only rule) unrelated part = %q, want original", got)
	}
	afterStructure, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(structure, afterStructure); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(saved cn caption) = %+v, want none", issues)
	}
	if issues, err := templateapply.ValidateRoleFormatPlan(ctx, path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved cn caption) = %+v/%v, want none/nil", issues, err)
	}
	if count, err := templateapply.CheckRoleFormatPlan(ctx, path, profile, assignments); err != nil || count != 0 {
		t.Errorf("CheckRoleFormatPlan(saved cn caption) = %d/%v, want idempotent0/nil", count, err)
	}
}
