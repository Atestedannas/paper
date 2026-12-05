package fileprocessor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyTemplateHeaderFooterReusesBackMatterBoundaryAcrossPadding(t *testing.T) {
	const previous = `<w:p><w:pPr><w:sectPr><w:type w:val="continuous"/><w:pgNumType w:fmt="upperRoman" w:start="1"/><w:cols w:num="2"/></w:sectPr></w:pPr><w:r><w:t>正文末段</w:t></w:r></w:p>`
	const tail = `<w:sectPr><w:type w:val="nextPage"/><w:pgNumType w:fmt="decimal" w:start="1"/><w:cols w:num="1"/></w:sectPr>`
	for _, tc := range []struct {
		name, gap string
		want      int
		wantError bool
	}{
		{"empty paragraph", `<w:p><w:pPr><w:ind w:firstLineChars="200"/></w:pPr></w:p>`, 2, false},
		{"bookmark padding", `<w:p><w:bookmarkStart w:id="7" w:name="ref"/><w:bookmarkEnd w:id="7"/></w:p><w:p/>`, 2, false},
		{"table gap stops lookup", `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>末表</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p/>`, 3, false},
		{"content control gap stops lookup", `<w:sdt><w:sdtContent><w:p><w:r><w:t>附加正文</w:t></w:r></w:p></w:sdtContent></w:sdt><w:p/>`, 3, false},
		{"drawing stops lookup", `<w:p><w:r><w:drawing/></w:r></w:p><w:p/>`, 3, false},
		{"field stops lookup", `<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> REF example </w:instrText><w:fldChar w:fldCharType="end"/></w:r></w:p><w:p/>`, 3, false},
		{"table has no adjacent paragraph host", `<w:tbl><w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`, 2, true},
		{"content control has no adjacent paragraph host", `<w:sdt><w:sdtContent><w:p/></w:sdtContent></w:sdt>`, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			templatePath, outputPath := filepath.Join(dir, "template.docx"), filepath.Join(dir, "output.docx")
			wrap := func(body string) []byte {
				return []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`)
			}
			title := `<w:p><w:r><w:t>参考文献</w:t></w:r></w:p>`
			makePackage := func(body string) map[string][]byte {
				return map[string][]byte{
					"[Content_Types].xml":          []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`),
					"word/document.xml":            wrap(body),
					"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`),
				}
			}
			templatePrevious := strings.Replace(previous, `w:val="continuous"`, `w:val="nextPage"`, 1)
			if err := writeDocxEntries(templatePath, makePackage(templatePrevious+title+tail)); err != nil {
				t.Fatal(err)
			}
			source := previous + tc.gap + title + tail
			if err := writeDocxEntries(outputPath, makePackage(source)); err != nil {
				t.Fatal(err)
			}
			sourcePackage, err := os.ReadFile(outputPath)
			if err != nil {
				t.Fatal(err)
			}
			err = CopyTemplateHeaderFooter(templatePath, outputPath, nil)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "no adjacent paragraph host") {
					t.Errorf("CopyTemplateHeaderFooter(%s) error = %v, want no adjacent paragraph host", tc.name, err)
				}
				if got := readDocxEntry(t, outputPath, "word/document.xml"); got != string(wrap(source)) {
					t.Errorf("CopyTemplateHeaderFooter(%s) changed document without a safe boundary host: %s", tc.name, got)
				}
				actualPackage, readErr := os.ReadFile(outputPath)
				if readErr != nil || !bytes.Equal(actualPackage, sourcePackage) {
					t.Errorf("CopyTemplateHeaderFooter(%s) changed package without a safe boundary host; read error = %v", tc.name, readErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CopyTemplateHeaderFooter(%s) error = %v, want nil", tc.name, err)
			}
			got := readDocxEntry(t, outputPath, "word/document.xml")
			if count := strings.Count(got, "<w:sectPr"); count != tc.want {
				t.Errorf("CopyTemplateHeaderFooter(%s) sections = %d, want %d: %s", tc.name, count, tc.want, got)
			}
			if !strings.Contains(got, previous) || !strings.Contains(got, title) || (tc.want == 2 && !strings.Contains(got, title+tail)) {
				t.Errorf("CopyTemplateHeaderFooter(%s) = %s, want prior section preserved and existing target scope retained when reused", tc.name, got)
			}
			if strings.Join(extractDocxTextNodes(got), "") != strings.Join(extractDocxTextNodes(source), "") {
				t.Errorf("CopyTemplateHeaderFooter(%s) text changed", tc.name)
			}
			if tc.want == 2 && !strings.Contains(got, tc.gap) {
				t.Errorf("CopyTemplateHeaderFooter(%s) = %s, want padding and markers retained", tc.name, got)
			}
			if err := CopyTemplateHeaderFooter(templatePath, outputPath, nil); err != nil {
				t.Fatal(err)
			}
			if second := readDocxEntry(t, outputPath, "word/document.xml"); second != got {
				t.Errorf("CopyTemplateHeaderFooter(%s) second pass changed document", tc.name)
			}
		})
	}
}
