package verify

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func writeVerifyMatrixDocx(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "matrix.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEvaluateComplianceMatrixPassesCompliantDocx(t *testing.T) {
	docx := writeVerifyMatrixDocx(t, map[string]string{
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rIdH1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>` +
			`<Relationship Id="rIdH2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header2.xml"/>` +
			`<Relationship Id="rIdF1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>` +
			`</Relationships>`,
		"word/header1.xml": `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:ind w:left="0" w:right="0" w:firstLine="0" w:firstLineChars="0"/><w:jc w:val="center"/></w:pPr><w:r><w:t>示例论文题目</w:t></w:r></w:p></w:hdr>`,
		"word/header2.xml": `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:ind w:left="0" w:right="0" w:firstLine="0" w:firstLineChars="0"/><w:jc w:val="center"/></w:pPr><w:r><w:t>示例大学本科论文</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml": `<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:ind w:left="0" w:right="0" w:firstLine="0" w:firstLineChars="0"/><w:jc w:val="center"/></w:pPr><w:r><w:instrText> PAGE </w:instrText></w:r><w:r><w:instrText> SECTIONPAGES </w:instrText></w:r></w:p></w:ftr>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:keepNext/></w:pPr><w:r><w:t>表1.1 实验参数</w:t></w:r></w:p>` +
			`<w:tbl><w:tr><w:trPr><w:tblHeader/><w:cantSplit/></w:trPr><w:tc><w:tcPr><w:tcBorders><w:left w:val="nil"/><w:right w:val="nil"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>项</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:trPr><w:cantSplit/></w:trPr><w:tc><w:p><w:r><w:t>值</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>[1] 第一篇文献</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>[2] 第二篇文献</w:t></w:r></w:p>` +
			`<w:sectPr><w:headerReference w:type="default" r:id="rIdH1"/><w:headerReference w:type="even" r:id="rIdH2"/><w:footerReference w:type="default" r:id="rIdF1"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:bottom="1440" w:left="1800" w:right="1800"/></w:sectPr>` +
			`</w:body></w:document>`,
	})
	prof := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips: "11906", PageHeightTwips: "16838",
			MarginTopTwips: "1440", MarginBottomTwips: "1440",
			MarginLeftTwips: "1800", MarginRightTwips: "1800",
		},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:    "odd_even",
			TableStyle:      "three-line",
			BodyPageWrapper: "chinese_total",
		},
	}
	assigns := []roleclassify.Assignment{
		{Index: 0, Role: "heading_1"},
		{Index: 3, Role: "references_title"},
	}
	renderAudit := &renderverify.LayoutAuditReport{Passed: true}
	rep, err := EvaluateComplianceMatrix(context.Background(), docx, prof, assigns, renderAudit)
	if err != nil {
		t.Fatalf("EvaluateComplianceMatrix() error = %v", err)
	}
	if !rep.AllRequiredPassed || rep.OverallPassRate != 100.0 {
		t.Fatalf("expected 100%% compliant matrix, got %+v", rep)
	}
	if len(rep.Dimensions) != 8 {
		t.Fatalf("expected 8 dimensions (M1~M8), got %d", len(rep.Dimensions))
	}
}

func TestEvaluateComplianceMatrixDetectsViolations(t *testing.T) {
	docx := writeVerifyMatrixDocx(t, map[string]string{
		"word/header1.xml": `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>某某大学XXX论文题目</w:t></w:r></w:p></w:hdr>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:t>目录</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:tbl><w:tr><w:tc><w:tcPr><w:shd w:fill="F2F2F2"/><w:tcBorders><w:left w:val="single"/></w:tcBorders></w:tcPr><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/></w:sectPr>` +
			`</w:body></w:document>`,
	})
	prof := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{PageWidthTwips: "11906", PageHeightTwips: "16838"},
		RulePack:  templateprofile.RulePack{TableStyle: "three-line", BodyPageWrapper: "chinese_total"},
	}
	assigns := []roleclassify.Assignment{
		{Index: 0, Role: "toc_title"},
		{Index: 1, Role: "heading_1"},
	}
	renderAudit := &renderverify.LayoutAuditReport{
		Defects: []renderverify.LayoutDefect{
			{Kind: "rendered_blank_page", Page: 2, Message: "第 2 页为空白页"},
		},
	}
	rep, err := EvaluateComplianceMatrix(context.Background(), docx, prof, assigns, renderAudit)
	if err != nil {
		t.Fatalf("EvaluateComplianceMatrix() error = %v", err)
	}
	if rep.AllRequiredPassed {
		t.Fatalf("expected violations detected, got %+v", rep)
	}
	for _, dim := range rep.Dimensions {
		if dim.ID == "M1_PageSection" || dim.ID == "M2_HeaderFooterPage" || dim.ID == "M4_Tables" || dim.ID == "M5_OutlineTOC" || dim.ID == "M8_VisualRender" {
			if dim.Passed == dim.Total {
				t.Errorf("expected violation in %s, got %+v", dim.ID, dim)
			}
		}
	}
}
