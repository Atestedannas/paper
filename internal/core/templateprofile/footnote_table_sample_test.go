package templateprofile

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractSamplesTemplateFootnotesAndTableCellMargins(t *testing.T) {
	dir := t.TempDir()
	tplPath := filepath.Join(dir, "template.docx")

	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>这是正文示例段落内容，包含足够的文字长度以便采样。</w:t><w:footnoteReference w:id="1"/></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="8000" w:type="dxa"/><w:tblCellMar><w:top w:w="50" w:type="dxa"/><w:left w:w="120" w:type="dxa"/><w:bottom w:w="50" w:type="dxa"/><w:right w:w="120" w:type="dxa"/></w:tblCellMar></w:tblPr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>指标</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>结果</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>准确率</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>98%</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl>` +
		`</w:body></w:document>`

	footnotesXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>` +
		`<w:footnote w:id="1"><w:p><w:pPr><w:spacing w:line="260" w:lineRule="auto"/><w:jc w:val="both"/></w:pPr>` +
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:footnoteRef/></w:r>` +
		`<w:r><w:rPr><w:rFonts w:eastAsia="仿宋" w:ascii="Georgia"/><w:sz w:val="17"/></w:rPr><w:t>模板脚注样例文字。</w:t></w:r>` +
		`</w:p></w:footnote></w:footnotes>`

	f, err := os.Create(tplPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	writeEntry := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/></Types>`)
	writeEntry("_rels/.rels", `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`)
	writeEntry("word/document.xml", docXML)
	writeEntry("word/footnotes.xml", footnotesXML)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	profile, err := Extract(tplPath)
	if err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	fnRule, ok := profile.Styles["footnote"]
	if !ok {
		t.Fatalf("expected footnote style sampled from word/footnotes.xml")
	}
	if fnRule.FontEastAsia != "仿宋" || fnRule.FontSizeHalfPt != "17" || fnRule.Line != "260" || fnRule.Alignment != "both" {
		t.Fatalf("unexpected sampled footnote rule: %+v", fnRule)
	}
	rp := profile.RulePack
	if !rp.TableCellMarginSet || rp.TableCellMarginTopTwips != 50 || rp.TableCellMarginBottomTwips != 50 || rp.TableCellMarginLeftTwips != 120 || rp.TableCellMarginRightTwips != 120 {
		t.Fatalf("unexpected sampled table cell margins: %+v", rp)
	}
}
