package paperast_test

import (
	"archive/zip"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
)

func TestGoldenBodyCodeLabelIsNotPromotedToChapter(t *testing.T) {
	_, assignment := classifyGoldenBodyFixture(t, `<w:pPr><w:pStyle w:val="0zw"/><w:ind w:firstLine="480"/></w:pPr><w:r><w:t>2）PHP代码：</w:t></w:r>`, "", "")
	if assignment.Role != "body" {
		t.Errorf("Freeze(%q, source body style 0zw).Role = %q, want body; evidence=%v", "2）PHP代码：", assignment.Role, assignment.Evidence)
	}
}

func TestOrdinaryNumberedLabelsDoNotCreateHeadings(t *testing.T) {
	for _, text := range []string{"1）HTML代码：", "2）PHP代码：", "3)检查步骤", "2.1）运行示例"} {
		t.Run(text, func(t *testing.T) {
			_, assignment := classifyGoldenBodyFixture(t, `<w:pPr><w:pStyle w:val="0zw"/></w:pPr><w:r><w:t>`+html.EscapeString(text)+`</w:t></w:r>`, "", "")
			if assignment.Role != "body" {
				t.Errorf("Freeze(%q).Role = %q, want body; evidence=%v", text, assignment.Role, assignment.Evidence)
			}
		})
	}
}

func TestNumberedHeadingEvidenceStillOverridesOrdinaryLabelSyntax(t *testing.T) {
	for _, tc := range []struct {
		name, properties, styles, numbering string
	}{
		{name: "direct outline", properties: `<w:outlineLvl w:val="1"/>`},
		{name: "inherited outline", properties: `<w:pStyle w:val="school-heading"/>`, styles: `<w:style w:type="paragraph" w:styleId="school-heading"><w:name w:val="学校标题"/><w:basedOn w:val="0zw"/><w:pPr><w:outlineLvl w:val="1"/></w:pPr></w:style>`},
		{name: "outline with native numbering", properties: `<w:outlineLvl w:val="1"/><w:numPr><w:ilvl w:val="1"/><w:numId w:val="7"/></w:numPr>`, numbering: `<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:abstractNum w:abstractNumId="7"><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%2）"/></w:lvl></w:abstractNum><w:num w:numId="7"><w:abstractNumId w:val="7"/></w:num></w:numbering>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, assignment := classifyGoldenBodyFixture(t, `<w:pPr>`+tc.properties+`</w:pPr><w:r><w:t>2）学校允许的标题</w:t></w:r>`, tc.styles, tc.numbering)
			if assignment.Role != "heading_2" {
				t.Errorf("Freeze(%s).Role = %q, want heading_2; evidence=%v", tc.name, assignment.Role, assignment.Evidence)
			}
			if tc.numbering != "" && (node.Numbering == nil || node.Numbering.State != "resolved") {
				t.Errorf("Extract(%s).Numbering = %+v, want resolved native numbering", tc.name, node.Numbering)
			}
		})
	}
}

func TestBoldBodyProseDoesNotBecomeHeading(t *testing.T) {
	text := "随着计算机和互联网技术的迅速发展以及全球化进程的不断加速，互联网已经深入到人们的生活中。互联网已经在人们的生活，工作和学习等等各个方面发挥了巨大作用。"
	for _, bold := range []bool{false, true} {
		t.Run(fmt.Sprintf("bold=%t", bold), func(t *testing.T) {
			_, assignment := classifyGoldenBodyFixture(t, `<w:pPr><w:pStyle w:val="0zw"/></w:pPr><w:r><w:rPr><w:b w:val="`+fmt.Sprint(bold)+`"/></w:rPr><w:t>`+text+`</w:t></w:r>`, "", "")
			if assignment.Role != "body" {
				t.Errorf("Freeze(golden prose, bold=%t).Role = %q, want body; evidence=%v", bold, assignment.Role, assignment.Evidence)
			}
		})
	}
}

func TestNumberedLabelFixDoesNotBypassMissingHeadingParent(t *testing.T) {
	_, assignment := classifyGoldenBodyFixture(t, `<w:pPr><w:outlineLvl w:val="2"/></w:pPr><w:r><w:t>4.1.6 发布跑腿消息</w:t></w:r>`, "", "")
	if assignment.Role != "unknown" || !slices.Contains(assignment.Evidence, "tree:missing_heading_parent") {
		t.Errorf("Freeze(third-level heading without level-two parent) = %q/%v, want unknown with missing-parent evidence", assignment.Role, assignment.Evidence)
	}
}

func TestCodeListLabelDoesNotResetTheRealHeadingTree(t *testing.T) {
	paragraph := func(text string, outline int) string {
		properties := ""
		if outline >= 0 {
			properties = fmt.Sprintf(`<w:pPr><w:outlineLvl w:val="%d"/></w:pPr>`, outline)
		}
		return `<w:p>` + properties + `<w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	raw := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		paragraph("4 校园SNS系统的实现", 0) + paragraph("4.1 系统实现", 1) +
		paragraph("4.1.1 后台登录", 2) + paragraph("1）HTML代码：", -1) +
		paragraph("4.1.2 后台公告实现", 2) + `</w:body></w:document>`
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(paperast.ExtractDocumentXML(raw).Nodes))
	want := []string{"heading_1", "heading_2", "heading_3", "body", "heading_3"}
	if len(assignments) != len(want) {
		t.Fatalf("Freeze(real heading tree with local list label) returned %d roles, want %d", len(assignments), len(want))
	}
	for i, role := range want {
		if assignments[i].Role != role {
			t.Errorf("Freeze(real heading tree)[%d].Role = %q, want %q; evidence=%v", i, assignments[i].Role, role, assignments[i].Evidence)
		}
	}
}

func classifyGoldenBodyFixture(t *testing.T, target, extraStyles, numbering string) (paperast.Node, roleclassify.Assignment) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "code-label.docx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	pkg := zip.NewWriter(file)
	entries := map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body><w:p w14:paraId="35FC6924"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>4 校园SNS系统的实现</w:t></w:r></w:p><w:p w14:paraId="0B8A4390">` + target + `</w:p></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体" w:hAnsi="Times New Roman" w:cs="Times New Roman"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:styleId="0zw"><w:name w:val="0zw"/><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200" w:firstLine="200"/><w:jc w:val="both"/></w:pPr><w:rPr><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:style>` + extraStyles + `</w:styles>`,
	}
	if numbering != "" {
		entries["word/numbering.xml"] = numbering
	}
	for name, text := range entries {
		entry, err := pkg.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := pkg.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	ast, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
	if len(assignments) != 2 {
		t.Fatalf("Freeze(chapter and source body paragraph) returned %d assignments, want 2", len(assignments))
	}
	return ast.Nodes[1], assignments[1]
}
