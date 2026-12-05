package fileprocessor

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const formatNoteHeaderOpen = `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:p><w:r><w:pict><v:shapetype id="_x0000_t63" o:spt="63"/>`
const formatNoteShapeOpen = `<v:shape id="format-note" o:spid="_x0000_s2050" type="#_x0000_t63" o:gfxdata="opaque-shape-backup"><v:textbox><w:txbxContent><w:p><w:r>`
const formatNoteShapeClose = `</w:r></w:p></w:txbxContent></v:textbox></v:shape>`
const formatNoteHeaderClose = `</w:pict></w:r><w:r><w:t>河北师范大学本科生毕业论文（设计）</w:t></w:r></w:p></w:hdr>`

func TestCopyTemplatePartClosureFiltersOnlyIndependentFormatNote(t *testing.T) {
	note := formatNoteShapeOpen + `<w:t>楷体小5</w:t>` + formatNoteShapeClose
	for _, tc := range []struct {
		name  string
		shape string
		keep  bool
	}{
		{name: "font and size callout", shape: note},
		{name: "split text runs", shape: formatNoteShapeOpen + `<w:t>楷体</w:t></w:r><w:r><w:t>小5</w:t>` + formatNoteShapeClose},
		{name: "Latin font and size", shape: strings.Replace(note, "楷体小5", "Times New Roman 小5", 1)},
		{name: "school name", shape: strings.Replace(note, "楷体小5", "河北师范大学本科生毕业论文（设计）", 1), keep: true},
		{name: "mixed content", shape: strings.Replace(note, "楷体小5", "楷体小5 本文讨论字体设计", 1), keep: true},
		{name: "typography discussion", shape: strings.Replace(note, "楷体小5", "正文使用宋体是本研究的主题", 1), keep: true},
		{name: "page field", shape: strings.Replace(note, `<w:t>`, `<w:fldChar w:fldCharType="begin"/><w:t>`, 1), keep: true},
		{name: "styleref field", shape: strings.Replace(note, `<w:t>`, `<w:instrText> STYLEREF 1 </w:instrText><w:t>`, 1), keep: true},
		{name: "relationship", shape: strings.Replace(note, `type="#_x0000_t63"`, `type="#_x0000_t63" r:id="rIdLogo"`, 1), keep: true},
		{name: "logo", shape: strings.Replace(note, `<v:textbox>`, `<v:imagedata r:id="rIdLogo"/><v:textbox>`, 1), keep: true},
		{name: "revision", shape: strings.Replace(note, `<w:t>楷体小5</w:t>`, `<w:ins w:author="Student"><w:t>楷体小5</w:t></w:ins>`, 1), keep: true},
		{name: "unrelated shape", shape: strings.Replace(note, `type="#_x0000_t63"`, `type="#_x0000_t202"`, 1), keep: true},
		{name: "external connector", shape: note + `<v:line id="arrow" from="format-note" to="5,5"/>`, keep: true},
		{name: "external Office shape binding", shape: note + `<o:relation idsrc="_x0000_s2050" iddest="_x0000_s2052"/>`, keep: true},
		{name: "shape hyperlink", shape: strings.Replace(note, `type="#_x0000_t63"`, `type="#_x0000_t63" href="https://example.org"`, 1), keep: true},
		{name: "opaque Office shape", shape: strings.Replace(note, `type="#_x0000_t63"`, `type="#_x0000_t63" o:ole="true"`, 1), keep: true},
		{name: "unknown child", shape: strings.Replace(note, `<w:t>`, `<w:sym w:font="Wingdings" w:char="F0FC"/><w:t>`, 1), keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := formatNoteHeaderOpen + tc.shape + formatNoteHeaderClose
			template := map[string][]byte{"word/header2.xml": []byte(header)}
			// The student's identical part must also remain intact when a cleaned
			// template part needs a separate destination name.
			output := map[string][]byte{"word/header2.xml": []byte(header)}
			copied := map[string]string{}
			destination, err := copyTemplatePartClosure("word/header2.xml", template, output, copied, map[string]bool{})
			if err != nil {
				t.Fatalf("copyTemplatePartClosure(%q) error = %v", tc.name, err)
			}
			want := header
			if !tc.keep {
				want = strings.Replace(header, tc.shape, "", 1)
			}
			if got := string(output[destination]); got != want {
				t.Errorf("copyTemplatePartClosure(%q) = %q, want %q", tc.name, got, want)
			}
			if got := string(output["word/header2.xml"]); got != header {
				t.Errorf("copyTemplatePartClosure(%q) student part = %q, want %q", tc.name, got, header)
			}
			if got := string(template["word/header2.xml"]); got != header {
				t.Errorf("copyTemplatePartClosure(%q) template part = %q, want %q", tc.name, got, header)
			}
			var parsed any
			if err := xml.Unmarshal(output[destination], &parsed); err != nil {
				t.Errorf("copyTemplatePartClosure(%q) XML error = %v, want valid XML", tc.name, err)
			}
		})
	}
}

func TestCopiedFooterFormatNoteKeepsPageFieldAndSeparateArrow(t *testing.T) {
	note := strings.ReplaceAll(formatNoteShapeOpen+`<w:t>Times New Roman小</w:t></w:r><w:r><w:t>5</w:t>`+formatNoteShapeClose, "_t63", "_t62")
	page := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> PAGE   \* MERGEFORMAT</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>I</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	arrow := `<v:line id="independent-arrow" from="1,1" to="5,5"/>`
	footer := strings.NewReplacer("w:hdr", "w:ftr", "_t63", "_t62", `o:spt="63"`, `o:spt="62"`).Replace(formatNoteHeaderOpen) + note + arrow + `</w:pict></w:r>` + page + `</w:p></w:ftr>`
	footer = strings.Replace(footer, "<w:p>", "<w:sdt><w:sdtContent><w:p>", 1)
	footer = strings.Replace(footer, "</w:ftr>", "</w:sdtContent></w:sdt></w:ftr>", 1)
	got, err := stripCopiedHeaderFooterFormatNotes("word/footer3.xml", []byte(footer))
	if err != nil {
		t.Fatalf("stripCopiedHeaderFooterFormatNotes(footer) error = %v", err)
	}
	if want := strings.Replace(footer, note, "", 1); string(got) != want {
		t.Errorf("stripCopiedHeaderFooterFormatNotes(footer) = %q, want %q", got, want)
	}
	for name, input := range map[string]string{
		"ordinary note text": `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>楷体小5</w:t></w:r></w:p></w:hdr>`,
		"revised shape":      formatNoteHeaderOpen + `<w:ins w:author="Student">` + strings.ReplaceAll(note, "_t62", "_t63") + `</w:ins>` + formatNoteHeaderClose,
	} {
		got, err := stripCopiedHeaderFooterFormatNotes("word/header2.xml", []byte(input))
		if err != nil || string(got) != input {
			t.Errorf("stripCopiedHeaderFooterFormatNotes(%q) = %q, %v, want unchanged XML", name, got, err)
		}
	}
	if got, err := stripCopiedHeaderFooterFormatNotes("word/document.xml", []byte(footer)); err != nil || string(got) != footer {
		t.Errorf("stripCopiedHeaderFooterFormatNotes(document.xml) = %q, %v, want unchanged XML", got, err)
	}
}

func TestCopyTemplatePartClosureRejectsMalformedFormatNoteXMLBeforeWriting(t *testing.T) {
	input := formatNoteHeaderOpen + formatNoteShapeOpen + `<w:t>楷体小5</w:t>`
	output := map[string][]byte{"word/header2.xml": []byte("student header")}
	copied := map[string]string{}
	if _, err := copyTemplatePartClosure("word/header2.xml", map[string][]byte{"word/header2.xml": []byte(input)}, output, copied, map[string]bool{}); err == nil {
		t.Error("copyTemplatePartClosure(malformed header) error = nil, want XML parse error")
	}
	if got := string(output["word/header2.xml"]); got != "student header" || len(output) != 1 || len(copied) != 0 {
		t.Errorf("copyTemplatePartClosure(malformed header) output = %q, parts=%d, copied=%d, want original single part and no copies", got, len(output), len(copied))
	}
}

func TestHebtuCopiedHeaderFormatNotePreservesStudentContent(t *testing.T) {
	const templatePath = "../../output/official-schools-batch3-20261008/hebtu-template.docx"
	const inputPath = "../../output/public-theses-20261001/song-2024-original.docx"
	if _, err := os.Stat(templatePath); os.IsNotExist(err) {
		t.Skip("local Hebtu reference fixture is unavailable")
	}
	templateBytes, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) error = %v", templatePath, err)
	}
	templateEntries, err := readDocxEntries(templatePath)
	if err != nil {
		t.Fatalf("readDocxEntries(%q) error = %v", templatePath, err)
	}
	inputBytes, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) error = %v", inputPath, err)
	}
	inputEntries, err := readDocxEntries(inputPath)
	if err != nil {
		t.Fatalf("readDocxEntries(%q) error = %v", inputPath, err)
	}
	outputPath := filepath.Join(t.TempDir(), "hebtu-header-copy.docx")
	if requested := os.Getenv("PAPER_HEBTU_COPY_OUTPUT"); requested != "" {
		outputPath, err = filepath.Abs(requested)
		if err != nil {
			t.Fatalf("filepath.Abs(%q) error = %v", requested, err)
		}
		for _, source := range []string{inputPath, templatePath} {
			absoluteSource, err := filepath.Abs(source)
			if err != nil || strings.EqualFold(outputPath, absoluteSource) {
				t.Fatalf("PAPER_HEBTU_COPY_OUTPUT = %q overlaps source %q or source path error = %v", outputPath, source, err)
			}
		}
	}
	if err := os.WriteFile(outputPath, inputBytes, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) error = %v", outputPath, err)
	}
	if err := copyTemplateHeaderFooterPackage(templatePath, outputPath); err != nil {
		t.Fatalf("copyTemplateHeaderFooterPackage(Hebtu) error = %v", err)
	}
	outputEntries, err := readDocxEntries(outputPath)
	if err != nil {
		t.Fatalf("readDocxEntries(%q) error = %v", outputPath, err)
	}
	for name, original := range inputEntries {
		switch name {
		case "word/document.xml", "word/_rels/document.xml.rels", "word/settings.xml", "word/styles.xml", "word/fontTable.xml", "word/numbering.xml", "[Content_Types].xml":
			continue
		}
		if got := outputEntries[name]; !bytes.Equal(got, original) {
			t.Errorf("copyTemplateHeaderFooterPackage(Hebtu) student part %q changed, want original bytes", name)
		}
	}
	if got, want := strings.Join(extractDocxTextNodes(string(outputEntries["word/document.xml"])), ""), strings.Join(extractDocxTextNodes(string(inputEntries["word/document.xml"])), ""); got != want {
		t.Error("copyTemplateHeaderFooterPackage(Hebtu) body text changed, want original text")
	}
	var copiedHeaders, copiedFooters, schoolHeaders int
	fieldPattern := regexp.MustCompile(`(?s)<w:fldChar\b[^>]*/>|<w:instrText\b[^>]*>.*?</w:instrText>|<w:fldSimple\b[^>]*>.*?</w:fldSimple>`)
	copiedSuffix := regexp.MustCompile(`_template\d+\.xml$`)
	for name, content := range outputEntries {
		if (!strings.HasPrefix(name, "word/header") && !strings.HasPrefix(name, "word/footer")) || !copiedSuffix.MatchString(name) {
			continue
		}
		if strings.HasPrefix(name, "word/header") {
			copiedHeaders++
		} else {
			copiedFooters++
		}
		visible := strings.Join(extractDocxTextNodes(string(content)), "")
		if strings.Contains(visible, "楷体小5") || strings.Contains(visible, "Times New Roman小5") {
			t.Errorf("copyTemplateHeaderFooterPackage(Hebtu) copied part %q retains format note, want absent", name)
		}
		if strings.Contains(visible, "河北师范大学本科生毕业论文（设计）") {
			schoolHeaders++
		}
		sourceName := copiedSuffix.ReplaceAllString(name, ".xml")
		if got, want := strings.Join(fieldPattern.FindAllString(string(content), -1), ""), strings.Join(fieldPattern.FindAllString(string(templateEntries[sourceName]), -1), ""); got != want {
			t.Errorf("copyTemplateHeaderFooterPackage(Hebtu) part %q fields = %q, want original %q", name, got, want)
		}
		var parsed any
		if err := xml.Unmarshal(content, &parsed); err != nil {
			t.Errorf("copyTemplateHeaderFooterPackage(Hebtu) part %q XML error = %v, want valid XML", name, err)
		}
	}
	if copiedHeaders == 0 || copiedFooters == 0 || schoolHeaders == 0 {
		t.Errorf("copyTemplateHeaderFooterPackage(Hebtu) header/footer/school parts = %d/%d/%d, want each present", copiedHeaders, copiedFooters, schoolHeaders)
	}
	for path, before := range map[string][]byte{templatePath: templateBytes, inputPath: inputBytes} {
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("os.ReadFile(%q) after formatting error = %v", path, err)
		}
		if !bytes.Equal(after, before) {
			t.Errorf("copyTemplateHeaderFooterPackage(Hebtu) source %q changed, want original bytes", path)
		}
	}
	t.Logf("Hebtu header/footer copy output: %s; copied headers=%d, footers=%d, school headers=%d", outputPath, copiedHeaders, copiedFooters, schoolHeaders)
}
