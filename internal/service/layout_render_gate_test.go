package service

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestRunOnlineRenderLayoutGateSkipsGracefullyWhenDisabledOrNoLibreOffice(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "sample.docx")
	if err := writeMinimalValidDocxForGateTest(tmp); err != nil {
		t.Fatal(err)
	}
	result := workflow.RunResult{Status: workflow.StatusVerifiedPass}
	result.VerifyResult.Passed = true

	t.Setenv(renderLayoutGateDisabledEnv, "true")
	changed, err := runOnlineRenderLayoutGate(context.Background(), tmp, nil, nil, &result)
	if err != nil || changed || !result.VerifyResult.Passed {
		t.Fatalf("disabled gate expected safe skip, got changed=%v err=%v passed=%v", changed, err, result.VerifyResult.Passed)
	}
}

func TestExtractWPGLandmarksFromUserDocx(t *testing.T) {
	userDocx := filepath.Join("..", "..", "uploads", "user.docx")
	landmarks := extractWPGLandmarksFromDocx(userDocx)
	if len(landmarks) == 0 {
		t.Fatalf("expected non-empty WPG landmarks from uploads/user.docx")
	}
	if landmarks[0].StartText == "" || landmarks[0].EndText == "" || landmarks[0].StartText == landmarks[0].EndText {
		t.Fatalf("unexpected WPG landmark: %+v", landmarks[0])
	}
}

func TestRepairOnlineLayoutDefectsTargetedSurgicalRepairsPreserveStructure(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "targeted.docx")
	f, err := os.Create(tmp)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	docXML := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:wpg="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"><w:body>` +
		`<w:p><w:r><w:t>致谢</w:t><w:br w:type="page"/></w:r></w:p>` +
		`<w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>感谢导师指导。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="7200000" cy="4000000"/><a:graphic><a:graphicData><a:xfrm><a:ext cx="7200000" cy="4000000"/></a:xfrm></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF _Missing \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>错误: 引用源未找到</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:tbl><w:tblGrid><w:gridCol w:w="5000"/><w:gridCol w:w="400"/><w:gridCol w:w="1200"/><w:gridCol w:w="1200"/><w:gridCol w:w="1200"/></w:tblGrid>` +
		`<w:tr><w:tc><w:tcPr><w:tcW w:w="5000" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>回归分析结果</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="400" w:type="dxa"/></w:tcPr><w:p><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>0.17</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="1200" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>c3</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="1200" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>c4</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="1200" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>c5</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:sectPr/></w:body></w:document>`
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   docXML,
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	beforeStruct, err := repaircontract.CaptureStructure(tmp)
	if err != nil {
		t.Fatalf("CaptureStructure(before): %v", err)
	}

	defects := []renderverify.LayoutDefect{
		{Kind: "rendered_isolated_heading_page", AutoFixable: true, AnchorText: "致谢"},
		{Kind: "rendered_figure_split_or_overflow", AutoFixable: true, OverflowRatio: 0.72},
		{Kind: "rendered_table_narrow_wrap", AutoFixable: true, AnchorText: "回归分析结果"},
		{Kind: "rendered_field_error", AutoFixable: true, AnchorText: "错误: 引用源未找到"},
	}
	repairOnlineLayoutDefects(context.Background(), tmp, &templateprofile.Profile{}, nil, defects)

	afterStruct, err := repaircontract.CaptureStructure(tmp)
	if err != nil {
		t.Fatalf("CaptureStructure(after): %v", err)
	}
	if diffs := repaircontract.ValidateStructurePreserved(beforeStruct, afterStruct); len(diffs) > 0 {
		t.Fatalf("targeted layout repairs broke structure preservation: %+v", diffs)
	}

	pkg, err := ooxmlpkg.Open(tmp)
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing word/document.xml")
	}
	got := string(gotBytes)
	if !strings.Contains(got, `<w:keepNext/>`) {
		t.Errorf("expected keepNext on isolated heading: %s", got)
	}
	if strings.Contains(got, `cx="7200000"`) {
		t.Errorf("expected overflowing image scaled down: %s", got)
	}
	if strings.Contains(got, `<w:gridCol w:w="400"/>`) {
		t.Errorf("expected narrow table column widened: %s", got)
	}
	if strings.Contains(got, `错误: 引用源未找到`) || !strings.Contains(got, `[引用待核对]`) {
		t.Errorf("expected field error replaced with placeholder: %s", got)
	}
}

func writeMinimalValidDocxForGateTest(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`,
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func TestUpdateFooterSectionPagesCacheNoDuplicateDirtyAndBounds(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "footer_cache.docx")
	if err := writeMinimalValidDocxForGateTest(tmp); err != nil {
		t.Fatal(err)
	}
	pkg, err := ooxmlpkg.Open(tmp)
	if err != nil {
		t.Fatal(err)
	}
	footerXML := `<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p>` +
		`<w:r><w:fldChar w:dirty="true" w:fldCharType="begin"/></w:r>` +
		`<w:r><w:instrText xml:space="preserve"> SECTIONPAGES \* MERGEFORMAT </w:instrText></w:r>` +
		`<w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
		`<w:r><w:t>1</w:t></w:r>` +
		`<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`
	if err := pkg.Set("word/footer1.xml", []byte(footerXML)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(tmp); err != nil {
		t.Fatal(err)
	}

	updated, err := updateFooterSectionPagesCache(tmp, 15)
	if err != nil || !updated {
		t.Fatalf("updateFooterSectionPagesCache() = (%v, %v), want (true, nil)", updated, err)
	}
	reopened, err := ooxmlpkg.Open(tmp)
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, ok := reopened.Get("word/footer1.xml")
	if !ok {
		t.Fatal("word/footer1.xml missing")
	}
	got := string(gotBytes)
	if !strings.Contains(got, `<w:t>15</w:t>`) {
		t.Fatalf("expected SECTIONPAGES cache updated to 15, got: %s", got)
	}
	if strings.Count(got, "w:dirty=") != 1 {
		t.Fatalf("expected exactly one w:dirty attribute, got: %s", got)
	}

	pages := []string{
		"封面",
		"第 1 页 共 1 页 正文示例：见第999页共1000页",
		"正文续 第 2 页 共 1 页",
	}
	if gotTotal := renderedBodyPageTotal(pages); gotTotal != 2 {
		t.Fatalf("renderedBodyPageTotal() = %d, want 2", gotTotal)
	}
}

func TestLayoutRenderGateIssueMappingRetainsLocation(t *testing.T) {
	d := renderverify.LayoutDefect{
		Kind:        "rendered_bottom_orphan_heading",
		Severity:    renderverify.SeverityError,
		Page:        17,
		Pages:       []int{17, 18},
		Message:     "第 17 页页底出现孤立标题",
		AutoFixable: true,
		Target:      "word/document.xml",
		AnchorText:  "2.1 研究方法",
	}
	iss := verify.IssueFromLayoutDefect(d)
	if iss.Page != 17 || iss.RuleSource != "render_layout_audit" || iss.Excerpt != "2.1 研究方法" || iss.Suggestion == "" || !iss.AutoFixable {
		t.Fatalf("unexpected mapped issue: %+v", iss)
	}
}
