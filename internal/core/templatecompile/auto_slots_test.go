package templatecompile

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestAnalyzeAndInjectAutoSlotsPreservesCoverAndSectPr(t *testing.T) {
	schoolDoc := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>xx大学毕业论文 题目</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>摘 要</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>模板摘要示例正文应被槽位替代</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>关键词：示例</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>模板正文示例段1</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>模板正文示例段2</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[1] 模板示例文献</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>致 谢</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>感谢模板导师</w:t></w:r></w:p>` +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>` +
		`</w:body></w:document>`

	slotted, injected, changed := AnalyzeAndInjectAutoSlots(schoolDoc)
	if !changed {
		t.Fatal("expected auto-slotting to modify school template XML")
	}
	for _, want := range []string{"abstract_cn_body", "content_blocks", "references", "acknowledgement"} {
		found := false
		for _, got := range injected {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing auto slot %q in %v", want, injected)
		}
	}
	for _, wantXML := range []string{
		"xx大学毕业论文 题目",
		`w:fmt="upperRoman" w:start="1"`,
		"{{abstract_cn_body}}",
		"{{content_blocks}}",
		"{{references}}",
		"{{acknowledgement}}",
	} {
		if !strings.Contains(slotted, wantXML) {
			t.Errorf("auto-slotted XML missing %s in %s", wantXML, slotted)
		}
	}
	for _, deletedExample := range []string{"模板摘要示例正文应被槽位替代", "模板正文示例段1", "模板示例文献", "感谢模板导师"} {
		if strings.Contains(slotted, deletedExample) {
			t.Errorf("sample text %q should have been replaced by slot: %s", deletedExample, slotted)
		}
	}
}

func TestCompileAutoSlottedNormalTemplate(t *testing.T) {
	tmp := t.TempDir()
	tplPath := filepath.Join(tmp, "normal_school.docx")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/></Types>`,
		"_rels/.rels":          `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/styles.xml":      `<?xml version="1.0" encoding="UTF-8"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml":    `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:r><w:t>正文模板要求：宋体小四号</w:t></w:r></w:p><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`,
	}
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tplPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if !SupportsAutoSlotting(tplPath) {
		t.Fatal("expected SupportsAutoSlotting to return true")
	}

	compiled, autoSlotted, err := NewCompiler().CompileAutoSlotted(context.Background(), tplPath, CompileOptions{
		SchoolID:     "demo",
		TemplateName: "demo-tpl",
		Version:      "1.0",
		OutputDir:    filepath.Join(tmp, "out"),
	})
	if err != nil || !autoSlotted {
		t.Fatalf("CompileAutoSlotted = (%v, %t, %v)", compiled, autoSlotted, err)
	}
	pkg, err := ooxmlpkg.Open(compiled.SkeletonPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := pkg.Get("word/document.xml")
	if !strings.Contains(string(raw), "{{content_blocks}}") {
		t.Fatalf("expected auto-slotted skeleton to contain {{content_blocks}}: %s", string(raw))
	}
}

func TestAutoSlotsRealCQTemplateCropsGuideAndStripsCallouts(t *testing.T) {
	cqPath := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	luPath := filepath.Join("..", "..", "..", "uploads", "cq", "19软工9半卢堰鑫.docx")
	if _, err := os.Stat(cqPath); err != nil {
		t.Skipf("real CQ template unavailable: %v", err)
	}
	if IsPureCompletedThesisExemplar(cqPath) {
		t.Errorf("IsPureCompletedThesisExemplar(cq/template.docx) = true, want false")
	}
	if _, err := os.Stat(luPath); err == nil {
		if !IsPureCompletedThesisExemplar(luPath) {
			t.Errorf("IsPureCompletedThesisExemplar(19软工9半卢堰鑫.docx) = false, want true")
		}
	}

	pkg, err := ooxmlpkg.Open(cqPath)
	if err != nil {
		t.Fatalf("Open(%s): %v", cqPath, err)
	}
	raw, _ := pkg.Get("word/document.xml")
	slotted, injected, changed := AnalyzeAndInjectAutoSlotsScoped(string(raw), "science")
	if !changed {
		t.Fatal("AnalyzeAndInjectAutoSlotsScoped(cq, science) changed = false, want true")
	}
	for _, wantSlot := range []string{"abstract_cn_body", "abstract_en_body", "content_blocks", "references", "acknowledgement"} {
		if !containsAutoSlot(injected, wantSlot) {
			t.Errorf("injected slots %v missing %q", injected, wantSlot)
		}
	}
	for _, forbidden := range []string{"本科毕业设计（论文）撰写要求", "农夫山泉", "中间间隔两字符", "钇铝石榴石(Y3Al5O12,YAG)具有良好的光学性能"} {
		if strings.Contains(slotted, forbidden) {
			t.Errorf("slotted CQ XML still contains unstripped guide/other-sample/callout text %q", forbidden)
		}
	}
}
