package paperast

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestExtractUsesInheritedOutlineBeforeSectionClassification(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inherited-outline.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, text := range map[string]string{
		"word/styles.xml": `<w:styles><w:style w:type="paragraph" w:styleId="BaseChapter"><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="ThesisChapter"><w:basedOn w:val="BaseChapter"/></w:style></w:styles>`,
		"word/document.xml": `<w:document><w:body>` +
			`<w:p><w:pPr><w:pStyle w:val="ThesisChapter"/></w:pPr><w:r><w:t>绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>这是正文内容。</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:pStyle w:val="ThesisChapter"/><w:outlineLvl w:val="9"/></w:pPr><w:r><w:t>已取消大纲的普通段落。</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>样式名字不是可靠标题证据。</w:t></w:r></w:p>` +
			`</w:body></w:document>`,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	assertRole(t, snapshot, "绪论", "heading", "body")
	assertRole(t, snapshot, "这是正文内容。", "body_paragraph", "body")
	assertRole(t, snapshot, "已取消大纲的普通段落。", "body_paragraph", "body")
	assertRole(t, snapshot, "样式名字不是可靠标题证据。", "body_paragraph", "body")
	if snapshot.Nodes[0].LogicalLevel != 1 || snapshot.Stats.Headings != 1 {
		t.Errorf("Extract(inherited outline) level/headings = %d/%d, want 1/1", snapshot.Nodes[0].LogicalLevel, snapshot.Stats.Headings)
	}
}

func TestEnglishContentsProtectsEntriesFromHeadingClassification(t *testing.T) {
	for _, title := range []string{"Contents", "TABLE OF CONTENTS"} {
		doc := `<w:document><w:body><w:p><w:r><w:t>` + title + `</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:r><w:t>Abstract2</w:t></w:r></w:p>` +
			`<w:p><w:pPr><w:pStyle w:val="TOC2"/></w:pPr><w:r><w:t>1.1 Methods5</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>Contents of the sample are discussed below.</w:t></w:r></w:p></w:body></w:document>`
		got := ExtractDocumentXML(doc)
		for i, want := range []string{"toc_title", "toc_entry", "toc_entry", "heading", "body_paragraph"} {
			if got.Nodes[i].SemanticRole != want {
				t.Errorf("ExtractDocumentXML(%s) node %d role=%s, want %s", title, i, got.Nodes[i].SemanticRole, want)
			}
		}
	}
}

func TestLongOutlineParagraphRequiresReview(t *testing.T) {
	prose := strings.Repeat("This paragraph explains the experimental results. ", 8)
	for _, direct := range []bool{false, true} {
		properties := `<w:pPr><w:pStyle w:val="Heading2"/></w:pPr>`
		styles := map[int]templateprofile.StyleRule{1: {
			OutlineLevel: "1",
			PropertyEvidence: map[string]templateprofile.PropertyEvidence{
				"OutlineLevel": {State: "resolved", Source: "style:Heading2", Value: "1"},
			},
		}}
		if direct {
			properties = `<w:pPr><w:outlineLvl w:val="1"/></w:pPr>`
			styles = nil
		}
		doc := `<w:document><w:body><w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p>` + properties + `<w:r><w:t>` + prose + `</w:t></w:r></w:p><w:p><w:r><w:t>2 Results</w:t></w:r></w:p></w:body></w:document>`
		got := extractDocumentXML(doc, styles)
		if node := got.Nodes[1]; node.SemanticRole != "unknown" || node.LogicalLevel != 0 || node.Confidence >= .9 || node.Text != strings.TrimSpace(prose) {
			t.Errorf("long outline paragraph (direct=%v): role/level/confidence=%s/%d/%g, want unknown/0/<.9 with preserved text", direct, node.SemanticRole, node.LogicalLevel, node.Confidence)
		}
		if got.Nodes[2].SemanticRole != "heading" || got.Nodes[2].LogicalLevel != 1 {
			t.Errorf("long outline paragraph (direct=%v) changed following valid heading: %#v", direct, got.Nodes[2])
		}
	}
}

func TestExtractDocumentXMLRejectsNumericProseWithoutOutlineEvidence(t *testing.T) {
	for _, tc := range []struct {
		text  string
		level int
	}{
		{"2026 年完成实验。", 0},
		{"2026 年实验数据", 0},
		{"3.14 mg/L。", 0},
		{"1.2 mm 厚度", 0},
		{"8.7×10-2", 0},
		{"1.2.3.4.5 过深编号", 0},
		{"1.1研究方法", 2},
		{"1.2.3.4 四级标题", 4},
		{"2 Results", 1},
		{"3Results", 1},
	} {
		t.Run(tc.text, func(t *testing.T) {
			snapshot := ExtractDocumentXML(`<w:document><w:body><w:p><w:r><w:t>第一章 绪论</w:t></w:r></w:p><w:p><w:r><w:t>` + tc.text + `</w:t></w:r></w:p></w:body></w:document>`)
			node := snapshot.Nodes[1]
			want := "body_paragraph"
			if tc.level > 0 {
				want = "heading"
			}
			if node.SemanticRole != want || node.LogicalLevel != tc.level {
				t.Errorf("ExtractDocumentXML(%q) role/level = %s/%d, want %s/%d", tc.text, node.SemanticRole, node.LogicalLevel, want, tc.level)
			}
		})
	}
}

func TestExtractDocumentXMLUsesCurrentDirectOutlineOnly(t *testing.T) {
	for _, tc := range []struct {
		name, properties, text string
		level                  int
	}{
		{"historical outline", `<w:pPr><w:pPrChange w:id="1"><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:pPrChange></w:pPr>`, "此处只是说明段落。", 0},
		{"current outline wins", `<w:pPr><w:pPrChange w:id="1"><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:pPrChange><w:outlineLvl w:val="1"/></w:pPr>`, "当前二级标题", 2},
		{"explicit outline preserves numeric heading", `<w:pPr><w:outlineLvl w:val="0"/></w:pPr>`, "2026 年实验数据", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := ExtractDocumentXML(`<w:document><w:body><w:p>` + tc.properties + `<w:r><w:t>` + tc.text + `</w:t></w:r></w:p></w:body></w:document>`)
			node := snapshot.Nodes[0]
			want := "body_paragraph"
			if tc.level > 0 {
				want = "heading"
			}
			if node.SemanticRole != want || node.LogicalLevel != tc.level {
				t.Errorf("ExtractDocumentXML(%q) role/level = %s/%d, want %s/%d", tc.name, node.SemanticRole, node.LogicalLevel, want, tc.level)
			}
		})
	}
}
