package service

import (
	"encoding/xml"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestPackageAuditUsesActualHeaderFormatting(t *testing.T) {
	file := filepath.Join(t.TempDir(), "running.docx")
	writeWorkflowDocxPackage(t, file, map[string]string{
		"word/document.xml":            `<w:document><w:body><w:sectPr><w:headerReference w:type="default" r:id="h"/></w:sectPr></w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="h" Target="header1.xml" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header"/></Relationships>`,
		"word/header1.xml":             `<w:hdr><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>学校</w:t></w:r></w:p></w:hdr>`,
	})
	audit := workflowRuleAudit{VisualStatus: "pass", Entries: []workflowRuleTrace{{RuleID: "header.font_size_half_pt", Expected: "21", Verification: "review"}, {RuleID: "header.font_east_asia", Expected: "宋体", Verification: "review"}}}
	verifyRunningRequirements(&audit, file, file, paperast.Snapshot{})
	if audit.Entries[0].Verification != "fail" || audit.Entries[1].Verification != "pass" || !audit.NeedsReview {
		t.Fatalf("package audit=%#v, want wrong size fail and correct font pass", audit)
	}
}

// A header/footer that matches the template is compliant even when the optional
// visual service is unavailable; the recompute must not re-downgrade it.
func TestVerifyRunningRequirementsDoesNotRequireOptionalVisualService(t *testing.T) {
	file := filepath.Join(t.TempDir(), "running.docx")
	writeWorkflowDocxPackage(t, file, map[string]string{
		"word/document.xml":            `<w:document><w:body><w:sectPr><w:headerReference w:type="default" r:id="h"/></w:sectPr></w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="h" Target="header1.xml" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header"/></Relationships>`,
		"word/header1.xml":             `<w:hdr><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t>学校</w:t></w:r></w:p></w:hdr>`,
	})
	audit := workflowRuleAudit{VisualStatus: "unavailable", Entries: []workflowRuleTrace{{RuleID: "header.font_east_asia", Expected: "宋体", Verification: "review"}}}
	verifyRunningRequirements(&audit, file, file, paperast.Snapshot{})
	if audit.Entries[0].Verification != "pass" {
		t.Fatalf("header verification = %q, want pass", audit.Entries[0].Verification)
	}
	if audit.NeedsReview {
		t.Fatalf("unavailable visual service re-downgraded a verified header: %#v", audit)
	}
}

// Independent XML oracle for the user's real CQIE regression: do not use the
// same effective-style resolver as both writer input and correctness oracle.
func assertRealReferencesRepaired(t *testing.T, filename string) {
	t.Helper()
	raw := readWorkflowDocxEntry(t, filename, "word/document.xml")
	paragraphs, err := ooxmlpkg.LeafWordElements(raw, "p")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, span := range paragraphs {
		p := raw[span.Start:span.End]
		var value struct {
			Properties struct {
				Alignment struct {
					Val string `xml:"val,attr"`
				} `xml:"jc"`
			} `xml:"pPr"`
			Runs []struct {
				Text       string `xml:"t"`
				Properties struct {
					Font struct {
						ASCII string `xml:"ascii,attr"`
						EA    string `xml:"eastAsia,attr"`
					} `xml:"rFonts"`
					Size struct {
						Val string `xml:"val,attr"`
					} `xml:"sz"`
					Bold *struct {
						Val string `xml:"val,attr"`
					} `xml:"b"`
				} `xml:"rPr"`
			} `xml:"r"`
		}
		if err := xml.Unmarshal([]byte(p), &value); err != nil {
			t.Fatal(err)
		}
		text := ""
		for _, r := range value.Runs {
			text += r.Text
		}
		if !regexp.MustCompile(`^\s*\[\d+\]`).MatchString(text) {
			continue
		}
		count++
		if value.Properties.Alignment.Val != "both" {
			t.Errorf("reference alignment=%s want both: %.70s", value.Properties.Alignment.Val, text)
		}
		for _, r := range value.Runs {
			if strings.TrimSpace(r.Text) == "" {
				continue
			}
			if r.Properties.Font.ASCII != "Times New Roman" || r.Properties.Font.EA != "宋体" || r.Properties.Size.Val != "21" || r.Properties.Bold == nil || (r.Properties.Bold.Val != "false" && r.Properties.Bold.Val != "0") {
				t.Errorf("reference run=%#v, want Song/Times 10.5pt not bold", r)
			}
		}
	}
	if count != 16 {
		t.Errorf("independent reference count=%d, want 16 for reported fixture", count)
	}
}

// A section break synthesized by the role plan must resolve to pass once the
// final AST observes the break type, instead of remaining review-only.
func TestVerifyRunningRequirementsResolvesSynthesizedSectionBreak(t *testing.T) {
	file := filepath.Join(t.TempDir(), "running.docx")
	writeWorkflowDocxPackage(t, file, map[string]string{
		"word/document.xml": `<w:document><w:body><w:p><w:r><w:t>正文</w:t></w:r></w:p><w:p><w:r><w:t>参考文献</w:t></w:r></w:p><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:body></w:document>`,
	})
	final := paperast.Snapshot{
		Sections: []paperast.PageSection{{ID: "section:2", BreakType: "nextPage"}},
		Nodes: []paperast.Node{
			{NodeID: "P:BODY", Text: "正文", SourcePart: "word/document.xml", PageSectionID: "section:1"},
			{NodeID: "P:REF", Text: "参考文献", SourcePart: "word/document.xml", PageSectionID: "section:2"},
		},
	}
	audit := workflowRuleAudit{VisualStatus: "unavailable", Entries: []workflowRuleTrace{
		{RuleID: "flow.section_break", NodeID: "P:REF", Expected: "nextPage", Verification: "review"},
	}}
	verifyRunningRequirements(&audit, file, file, final)
	if audit.Entries[0].Verification != "pass" {
		t.Fatalf("section break verification = %q, want pass: %#v", audit.Entries[0].Verification, audit.Entries[0])
	}
	if audit.NeedsReview {
		t.Fatalf("verified section break still forced review: %#v", audit)
	}
}

func TestVerifyRunningRequirementsAuditsSectionPageNumbers(t *testing.T) {
	// 1. 封面无页码、摘要 upperRoman start=1、正文 decimal start=1 -> 全部 pass
	okFile := filepath.Join(t.TempDir(), "ok_pages.docx")
	writeWorkflowDocxPackage(t, okFile, map[string]string{
		"word/document.xml": `<w:document><w:body>` +
			`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>封面</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:sectPr><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>正文</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr>` +
			`</w:body></w:document>`,
	})
	okAudit := workflowRuleAudit{
		VisualStatus: "unavailable",
		Entries: []workflowRuleTrace{
			{RuleID: "rule_pack.front_page_format", Expected: "upperRoman", Verification: "review"},
			{RuleID: "rule_pack.body_page_format", Expected: "decimal", Verification: "review"},
			{RuleID: "rule_pack.body_page_start", Expected: 1, Verification: "review"},
		},
	}
	verifyRunningRequirements(&okAudit, okFile, okFile, paperast.Snapshot{})
	for _, entry := range okAudit.Entries {
		if entry.Verification != "pass" {
			t.Fatalf("%s verification = %q, want pass: %#v", entry.RuleID, entry.Verification, entry)
		}
	}
	if okAudit.NeedsReview {
		t.Fatalf("expected NeedsReview=false when all page number rules pass, got %#v", okAudit)
	}

	// 2. 前置错用 decimal 且正文起始页=2 -> 均必须标 fail 且触发 NeedsReview
	badFile := filepath.Join(t.TempDir(), "bad_pages.docx")
	writeWorkflowDocxPackage(t, badFile, map[string]string{
		"word/document.xml": `<w:document><w:body>` +
			`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>封面</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:sectPr><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>正文</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgNumType w:fmt="decimal" w:start="2"/></w:sectPr>` +
			`</w:body></w:document>`,
	})
	badAudit := workflowRuleAudit{
		VisualStatus: "unavailable",
		Entries: []workflowRuleTrace{
			{RuleID: "rule_pack.front_page_format", Expected: "upperRoman", Verification: "review"},
			{RuleID: "rule_pack.body_page_format", Expected: "decimal", Verification: "review"},
			{RuleID: "rule_pack.body_page_start", Expected: 1, Verification: "review"},
		},
	}
	verifyRunningRequirements(&badAudit, badFile, badFile, paperast.Snapshot{})
	if badAudit.Entries[0].Verification != "fail" || badAudit.Entries[1].Verification != "pass" || badAudit.Entries[2].Verification != "fail" {
		t.Fatalf("unexpected verifications for bad pages: %#v", badAudit.Entries)
	}
	if !badAudit.NeedsReview {
		t.Fatalf("expected NeedsReview=true when page numbering fails")
	}
}
