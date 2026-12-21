package humanset

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteCategoryWorksheetsContainsObjectiveAnchorsAndNoPredictions(t *testing.T) {
	srcPath := filepath.Join(t.TempDir(), "rich_source.docx")
	writeMinimalDocx(t, srcPath, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/><Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/><Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`,
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/header1.xml": `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>示例高校毕业论文</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml": `<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGE </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:t>目 录</w:t></w:r></w:p>` +
			`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:hyperlink w:anchor="_Toc123"><w:r><w:t>1 绪论 1</w:t></w:r></w:hyperlink><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>这是用于工作表导出测试的正文段落。</w:t></w:r></w:p>` +
			`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>表头A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>表头B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1800" w:bottom="1440" w:left="1800"/></w:sectPr>` +
			`</w:body></w:document>`,
	})

	outDir := filepath.Join(t.TempDir(), "ws")
	files, err := WriteCategoryWorksheets(srcPath, "ws-doc-01", outDir)
	if err != nil {
		t.Fatalf("WriteCategoryWorksheets failed: %v", err)
	}
	if len(files) != 9 {
		t.Fatalf("generated %d files, want 9: %v", len(files), files)
	}

	readCSV := func(name string) [][]string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		rows, err := csv.NewReader(bytes.NewReader(trimmed)).ReadAll()
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		return rows
	}

	// 验证所有待人工填写列均为空，且绝不出现预测角色名
	nodeRows := readCSV("nodes.csv")
	if len(nodeRows) < 4 {
		t.Fatalf("nodes.csv rows=%d, want >=4", len(nodeRows))
	}
	for _, r := range nodeRows[1:] {
		if r[4] != "" || r[5] != "" || r[6] != "" {
			t.Fatalf("nodes.csv must leave role/apply/evidence_note blank, got %v", r)
		}
	}
	nodesRaw, _ := os.ReadFile(filepath.Join(outDir, "nodes.csv"))
	for _, forbidden := range []string{"heading_1", "toc_title", "confidence", "logical_level"} {
		if strings.Contains(string(nodesRaw), forbidden) {
			t.Fatalf("nodes.csv leaked prediction keyword %q", forbidden)
		}
	}

	pageRows := readCSV("page.csv")
	if len(pageRows) != 2 || pageRows[1][0] != "section:1" || pageRows[1][2] != "11906" || pageRows[1][4] != "" {
		t.Fatalf("unexpected page.csv rows: %v", pageRows)
	}

	tableRows := readCSV("table.csv")
	if len(tableRows) != 2 || !strings.Contains(tableRows[1][2], "表头A") || tableRows[1][3] != "" {
		t.Fatalf("unexpected table.csv rows: %v", tableRows)
	}

	hfRows := readCSV("header_footer.csv")
	if len(hfRows) != 3 || hfRows[1][0] != "word/footer1.xml" || hfRows[2][0] != "word/header1.xml" {
		t.Fatalf("unexpected header_footer.csv rows: %v", hfRows)
	}
	if !strings.Contains(hfRows[2][1], "示例高校毕业论文") || hfRows[2][2] != "" {
		t.Fatalf("unexpected header preview or non-blank property: %v", hfRows[2])
	}

	tocRows := readCSV("toc.csv")
	if len(tocRows) < 2 || tocRows[1][3] != "" {
		t.Fatalf("unexpected toc.csv rows: %v", tocRows)
	}

	for _, emptyHeaderOnly := range []string{"rule.csv", "output.csv", "protected_output.csv"} {
		rows := readCSV(emptyHeaderOnly)
		if len(rows) != 1 {
			t.Fatalf("%s expected header-only 1 row, got %d", emptyHeaderOnly, len(rows))
		}
	}
}
