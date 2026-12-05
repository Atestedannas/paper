package transplant

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/blockmap"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperparse"
	"github.com/paper-format-checker/backend/internal/core/templatecompile"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAutoSlottedTemplateWithLosslessSourceMigration(t *testing.T) {
	tmp := t.TempDir()
	schoolTpl := filepath.Join(tmp, "school_template.docx")
	studentSrc := filepath.Join(tmp, "student.docx")
	outputPath := filepath.Join(tmp, "assembled.docx")

	// 1. 普通学校上传模板（无 {{...}} 手工锚点，无 CQRWST 标记，带校级封面 + 摘要 + 正文示例 + 参考文献）
	writeTestDocx(t, schoolTpl, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/></Types>`,
		"_rels/.rels":          `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/></Relationships>`,
		"word/media/image1.png": "SCHOOL_BADGE_PNG",
		"word/styles.xml":       `<?xml version="1.0" encoding="UTF-8"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<w:body>` +
			`<w:p><w:r><w:t>校级封面保留文本</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>模板摘要示例文字</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>模板正文示例文字</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>[1] 模板文献示例</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`,
	})

	// 2. 学生原稿：含图片、OMML 公式、脚注、书签与普通段落
	writeTestDocx(t, studentSrc, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/></Types>`,
		"_rels/.rels":          `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/></Relationships>`,
		"word/media/image1.png":        "STUDENT_EXPERIMENT_FIGURE_PNG",
		"word/footnotes.xml":           `<?xml version="1.0" encoding="UTF-8"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:type="separator" w:id="-1"/><w:footnote w:id="1"><w:p><w:r><w:t>实验数据说明脚注</w:t></w:r></w:p></w:footnote></w:footnotes>`,
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml">` +
			`<w:body>` +
			`<w:p><w:r><w:t>摘要</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>学生论文中文摘要正文内容。</w:t></w:r></w:p>` +
			`<w:p w14:paraId="STU01"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p w14:paraId="STU02"><w:bookmarkStart w:id="0" w:name="bm_eq"/><m:oMath><m:r><m:t>a^2+b^2=c^2</m:t></m:r></m:oMath><w:r><w:footnoteReference w:id="1"/></w:r><w:bookmarkEnd w:id="0"/></w:p>` +
			`<w:p w14:paraId="STU03"><w:r><w:drawing><a:blip r:embed="rId1"/></w:drawing></w:r></w:p>` +
			`<w:p w14:paraId="STU04"><w:r><w:t>参考文献</w:t></w:r></w:p>` +
			`<w:p w14:paraId="STU05"><w:r><w:t>[1] 张三. 自动排版系统[J]. 计算机学报, 2026.</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`,
	})

	ctx := context.Background()
	compiled, autoSlotted, err := templatecompile.NewCompiler().CompileAutoSlotted(ctx, schoolTpl, templatecompile.CompileOptions{
		SchoolID:     "demo",
		TemplateName: "school-tpl",
		Version:      "1.0",
		OutputDir:    filepath.Join(tmp, "compiled"),
	})
	if err != nil || !autoSlotted {
		t.Fatalf("CompileAutoSlotted = (%t, %v)", autoSlotted, err)
	}
	parsed, err := paperparse.NewParser().Parse(ctx, studentSrc)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	mapping, err := blockmap.NewMapper().Map(compiled, parsed)
	if err != nil {
		t.Fatalf("Map() error = %v", err)
	}
	profile, err := templateprofile.Extract(schoolTpl)
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	if err := NewTransplanter().Generate(ctx, GenerateInput{
		CompiledTemplate: compiled,
		Mapping:          mapping,
		OutputPath:       outputPath,
		SourcePath:       studentSrc,
		TemplateProfile:  profile,
	}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	outPkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	outDocBytes, _ := outPkg.Get("word/document.xml")
	outDoc := string(outDocBytes)
	for _, want := range []string{
		"校级封面保留文本",
		"学生论文中文摘要正文内容。",
		"a^2+b^2=c^2",
		"<w:drawing>",
		"<w:footnoteReference",
		"bm_eq",
		"自动排版系统",
	} {
		if !strings.Contains(outDoc, want) {
			t.Errorf("assembled output missing %q: %s", want, outDoc)
		}
	}
	// 验证模板校徽 PNG 未被覆盖，学生实验图完整带入
	badge, _ := outPkg.Get("word/media/image1.png")
	if string(badge) != "SCHOOL_BADGE_PNG" {
		t.Errorf("school template badge was corrupted: %q", string(badge))
	}
	fnBytes, ok := outPkg.Get("word/footnotes.xml")
	if !ok || !strings.Contains(string(fnBytes), "实验数据说明脚注") {
		t.Errorf("student footnote was not migrated: %v %s", ok, string(fnBytes))
	}
	relsBytes, _ := outPkg.Get("word/_rels/document.xml.rels")
	if !strings.Contains(string(relsBytes), "image1_src_") {
		t.Errorf("student figure media rel missing: %s", string(relsBytes))
	}
}
