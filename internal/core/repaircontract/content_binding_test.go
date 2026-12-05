package repaircontract

import (
	"strings"
	"testing"
)

func TestContentBindingsRejectSilentDamage(t *testing.T) {
	const notes = `<w:p><w:r><w:t>Alpha</w:t><w:footnoteReference w:id="1"/></w:r></w:p><w:p><w:r><w:t>Beta</w:t><w:footnoteReference w:id="2"/></w:r></w:p>`
	const revision = `<w:p><w:del w:id="5" w:author="Editor"><w:r><w:delText>old text</w:delText></w:r></w:del><w:ins w:id="6" w:author="Editor"><w:r><w:t>new text</w:t></w:r></w:ins></w:p>`
	const table = `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	swapped := strings.NewReplacer(`w:id="1"`, `w:id="2"`, `w:id="2"`, `w:id="1"`).Replace(notes)
	for _, tc := range []struct{ name, before, after, issue string }{
		{"note targets", notes, swapped, "structure_note_binding"},
		{"endnote targets", strings.ReplaceAll(notes, "footnoteReference", "endnoteReference"), strings.ReplaceAll(swapped, "footnoteReference", "endnoteReference"), "structure_note_binding"},
		{"note marker moved within paragraph", `<w:p><w:r><w:t>A</w:t><w:footnoteReference w:id="1"/><w:t>B</w:t></w:r></w:p>`, `<w:p><w:r><w:t>AB</w:t><w:footnoteReference w:id="1"/></w:r></w:p>`, "structure_note_binding"},
		{"deleted revision text", revision, strings.Replace(revision, "old text", "lost text", 1), "structure_revision_content"},
		{"accepted insertion", revision, strings.ReplaceAll(strings.ReplaceAll(revision, `<w:ins w:id="6" w:author="Editor">`, ""), "</w:ins>", ""), "structure_revision_content"},
		{"cell content swapped", table, strings.NewReplacer(">A<", ">B<", ">B<", ">A<").Replace(table), "structure_table_content"},
		{"nested cell content swapped", strings.Replace(table, ">A</w:t></w:r></w:p>", ">A</w:t></w:r></w:p>"+table, 1), strings.Replace(table, ">A</w:t></w:r></w:p>", ">A</w:t></w:r></w:p>"+strings.NewReplacer(">A<", ">B<", ">B<", ">A<").Replace(table), 1), "structure_table_content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrap := func(body string) string {
				return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`
			}
			a, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": wrap(tc.before)}))
			if err != nil {
				t.Fatal(err)
			}
			b, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": wrap(tc.after)}))
			if err != nil {
				t.Fatal(err)
			}
			if issues := ValidateStructurePreserved(a, b); !hasStructureIssue(issues, tc.issue) {
				t.Errorf("%s issues=%v, want %s", tc.name, issues, tc.issue)
			}
		})
	}
}

func TestContentBindingsAllowFormattingAndFieldRefresh(t *testing.T) {
	const before = `<w:tbl><w:tr><w:tc><w:p><w:ins w:id="4"><w:r><w:t>AlphaBeta</w:t></w:r></w:ins><w:r><w:endnoteReference w:id="2"/></w:r><w:fldSimple w:instr="PAGE"><w:r><w:t>1</w:t></w:r></w:fldSimple></w:p></w:tc></w:tr></w:tbl>`
	after := strings.Replace(before, `<w:r><w:t>AlphaBeta</w:t></w:r>`, `<w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>Alpha</w:t></w:r><w:r><w:t>Beta</w:t></w:r>`, 1)
	after = strings.Replace(after, `<w:t>1</w:t>`, `<w:t>20</w:t>`, 1)
	wrap := func(s string) string {
		return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + s + `</w:body></w:document>`
	}
	a, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": wrap(before)}))
	if err != nil {
		t.Fatal(err)
	}
	b, err := CaptureStructure(writeStructurePackage(t, map[string]string{"word/document.xml": wrap(after)}))
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateStructurePreserved(a, b); len(issues) != 0 {
		t.Errorf("formatting and PAGE refresh: got %v, want no issues", issues)
	}
}
