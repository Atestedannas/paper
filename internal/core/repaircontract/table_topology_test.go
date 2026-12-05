package repaircontract

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestTableTopologyPreserved(t *testing.T) {
	const table = `<w:tbl><w:tblGrid><w:gridCol w:w="1000"/><w:gridCol w:w="1000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>Same text</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	for _, tc := range []struct {
		name, table string
		damaged     bool
	}{
		{"same", table, false},
		{"horizontal merge", strings.Replace(table, `w:gridSpan w:val="2"`, `w:gridSpan w:val="1"`, 1), true},
		{"vertical merge", strings.Replace(table, `<w:vMerge w:val="restart"/>`, "", 1), true},
		{"column lost", strings.Replace(table, `<w:gridCol w:w="1000"/>`, "", 1), true},
		{"width only", strings.ReplaceAll(table, `w:w="1000"`, `w:w="1200"`), false},
		{"font only", strings.Replace(table, "<w:r>", `<w:r><w:rPr><w:sz w:val="24"/></w:rPr>`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrap := func(body string) string {
				return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`
			}
			before, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": wrap(table)}))
			if err != nil {
				t.Fatal(err)
			}
			after, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": wrap(tc.table)}))
			if err != nil {
				t.Fatal(err)
			}
			issues := ValidateStructurePreserved(before, after)
			if got := hasStructureIssue(issues, "structure_table_topology"); got != tc.damaged {
				t.Errorf("ValidateStructurePreserved(%s) table damage=%t, want %t: %v", tc.name, got, tc.damaged, issues)
			}
		})
	}
}

func TestPublicTableMergeMutation(t *testing.T) {
	source := os.Getenv("PAPER_TABLE_THESIS")
	if source == "" {
		t.Skip("set PAPER_TABLE_THESIS to public original DOCX")
	}
	pkg, err := ooxmlpkg.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	body, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("document.xml missing")
	}
	match := regexp.MustCompile(`<w:gridSpan\b[^>]*/>`).FindIndex(body)
	if match == nil {
		t.Fatal("public sample lacks explicit merged cells")
	}
	mutated := append([]byte(nil), body[:match[0]]...)
	mutated = append(mutated, body[match[1]:]...)
	if err := pkg.Set("word/document.xml", mutated); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "merge-lost.docx")
	if err := pkg.Write(output); err != nil {
		t.Fatal(err)
	}
	before, err := CaptureStructure(source)
	if err != nil {
		t.Fatal(err)
	}
	after, err := CaptureStructure(output)
	if err != nil {
		t.Fatal(err)
	}
	issues := ValidateStructurePreserved(before, after)
	if !hasStructureIssue(issues, "structure_table_topology") {
		t.Fatalf("merged-cell mutation issues=%v, want structure_table_topology", issues)
	}
	t.Logf("public merged-cell loss detected; formula counts=%d/%d, table topology identities=%d/%d", before.Formulas, after.Formulas, len(before.TableTopology), len(after.TableTopology))
}
