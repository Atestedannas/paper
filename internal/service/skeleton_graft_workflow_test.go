package service

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/paperparse"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/templateskeleton"
	"github.com/paper-format-checker/backend/internal/core/verify"
)

func TestBuildWorkflowJobSummaryWithSkeleton(t *testing.T) {
	audit := workflowRuleAudit{
		Entries: []workflowRuleTrace{
			{RuleID: "style.body.font_size_half_pt", Execution: "writer_observed", Before: 21, Written: 24, Verification: "pass"},
		},
	}
	res := verify.Result{
		Passed:           true,
		ComplianceStatus: "accepted",
	}
	graft := &templateskeleton.GraftReport{
		Changed:            true,
		AppliedActions:     []string{"已自动补齐学校校徽与标准封面", "已按模板骨架重排中英文摘要与关键词格式"},
		MissingCoverFields: []string{"学院", "学号"},
	}

	summary := buildWorkflowJobSummaryWithSkeleton(audit, res, graft)
	if !reflect.DeepEqual(summary.SkeletonActions, graft.AppliedActions) {
		t.Fatalf("SkeletonActions = %v, want %v", summary.SkeletonActions, graft.AppliedActions)
	}
	if !reflect.DeepEqual(summary.MissingCoverFields, graft.MissingCoverFields) {
		t.Fatalf("MissingCoverFields = %v, want %v", summary.MissingCoverFields, graft.MissingCoverFields)
	}
	if summary.TotalChanges != 1 || !summary.Passed {
		t.Fatalf("unexpected summary core fields: %+v", summary)
	}
}

func TestProtectGraftedFrontMatterAssignmentsPreservesDualRunAbstractAndIdempotence(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	tplPath := filepath.Join(tmp, "template.docx")
	stuPath := filepath.Join(tmp, "student.docx")

	writeGraftWorkflowTestDocx(t, tplPath, map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Default Extension="png" ContentType="image/png"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`),
		"_rels/.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/styles.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`),
		"word/media/image1.png": []byte("PNG-EMBLEM"),
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/></Relationships>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">
<w:body>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="rId5"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>XXXX</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc></w:tr></w:tbl>
  <w:p><w:pPr><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="30"/><w:b/></w:rPr><w:t>摘要：</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>xxxx</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文模板段落。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`),
	})

	writeGraftWorkflowTestDocx(t, stuPath, map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`),
		"_rels/.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/styles.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`),
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>摘要</w:t></w:r></w:p>
  <w:p><w:r><w:t>学生中文摘要正文内容。</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>学生正文研究内容。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`),
	})

	parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}
	report, err := templateskeleton.GraftFrontMatter(ctx, tplPath, stuPath, "骨架保护验证论文", parsed)
	if err != nil {
		t.Fatalf("GraftFrontMatter error = %v", err)
	}
	if !report.Changed {
		t.Fatal("expected graft report Changed=true")
	}

	ast, err := paperast.Extract(stuPath)
	if err != nil {
		t.Fatalf("Extract post-graft AST error = %v", err)
	}
	ast.Nodes = roleclassify.EnforceDocumentTree(ast.Nodes)
	assignments := protectGraftedFrontMatterAssignments(ast.Nodes, roleclassify.Freeze(ast.Nodes), stuPath, report)

	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FontEastAsia: "仿宋", FontSizeHalfPt: "24", Alignment: "both"},
		},
	}
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, stuPath, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan error = %v", err)
	}
	pending, err := templateapply.CheckRoleFormatPlan(ctx, stuPath, profile, assignments)
	if err != nil {
		t.Fatalf("CheckRoleFormatPlan error = %v", err)
	}
	if pending != 0 {
		t.Fatalf("CheckRoleFormatPlan pending = %d, want 0", pending)
	}

	pkg, _ := ooxmlpkg.Open(stuPath)
	docBytes, _ := pkg.Get("word/document.xml")
	docXML := string(docBytes)
	if !strings.Contains(docXML, `w:eastAsia="黑体"`) {
		t.Fatalf("expected protected inline abstract prefix HeiTi font to survive ApplyRoleFormatPlan: %s", docXML)
	}
	if !strings.Contains(docXML, `w:eastAsia="仿宋"`) {
		t.Fatalf("expected body paragraph still styled with profile font 仿宋: %s", docXML)
	}
}

func TestMissingSourceContentAfterFrontMatterGraft(t *testing.T) {
	ctx := context.Background()
	outPath := filepath.Join(t.TempDir(), "grafted_out.docx")
	writeGraftWorkflowTestDocx(t, outPath, map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`),
		"_rels/.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`),
		"word/styles.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`),
		"word/_rels/document.xml.rels": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>摘要</w:t></w:r></w:p>
  <w:p><w:r><w:t>目的 探讨社区二型糖尿病患者认知水平的影响因素。</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词</w:t></w:r></w:p>
  <w:p><w:r><w:t>二型糖尿病；健康教育</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>1.3 国内外研究现状</w:t></w:r></w:p>
  <w:p><w:r><w:t>这是保留的正文段落。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`),
	})

	sourcePass := &paperparse.ParsedPaper{
		ContentBlocks: []paperparse.ContentBlock{
			{Kind: "section_label", Text: "摘要：目的 探讨社区二型糖尿病患者认知水平的影响因素。"},
			{Kind: "keywords_cn", Text: "二型糖尿病，健康教育"},
			{Kind: "heading", Level: 2, Text: "1.3 国内外研究现状："},
			{Kind: "body", Text: "这是保留的正文段落。"},
		},
	}
	rewrites := []repaircontract.AuthorizedTextRewrite{
		{Before: "1.3 国内外研究现状：", After: "1.3 国内外研究现状", Reason: "heading_surface_normalize"},
	}
	if missing := missingSourceContentAfterFrontMatterGraft(ctx, sourcePass, outPath, rewrites); len(missing) != 0 {
		t.Fatalf("expected valid split abstract & normalized heading to pass, got missing=%v", missing)
	}

	sourceDropBody := &paperparse.ParsedPaper{
		ContentBlocks: []paperparse.ContentBlock{
			{Kind: "body", Text: "这是被意外丢失的真实正文段落。"},
		},
	}
	if missing := missingSourceContentAfterFrontMatterGraft(ctx, sourceDropBody, outPath, rewrites); len(missing) == 0 {
		t.Fatal("expected dropped real body paragraph to be caught")
	}
}

func writeGraftWorkflowTestDocx(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close %s: %v", path, err)
	}
}
