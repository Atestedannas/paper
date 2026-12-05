package eval

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// Public templates are opt-in local fixtures, never fetched during CI. The
// expected values below were inspected in the official sample's XML and
// wording, independently of the extractor. These are body-property probes,
// not a whole-thesis accuracy estimate or a replacement for the frozen corpus.
func TestOfficialTemplateBodyRepair(t *testing.T) {
	root := os.Getenv("PAPER_OFFICIAL_TEMPLATE_DIR")
	if root == "" {
		t.Skip("set PAPER_OFFICIAL_TEMPLATE_DIR to downloaded official templates")
	}
	for _, tc := range []struct{ file, line, mode string }{
		{"sicnu-self-study-2026", "360", "auto"},
		{"cqwu-electrical-2024", "440", "exact"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			template := filepath.Join(root, tc.file+".docx")
			original := readFile(t, template)
			profile, err := templateprofile.Extract(template)
			if err != nil {
				t.Fatal(err)
			}
			body, exists := profile.Styles["body"]
			if !exists || body.SampleCount == 0 {
				t.Fatalf("Extract(%s) has no body samples", tc.file)
			}
			input, output := filepath.Join(root, tc.file+"-probe-input.docx"), filepath.Join(root, tc.file+"-probe-output.docx")
			const text = "这是用于验证论文格式修复的受控测试正文，内容必须完整保留。测试数据不包含任何真实学生个人信息。"
			writeDOCX(t, input, []byte(`<w:p w14:paraId="A001"><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p w14:paraId="B001"><w:pPr><w:jc w:val="right"/><w:spacing w:line="500" w:lineRule="atLeast"/><w:ind w:firstLineChars="100"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>`+text+`</w:t></w:r></w:p>`), nil)
			var targets []roleclassify.Assignment
			for _, assignment := range classifyDOCX(t, input) {
				if assignment.NodeID == "p:B001" {
					if assignment.Role != "body" {
						t.Fatalf("classifyDOCX(%s) body role=%q, want body", tc.file, assignment.Role)
					}
					targets = append(targets, assignment)
				}
			}
			if len(targets) != 1 {
				t.Fatal("controlled body target missing")
			}
			copyFile(t, input, output)
			if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), output, profile, targets); err != nil {
				t.Fatal(err)
			}
			got := readParagraphs(t, output)["B001"]
			want := map[string]string{"r/rPr/rFonts/@eastAsia": "宋体", "r/rPr/sz/@val": "24", "pPr/jc/@val": "both", "pPr/spacing/@line": tc.line, "pPr/spacing/@lineRule": tc.mode, "pPr/ind/@firstLineChars": "200"}
			passed := 0
			for path, expected := range want {
				if values := got.Values[path]; len(values) == 1 && values[0] == expected {
					passed++
				} else {
					t.Errorf("saved %s %s=%v, want [%s]", tc.file, path, values, expected)
				}
			}
			if got.Text != text {
				t.Errorf("saved %s body text=%q, want unchanged text", tc.file, got.Text)
			}
			issues, err := templateapply.ValidateRoleFormatPlan(context.Background(), output, profile, targets)
			if err != nil || len(issues) > 0 {
				t.Errorf("ValidateRoleFormatPlan(%s)=%v, %v; want no executable property mismatch", tc.file, issues, err)
			}
			first := readFile(t, output)
			if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), output, profile, targets); err != nil {
				t.Fatal(err)
			}
			stable := bytes.Equal(first, readFile(t, output))
			if !stable || !bytes.Equal(original, readFile(t, template)) {
				t.Error("repeat repair changed output, or selected template was modified")
			}
			report := map[string]any{"scope": "official_template_controlled_body_probe", "template_sha256": fmt.Sprintf("%x", sha256.Sum256(original)), "body_samples": body.SampleCount, "passed_atoms": passed, "annotated_atoms": len(want), "expected": want, "observed": got.Values, "content_preserved": got.Text == text, "repeat_repair_stable": stable, "plan": templateapply.BuildRoleFormatPlan(profile, targets), "verification_issues": issues, "body_evidence": body, "production_accuracy_claim": false}
			encoded, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, tc.file+"-probe-report.json"), encoded, 0600); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: body samples=%d atoms=%d/%d content_preserved=%t stable=%t", tc.file, body.SampleCount, passed, len(want), got.Text == text, stable)
		})
	}
}
