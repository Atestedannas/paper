package fileprocessor

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRealUSTCHeaderRegionMapping(t *testing.T) {
	templatePath, inputPath, outputPath := os.Getenv("PAPER_HEADER_REGION_TEMPLATE"), os.Getenv("PAPER_HEADER_REGION_INPUT"), os.Getenv("PAPER_HEADER_REGION_OUTPUT")
	if templatePath == "" || inputPath == "" || outputPath == "" {
		t.Skip("set PAPER_HEADER_REGION_TEMPLATE/INPUT/OUTPUT to archived local documents")
	}
	if _, err := os.Stat(outputPath); !os.IsNotExist(err) {
		t.Fatalf("output %q exists or cannot be checked: %v", outputPath, err)
	}
	input, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outputPath, input, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := readDocxEntries(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	known, err := runningHeaderSamples(before)
	if err != nil {
		t.Fatal(err)
	}
	argumentExamples := map[string][]string{}
	for _, section := range describeStrictSections(string(before["word/document.xml"])) {
		if section.BodyStart && known[section.OpeningTitle] != "" {
			argument := known[section.OpeningTitle]
			argumentExamples[argument] = append(argumentExamples[argument], section.OpeningTitle)
		}
	}
	t.Logf("observed source body heading arguments: %v", argumentExamples)
	t.Logf("raw source samples (diagnostic): %v", known)
	for i, section := range describeStrictSections(string(before["word/document.xml"])) {
		if section.BodyStart || i < 12 {
			t.Logf("body title (diagnostic): index:%d role:%s start:%v %q", i, section.Role, section.BodyStart, section.OpeningTitle)
		}
	}
	if err := copyAndMaterializeTemplateHeaderFooter(templatePath, outputPath, nil); err != nil {
		t.Fatal(err)
	}
	after, err := readDocxEntries(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := stripHeaderFooterReferenceTags(string(after["word/document.xml"])); got != stripHeaderFooterReferenceTags(string(before["word/document.xml"])) {
		t.Error("copyAndMaterializeTemplateHeaderFooter(real source) changed document XML beyond section references")
	}
	sections := describeStrictSections(string(after["word/document.xml"]))
	bodyStarted, checked := false, 0
	for _, section := range sections {
		bodyStarted = bodyStarted || section.BodyStart
		if !bodyStarted || section.Role != strictSectionBody && section.Role != strictSectionUnknown {
			continue
		}
		for _, ref := range section.Refs {
			if headerFooterReferenceKind(ref) != "header" {
				continue
			}
			for _, part := range resolveDocumentHeaderFooterPartNames(after, []string{ref}) {
				header := string(after[part])
				text := strings.Join(extractDocxTextNodes(header), "")
				if classifyTemplateHeaderRole(text) != strictSectionBody || !strings.Contains(header, "STYLEREF 1 ") {
					t.Errorf("body header %s = text:%q field:%v, want template chapter STYLEREF 1 without front-matter title", part, text, strings.Contains(header, "STYLEREF 1 "))
				}
				checked++
			}
		}
	}
	if checked == 0 {
		t.Error("real output had no proven body header references to verify")
	}
	for name, content := range before {
		if name == "word/document.xml" || name == "word/styles.xml" || name == "word/settings.xml" || name == "word/fontTable.xml" || name == "word/_rels/document.xml.rels" || name == "[Content_Types].xml" {
			continue
		}
		if !bytes.Equal(content, after[name]) {
			t.Errorf("copyAndMaterializeTemplateHeaderFooter(real source) changed existing part %s", name)
		}
	}
	for _, source := range []struct {
		path string
		data []byte
	}{{inputPath, input}, {templatePath, template}} {
		current, err := os.ReadFile(source.path)
		if err != nil || !bytes.Equal(source.data, current) {
			t.Errorf("copyAndMaterializeTemplateHeaderFooter(real source) changed original %s: %v", source.path, err)
		}
	}
	output, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"scope": "archived template/header-copy regression, not native visual acceptance", "input_sha256": fmt.Sprintf("%x", sha256.Sum256(input)), "template_sha256": fmt.Sprintf("%x", sha256.Sum256(template)), "output_sha256": fmt.Sprintf("%x", sha256.Sum256(output)), "body_header_slots_checked": checked, "production_accuracy_claim": false}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(outputPath), "header-copy-proof.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("real header copy: %d body header slots checked; DOCX/PDF full service validation remains separate", checked)
}
