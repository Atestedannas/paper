package eval

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTemplatePaginationAndComplexSizeRoundTrip(t *testing.T) {
	properties := func(value string) string {
		return fmt.Sprintf(`<w:keepNext w:val="%[1]s"/><w:keepLines w:val="%[1]s"/><w:widowControl w:val="%[1]s"/>`, value)
	}
	paragraph := func(id, text, ppr, rpr string) string {
		return fmt.Sprintf(`<w:p w14:paraId="%s"><w:pPr>%s</w:pPr><w:r><w:rPr>%s</w:rPr><w:t>%s</w:t></w:r></w:p>`, id, ppr, rpr, text)
	}
	for _, tc := range []struct {
		name, template, extra, student string
		want, review                   bool
	}{
		{name: "inherited_on", template: "true", student: "false", want: true},
		{name: "inherited_off", template: "false", student: "true"},
		{name: "conflict_preserves_on", template: "true", extra: "false", student: "true", want: true, review: true},
		{name: "conflict_preserves_off", template: "true", extra: "false", student: "false", review: true},
		{name: "invalid_preserves_on", template: "true", extra: "invalid", student: "true", want: true, review: true},
		{name: "invalid_preserves_off", template: "true", extra: "invalid", student: "false", review: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			template, student := filepath.Join(dir, "template.docx"), filepath.Join(dir, "student.docx")
			title := paragraph("A001", "参考文献", "", "")
			body := title + paragraph("A002", "[1] 模板参考文献", `<w:pStyle w:val="Child"/>`, `<w:szCs w:val="36"/>`)
			if tc.extra != "" {
				body += paragraph("A003", "[2] 另一条模板参考文献", `<w:pStyle w:val="Child"/>`+properties(tc.extra), `<w:szCs w:val="36"/>`)
			}
			styles := `<w:style w:type="paragraph" w:styleId="Parent"><w:pPr>` + properties(tc.template) + `</w:pPr></w:style><w:style w:type="paragraph" w:styleId="Child"><w:basedOn w:val="Parent"/></w:style>`
			writeDOCX(t, template, []byte(body), []byte(styles))
			profile, err := templateprofile.Extract(template)
			if err != nil {
				t.Fatal(err)
			}
			const text = "[1] 保留学生原始正文 Arabic العربية"
			writeDOCX(t, student, []byte(title+paragraph("B001", text, properties(tc.student), `<w:cs/><w:sz w:val="30"/><w:szCs w:val="20"/>`)), nil)
			assignments := classifyDOCX(t, student)
			found := false
			for _, item := range templateapply.BuildRoleFormatPlan(profile, assignments) {
				if item.NodeID != "p:B001" {
					continue
				}
				found = true
				if !item.Apply {
					t.Fatalf("BuildRoleFormatPlan(%s) = %+v, want executable complex size", tc.name, item)
				}
				for _, name := range []string{"KeepNext", "KeepLines", "WidowControl"} {
					if slices.Contains(item.ReviewProperties, name) != tc.review {
						t.Errorf("BuildRoleFormatPlan(%s) review=%v, want %s review=%t", tc.name, item.ReviewProperties, name, tc.review)
					}
				}
			}
			if !found {
				t.Fatal("student reference missing from plan")
			}
			if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), student, profile, assignments); err != nil {
				t.Fatal(err)
			}
			got := readParagraphs(t, student)["B001"]
			if got.Text != text {
				t.Errorf("saved DOCX text=%q, want %q", got.Text, text)
			}
			for path, want := range map[string]string{"r/rPr/sz/@val": "30", "r/rPr/szCs/@val": "36"} {
				if values := got.Values[path]; len(values) != 1 || values[0] != want {
					t.Errorf("saved DOCX %s=%v, want [%s]", path, values, want)
				}
			}
			// Inspect saved XML independently of the production style resolver.
			decoder := xml.NewDecoder(strings.NewReader(got.Raw))
			counts := map[string]int{}
			var stack []string
			for {
				token, err := decoder.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				switch token := token.(type) {
				case xml.StartElement:
					name := token.Name.Local
					if len(stack) == 2 && stack[1] == "pPr" && slices.Contains([]string{"keepNext", "keepLines", "widowControl"}, name) {
						counts[name]++
						on := true
						for _, attr := range token.Attr {
							if attr.Name.Local == "val" {
								on = attr.Value == "1" || attr.Value == "true" || attr.Value == "on"
							}
						}
						if on != tc.want {
							t.Errorf("saved DOCX %s=%t, want %t", name, on, tc.want)
						}
					}
					stack = append(stack, name)
				case xml.EndElement:
					stack = stack[:len(stack)-1]
				}
			}
			for _, name := range []string{"keepNext", "keepLines", "widowControl"} {
				if counts[name] != 1 {
					t.Errorf("saved DOCX %s count=%d, want 1", name, counts[name])
				}
			}
			if issues, err := templateapply.ValidateRoleFormatPlan(context.Background(), student, profile, assignments); err != nil || len(issues) != 0 {
				t.Errorf("ValidateRoleFormatPlan(%s)=%v, %v; want no mismatch on executable properties", tc.name, issues, err)
			}
		})
	}
}

func TestMinorityConflictRepairAndTemplateReplacement(t *testing.T) {
	dir := t.TempDir()
	template := filepath.Join(dir, "template.docx")
	input := filepath.Join(dir, "input.docx")
	paragraph := func(id, text, size, font string) string {
		return fmt.Sprintf(`<w:p w14:paraId="%s"><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="%s" w:ascii="Times New Roman"/><w:sz w:val="%s"/></w:rPr><w:t>%s</w:t></w:r></w:p>`, id, font, size, text)
	}
	title := paragraph("A001", "参考文献", "28", "黑体")
	writeDOCX(t, input, []byte(title+paragraph("B001", "[1] 学生参考文献测试条目", "30", "黑体")), nil)
	// Replace the selected template at exactly the same path. The second run
	// must use its new size instead of the first extraction or a school default.
	for _, tc := range []struct {
		name, size, minority, want string
		conflict                   bool
	}{
		{"conflicting", "21", "24", "30", true},
		{"replaced", "26", "26", "26", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := title + paragraph("A002", "[1] 第一条模板参考文献", tc.size, "宋体") + paragraph("A003", "[2] 第二条模板参考文献", tc.size, "宋体") + paragraph("A004", "[3] 第三条模板参考文献", tc.minority, "宋体")
			writeDOCX(t, template, []byte(body), nil)
			profile, err := templateprofile.Extract(template)
			if err != nil {
				t.Fatal(err)
			}
			assignments := classifyDOCX(t, input)
			plan := templateapply.BuildRoleFormatPlan(profile, assignments)
			found := false
			for _, item := range plan {
				if item.Role == "references" {
					found = true
					if !item.Apply || slices.Contains(item.ReviewProperties, "FontSizeHalfPt") != tc.conflict {
						t.Fatalf("BuildRoleFormatPlan(%s) = %#v, want apply with size review=%t", tc.name, item, tc.conflict)
					}
				}
			}
			if !found {
				t.Fatal("reference target missing from actual DOCX plan")
			}
			output := filepath.Join(dir, tc.name+".docx")
			copyFile(t, input, output)
			if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), output, profile, assignments); err != nil {
				t.Fatal(err)
			}
			got := readParagraphs(t, output)["B001"]
			for path, want := range map[string]string{"r/rPr/sz/@val": tc.want, "r/rPr/rFonts/@eastAsia": "宋体"} {
				if values := got.Values[path]; len(values) != 1 || values[0] != want {
					t.Errorf("saved DOCX(%s) %s = %v, want [%s]", tc.name, path, values, want)
				}
			}
			if got.Text != "[1] 学生参考文献测试条目" {
				t.Errorf("saved DOCX(%s) text = %q, want original content", tc.name, got.Text)
			}
		})
	}
}

func TestBooleanConflictPreservesBothOriginalValuesWhileRepairingSize(t *testing.T) {
	dir := t.TempDir()
	template := filepath.Join(dir, "template.docx")
	paragraph := func(id, text, size, bold string) string {
		return fmt.Sprintf(`<w:p w14:paraId="%s"><w:r><w:rPr><w:sz w:val="%s"/><w:b w:val="%s"/></w:rPr><w:t>%s</w:t></w:r></w:p>`, id, size, bold, text)
	}
	title := paragraph("A001", "参考文献", "28", "true")
	writeDOCX(t, template, []byte(title+paragraph("A002", "[1] 第一条模板参考文献", "21", "true")+paragraph("A003", "[2] 第二条模板参考文献", "21", "true")+paragraph("A004", "[3] 第三条模板参考文献", "21", "false")), nil)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	for _, bold := range []string{"true", "false"} {
		t.Run(bold, func(t *testing.T) {
			file := filepath.Join(dir, "student-"+bold+".docx")
			writeDOCX(t, file, []byte(title+paragraph("B001", "[1] 保持原加粗状态的学生参考文献", "30", bold)), nil)
			assignments := classifyDOCX(t, file)
			if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), file, profile, assignments); err != nil {
				t.Fatal(err)
			}
			got := readParagraphs(t, file)["B001"].Values
			for path, want := range map[string]string{"r/rPr/b/@val": bold, "r/rPr/sz/@val": "21"} {
				if values := got[path]; len(values) != 1 || values[0] != want {
					t.Errorf("ApplyRoleFormatPlan(original bold=%s) %s = %v, want [%s]", bold, path, values, want)
				}
			}
			if issues, err := templateapply.ValidateRoleFormatPlan(context.Background(), file, profile, assignments); err != nil || len(issues) > 0 {
				t.Errorf("ValidateRoleFormatPlan(partially repaired bold=%s) = %v, %v; want no mismatch for executable properties", bold, issues, err)
			}
		})
	}
}

func TestHeadingWithMissingSizeCanSupplyExecutableSpacing(t *testing.T) {
	dir := t.TempDir()
	template := filepath.Join(dir, "template.docx")
	writeDOCX(t, template, []byte(`<w:p w14:paraId="A001"><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p><w:p w14:paraId="A002"><w:pPr><w:spacing w:line="340" w:lineRule="exact"/></w:pPr><w:r><w:t>2 研究方法</w:t></w:r></w:p>`), nil)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "student.docx")
	writeDOCX(t, file, []byte(`<w:p w14:paraId="B001"><w:pPr><w:spacing w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>1 学生章节</w:t></w:r></w:p>`), nil)
	if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), file, profile, classifyDOCX(t, file)); err != nil {
		t.Fatal(err)
	}
	got := readParagraphs(t, file)["B001"].Values
	for path, want := range map[string]string{"r/rPr/sz/@val": "28", "pPr/spacing/@line": "340", "pPr/spacing/@lineRule": "exact"} {
		if values := got[path]; len(values) != 1 || values[0] != want {
			t.Errorf("saved heading property %s = %v, want [%s] from both partial template samples", path, values, want)
		}
	}
}

func TestImplicitTemplateLineModeDoesNotRetainStudentExact(t *testing.T) {
	dir := t.TempDir()
	template := filepath.Join(dir, "template.docx")
	writeDOCX(t, template, []byte(`<w:p w14:paraId="A001"><w:pPr><w:spacing w:line="360"/></w:pPr><w:r><w:t>1 模板章节</w:t></w:r></w:p>`), nil)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "student.docx")
	writeDOCX(t, file, []byte(`<w:p w14:paraId="B001"><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:t>1 学生章节</w:t></w:r></w:p>`), nil)
	if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), file, profile, classifyDOCX(t, file)); err != nil {
		t.Fatal(err)
	}
	got := readParagraphs(t, file)["B001"].Values
	for path, want := range map[string]string{"pPr/spacing/@line": "360", "pPr/spacing/@lineRule": "auto"} {
		if values := got[path]; len(values) != 1 || values[0] != want {
			t.Errorf("saved heading %s = %v, want [%s] (template 1.5 lines, not 18pt)", path, values, want)
		}
	}
}
