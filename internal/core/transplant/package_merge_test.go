package transplant

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestMergeSourcePackageResourcesLossless(t *testing.T) {
	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "student.docx")
	dstPath := filepath.Join(tmp, "template.docx")

	// 学生包：含图片(rId1 -> media/image1.png)、外部超链接(rId2)、脚注(id=1)、书签(id=0)、列表(numId=5->abstractNumId=3)、OMML 公式、REF 域
	writeTestDocx(t, srcPath, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/></Types>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="https://example.edu/paper" TargetMode="External"/>` +
			`</Relationships>`,
		"word/media/image1.png": "STUDENT_PNG_BYTES",
		"word/footnotes.xml":    `<?xml version="1.0" encoding="UTF-8"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:type="separator" w:id="-1"/><w:footnote w:type="continuationSeparator" w:id="0"/><w:footnote w:id="1"><w:p><w:r><w:t>学生脚注内容</w:t></w:r></w:p></w:footnote></w:footnotes>`,
		"word/numbering.xml":    `<?xml version="1.0" encoding="UTF-8"?><w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="3"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum><w:num w:numId="5"><w:abstractNumId w:val="3"/></w:num></w:numbering>`,
		"word/document.xml":     `<w:document><w:body><w:p/></w:body></w:document>`,
	})

	// 模板包：已有同名不同内容图片(media/image1.png)、已有 rId1、已有脚注(id=1)、已有书签(id=0)、已有 numId=1
	writeTestDocx(t, dstPath, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/></Types>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>` +
			`</Relationships>`,
		"word/media/image1.png": "TEMPLATE_LOGO_BYTES",
		"word/footnotes.xml":    `<?xml version="1.0" encoding="UTF-8"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:type="separator" w:id="-1"/><w:footnote w:id="1"><w:p><w:r><w:t>模板脚注</w:t></w:r></w:p></w:footnote></w:footnotes>`,
		"word/numbering.xml":    `<?xml version="1.0" encoding="UTF-8"?><w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="1"/></w:num></w:numbering>`,
		"word/document.xml":     `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:bookmarkStart w:id="0" w:name="tpl"/><w:bookmarkEnd w:id="0"/></w:p></w:body></w:document>`,
	})

	srcPkg, err := ooxmlpkg.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	dstPkg, err := ooxmlpkg.Open(dstPath)
	if err != nil {
		t.Fatal(err)
	}

	blocks := []string{
		`<w:p w14:paraId="S001"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="5"/></w:numPr><w:sectPr/></w:pPr><w:bookmarkStart w:id="0" w:name="_Ref1"/><w:r><w:drawing><a:blip r:embed="rId1"/></w:drawing></w:r><w:hyperlink r:id="rId2"><w:r><w:t>链接</w:t></w:r></w:hyperlink><w:r><w:footnoteReference w:id="1"/></w:r><m:oMath><m:r><m:t>E=mc^2</m:t></m:r></m:oMath><w:r><w:instrText> REF _Ref1 </w:instrText></w:r><w:bookmarkEnd w:id="0"/></w:p>`,
	}
	merged, err := MergeSourcePackageResources(srcPkg, dstPkg, blocks)
	if err != nil {
		t.Fatalf("MergeSourcePackageResources failed: %v", err)
	}
	got := merged[0]
	// 原段 w14:paraId、OMML、REF 域必须保留，内部 sectPr 应清理
	if !strings.Contains(got, `w14:paraId="S001"`) || !strings.Contains(got, `<m:oMath>`) || !strings.Contains(got, `REF _Ref1`) {
		t.Errorf("lost preserved structures in merged block: %s", got)
	}
	if strings.Contains(got, `<w:sectPr`) {
		t.Errorf("unexpected source sectPr leaked into merged block: %s", got)
	}
	// 书签 ID 不能再用 0（已被模板占用）
	if strings.Contains(got, `<w:bookmarkStart w:id="0"`) || !strings.Contains(got, `<w:bookmarkStart w:id="1"`) || !strings.Contains(got, `<w:bookmarkEnd w:id="1"`) {
		t.Errorf("bookmark ID was not remapped cleanly: %s", got)
	}
	// 脚注应顺延到 w:id="2" 并写入 dst footnotes.xml
	if !strings.Contains(got, `<w:footnoteReference w:id="2"/>`) {
		t.Errorf("footnoteReference was not remapped to 2: %s", got)
	}
	fnBytes, _ := dstPkg.Get("word/footnotes.xml")
	if !strings.Contains(string(fnBytes), "学生脚注内容") || !strings.Contains(string(fnBytes), "模板脚注") {
		t.Errorf("footnotes.xml did not merge cleanly: %s", string(fnBytes))
	}
	// 编号 numId 应顺延到 2，abstractNum 顺延到 2
	if !strings.Contains(got, `<w:numId w:val="2"/>`) {
		t.Errorf("numId was not remapped cleanly: %s", got)
	}
	numBytes, _ := dstPkg.Get("word/numbering.xml")
	if !strings.Contains(string(numBytes), `w:abstractNumId="2"`) || !strings.Contains(string(numBytes), `w:numId="2"`) {
		t.Errorf("numbering.xml did not merge cleanly: %s", string(numBytes))
	}
	// 图片必须避免与模板 image1.png 撞车，原 TEMPLATE_LOGO_BYTES 不被覆盖
	logo, _ := dstPkg.Get("word/media/image1.png")
	if string(logo) != "TEMPLATE_LOGO_BYTES" {
		t.Fatalf("template image1.png was overwritten!")
	}
	if strings.Contains(got, `r:embed="rId1"`) {
		t.Errorf("image r:embed still points to template rId1: %s", got)
	}
	relsBytes, _ := dstPkg.Get("word/_rels/document.xml.rels")
	if !strings.Contains(string(relsBytes), "https://example.edu/paper") || !strings.Contains(string(relsBytes), "image1_src_") {
		t.Errorf("document.xml.rels missing merged media/hyperlink: %s", string(relsBytes))
	}
}

func TestMergeFrontMatterStripsUnpairedBookmarksAndRemapsPaired(t *testing.T) {
	srcPath := filepath.Join(t.TempDir(), "src.docx")
	dstPath := filepath.Join(t.TempDir(), "dst.docx")
	writeTestDocx(t, srcPath, map[string]string{
		"[Content_Types].xml":          `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":                  `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"></Relationships>`,
		"word/document.xml":            `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:sectPr/></w:body></w:document>`,
	})
	writeTestDocx(t, dstPath, map[string]string{
		"[Content_Types].xml":          `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":                  `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"></Relationships>`,
		"word/document.xml":            `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:bookmarkStart w:id="5" w:name="stu_bm"/><w:r><w:t>S</w:t></w:r><w:bookmarkEnd w:id="5"/></w:p><w:sectPr/></w:body></w:document>`,
	})
	srcPkg, err := ooxmlpkg.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	dstPkg, err := ooxmlpkg.Open(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	blocks := []string{
		`<w:p><w:bookmarkStart w:id="1" w:name="_OrphanStart"/><w:bookmarkStart w:id="2" w:name="_Paired"/><w:r><w:t>A</w:t></w:r><w:bookmarkEnd w:id="2"/><w:bookmarkEnd w:id="9"/></w:p>`,
	}
	merged, err := MergeFrontMatterPackageResources(srcPkg, dstPkg, blocks)
	if err != nil {
		t.Fatalf("MergeFrontMatterPackageResources() error = %v", err)
	}
	got := strings.Join(merged, "")
	if strings.Contains(got, "_OrphanStart") || strings.Contains(got, `w:id="9"`) {
		t.Fatalf("expected unpaired bookmarks stripped, got %s", got)
	}
	if !strings.Contains(got, `<w:bookmarkStart w:id="6" w:name="_Paired"/>`) || !strings.Contains(got, `<w:bookmarkEnd w:id="6"/>`) {
		t.Fatalf("expected paired bookmark remapped to id=6, got %s", got)
	}
}
