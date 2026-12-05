package templateapply

import (
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRealHumanitiesBodyDoesNotBecomeBold(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	template := filepath.Join(root, "uploads", "templates", "3a9f23d3-b8b6-4ec8-afd8-de169387fcf0", "template.docx")
	input := filepath.Join(root, "uploads", "workflow_inputs", "def9d731-7f18-4dcb-9493-55dc72225748", "952dc7f2-37e0-435d-bfa9-6c4490d066d0_user.docx")
	for _, path := range []string{template, input} {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skipf("local regression fixture unavailable: %s", path)
		}
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	ast, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
	texts := map[string]bool{}
	reviewTexts := map[string]bool{}
	bodyTotal := 0
	for _, a := range assignments {
		if a.Role == "body" {
			bodyTotal++
			if a.ReviewReason != "" {
				reviewTexts[a.Text] = true
			}
		}
	}
	for _, item := range BuildRoleFormatPlan(profile, assignments) {
		if item.Apply && item.RuleKey == "body" {
			for _, a := range assignments {
				if a.NodeID == item.NodeID {
					texts[a.Text] = true
				}
			}
		}
	}
	if len(texts) < 20 {
		t.Fatalf("body plan contains %d paragraphs, want >=20", len(texts))
	}
	output := os.Getenv("PAPER_BOLD_OUTPUT")
	if output == "" {
		output = filepath.Join(t.TempDir(), "corrected.docx")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, data, 0600); err != nil {
		t.Fatal(err)
	}
	originalParagraphs := map[string]string{}
	for _, raw := range templateProfileDocElementPattern.FindAllString(readCQRWSTDocumentXML(t, output), -1) {
		if text := paragraphPlainText(raw); reviewTexts[text] {
			originalParagraphs[text] = raw
		}
	}
	before, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), output, profile, assignments); err != nil {
		t.Fatal(err)
	}
	pkg, err := ooxmlpkg.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("output document.xml missing")
	}
	checked := 0
	// Inspect written XML independently of templateprofile's effective resolver.
	for _, raw := range templateProfileDocElementPattern.FindAllString(string(doc), -1) {
		if original, exists := originalParagraphs[paragraphPlainText(raw)]; exists && raw != original {
			t.Fatalf("review paragraph changed: %.80s", paragraphPlainText(raw))
		}
		if !texts[paragraphPlainText(raw)] {
			continue
		}
		var paragraph struct {
			Runs []struct {
				Text       string `xml:"t"`
				Properties struct {
					Bold *struct {
						Val string `xml:"val,attr"`
					} `xml:"b"`
				} `xml:"rPr"`
			} `xml:"r"`
		}
		if err := xml.Unmarshal([]byte(raw), &paragraph); err != nil {
			t.Fatal(err)
		}
		for _, run := range paragraph.Runs {
			if strings.TrimSpace(run.Text) == "" {
				continue
			}
			if run.Properties.Bold == nil || (run.Properties.Bold.Val != "0" && run.Properties.Bold.Val != "false") {
				t.Fatalf("body run lacks explicit ordinary bold off: %.80s", run.Text)
			}
		}
		checked++
	}
	if checked < 20 {
		t.Fatalf("verified %d body paragraphs, want >=20", checked)
	}
	after, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) > 0 {
		t.Fatalf("structure changed: %v", issues)
	}
	t.Logf("body total=%d independently verified=%d review preserved=%d; output=%s", bodyTotal, checked, len(originalParagraphs), output)
}
