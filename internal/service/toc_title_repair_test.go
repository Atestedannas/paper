package service

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func writeServiceTOCTitleDocx(t *testing.T, linkText, headingText, linkWrapperStart, linkWrapperEnd string) string {
	t.Helper()
	tocBegin := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`
	tocEnd := `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	link := `<w:hyperlink w:anchor="_Toc221"><w:r><w:t>` + linkText + `</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF _Toc221 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>6</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink>`
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="AAAA0001"><w:r><w:t>目 录</w:t></w:r></w:p>` +
		`<w:p w14:paraId="AAAA0002">` + tocBegin + linkWrapperStart + link + linkWrapperEnd + `</w:p>` +
		`<w:p w14:paraId="AAAA0003">` + tocEnd + `</w:p>` +
		`<w:p w14:paraId="AAAA0004"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>2 系统需求分析</w:t></w:r></w:p>` +
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="2"/></w:pPr><w:bookmarkStart w:id="1" w:name="_Toc221"/><w:r><w:t>` + headingText + `</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`</w:body></w:document>`

	path := filepath.Join(t.TempDir(), "toc-title-sync.docx")
	writeWorkflowDocxPackage(t, path, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/contenttypes"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   docXML,
	})
	return path
}

func TestTOCTitleRepairWorkflowSyncsPunctuationAndAudits(t *testing.T) {
	t.Run("syncs_trailing_colon_updates_roles_and_audits_pass", func(t *testing.T) {
		path := writeServiceTOCTitleDocx(t, "2.2.1 技术方面的可行性分析：", "2.2.1 技术方面的可行性分析", "", "")
		beforeAST, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))

		updatedRoles, repairs, err := repairWorkflowTOCTitles(path, roles)
		if err != nil {
			t.Fatalf("repairWorkflowTOCTitles error = %v", err)
		}
		if len(repairs) != 1 || repairs[0].AfterTitle != "2.2.1 技术方面的可行性分析" {
			t.Fatalf("unexpected repairs = %+v", repairs)
		}

		finalAST, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		if issues := paperast.ValidateLinkedTOC(finalAST.Nodes); len(issues) != 0 {
			t.Fatalf("expected 0 TOC integrity issues after sync, got %+v", issues)
		}
		var syncedRoleOK bool
		for _, r := range updatedRoles {
			if r.NodeID == repairs[0].NodeID {
				syncedRoleOK = !strings.Contains(r.Text, "：") && strings.Contains(r.Text, "2.2.1 技术方面的可行性分析")
			}
		}
		if !syncedRoleOK {
			t.Fatalf("expected role Text updated without trailing colon: %+v", updatedRoles)
		}

		var audit workflowRuleAudit
		appendTOCTitleRepairAudit(&audit, repairs, finalAST.Nodes)
		if len(audit.Entries) != 1 || audit.Entries[0].RuleID != "toc.title_cache" || audit.Entries[0].Verification != "pass" || audit.NeedsReview {
			t.Fatalf("unexpected audit = %+v", audit)
		}
	})

	t.Run("leaves_substantive_lexical_mismatch_untouched", func(t *testing.T) {
		path := writeServiceTOCTitleDocx(t, "2.2.1 经济分析", "2.2.1 技术分析", "", "")
		beforeBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, repairs, err := repairWorkflowTOCTitles(path, nil)
		if err != nil {
			t.Fatalf("unexpected error = %v", err)
		}
		if len(repairs) != 0 {
			t.Fatalf("expected 0 repairs for substantive lexical mismatch, got %+v", repairs)
		}
		afterBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(beforeBytes, afterBytes) {
			t.Fatalf("substantive lexical mismatch should not modify document")
		}
		ast, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		issues := paperast.ValidateLinkedTOC(ast.Nodes)
		if len(issues) != 1 || issues[0].Kind != "toc_title_target_mismatch" {
			t.Fatalf("expected toc_title_target_mismatch retained, got %+v", issues)
		}
	})

	t.Run("rejects_unsafe_revised_xml_and_restores_bytes", func(t *testing.T) {
		path := writeServiceTOCTitleDocx(t, "2.2.1 技术方面的可行性分析：", "2.2.1 技术方面的可行性分析", "<w:ins>", "</w:ins>")
		beforeBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, repairs, err := repairWorkflowTOCTitles(path, nil)
		if err == nil || len(repairs) != 0 {
			t.Fatalf("expected error & 0 repairs for unsafe revised XML, got repairs=%+v err=%v", repairs, err)
		}
		afterBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(beforeBytes, afterBytes) {
			t.Fatalf("document bytes changed after rollback")
		}
	})

	t.Run("audit_resolves_synced_toc_entry_and_rejects_unauthorized_change", func(t *testing.T) {
		path := writeServiceTOCTitleDocx(t, "2.2.1 技术方面的可行性分析：", "2.2.1 技术方面的可行性分析", "", "")
		beforeAST, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		profile := &templateprofile.Profile{
			Styles: map[string]templateprofile.StyleRule{
				"toc_entry_3": {
					FontEastAsia:   "宋体",
					FontASCII:      "Times New Roman",
					FontSizeHalfPt: "24",
					Line:           "400",
					LineRule:       "exact",
					PropertyEvidence: map[string]templateprofile.PropertyEvidence{
						"FontEastAsia":   {State: "resolved", Value: "宋体", Source: "explicit_requirement:test"},
						"FontASCII":      {State: "resolved", Value: "Times New Roman", Source: "explicit_requirement:test"},
						"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "explicit_requirement:test"},
						"Line":           {State: "resolved", Value: "400", Source: "explicit_requirement:test"},
						"LineRule":       {State: "resolved", Value: "exact", Source: "explicit_requirement:test"},
					},
				},
			},
		}
		roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))
		plan := templateapply.BuildRoleFormatPlan(profile, roles)
		if _, err := templateapply.ApplyRoleFormatPlan(t.Context(), path, profile, roles); err != nil {
			t.Fatal(err)
		}
		writtenAST, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		updatedRoles, repairs, err := repairWorkflowTOCTitles(path, roles)
		if err != nil || len(repairs) != 1 || len(updatedRoles) == 0 {
			t.Fatalf("repairWorkflowTOCTitles failed: repairs=%+v err=%v", repairs, err)
		}
		finalAST, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}

		audit := buildWorkflowRuleAuditWithTOCRepairs(profile, templatecontract.Build(profile), plan, beforeAST, writtenAST, finalAST, "final-sha", "", nil, repairs)
		var matched int
		for _, entry := range audit.Entries {
			if entry.NodeID == repairs[0].NodeID && strings.HasPrefix(entry.RuleID, "style.toc_entry_3.") {
				matched++
				if entry.Verification != "pass" {
					t.Errorf("expected synced TOC entry property %s pass, got %+v", entry.RuleID, entry)
				}
			}
		}
		if matched == 0 {
			t.Fatalf("expected style.toc_entry_3.* entries for synced TOC node %s", repairs[0].NodeID)
		}

		// 未经 tocTitleRepairs 授权时仍不能解析，防止放行未授权修改
		if unauthorized := auditNodeWithTOCRepairs(finalAST, beforeAST, repairs[0].NodeID, nil); unauthorized != nil {
			t.Fatalf("expected nil without authorization, got %+v", unauthorized)
		}
		wrongAfter := []paperast.TOCTitleRepair{{
			NodeID:       repairs[0].NodeID,
			TargetNodeID: repairs[0].TargetNodeID,
			Anchor:       repairs[0].Anchor,
			BeforeTitle:  repairs[0].BeforeTitle,
			AfterTitle:   "2.2.1 经济可行性分析",
		}}
		if unauthorized := auditNodeWithTOCRepairs(finalAST, beforeAST, repairs[0].NodeID, wrongAfter); unauthorized != nil {
			t.Fatalf("expected nil for mismatched AfterTitle, got %+v", unauthorized)
		}
	})

	t.Run("syncs_equivalent_chapter_prefix_and_clears_mismatch", func(t *testing.T) {
		path := writeServiceTOCTitleDocx(t, "1 绪 论", "第一章 绪 论", "", "")
		_, repairs, err := repairWorkflowTOCTitles(path, nil)
		if err != nil || len(repairs) != 1 || repairs[0].AfterTitle != "第一章 绪 论" {
			t.Fatalf("expected equivalent chapter prefix repair, got repairs=%+v err=%v", repairs, err)
		}
		ast, err := paperast.Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		if issues := paperast.ValidateLinkedTOC(ast.Nodes); len(issues) != 0 {
			t.Fatalf("expected 0 linked TOC issues after chapter prefix sync, got %+v", issues)
		}
	})
}
