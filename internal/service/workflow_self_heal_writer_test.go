package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func TestWorkflowSelfHealSkipsNonWhitelistIssuesWithoutTouchingFile(t *testing.T) {
	tmp := t.TempDir()
	docPath := filepath.Join(tmp, "sample.docx")
	orig := []byte("untouched-bytes")
	if err := os.WriteFile(docPath, orig, 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	writer := newWorkflowSelfHealPatchWriter(&templateprofile.Profile{}, nil)
	summary, err := writer.ApplyForIssues(context.Background(), docPath, []verify.Issue{
		{Kind: "manual_caption_not_dynamic", Severity: "error", Target: "word/document.xml"},
		{Kind: "placeholder", Severity: "error", Target: "word/document.xml"},
	})
	if err != nil {
		t.Fatalf("ApplyForIssues() error = %v", err)
	}
	if len(summary) != 0 {
		t.Fatalf("expected empty summary for non-whitelist issues, got %v", summary)
	}
	after, err := os.ReadFile(docPath)
	if err != nil || string(after) != string(orig) {
		t.Fatalf("file must not be modified: got=%q err=%v", string(after), err)
	}
}

func TestWorkflowSelfHealStructureGuardDetectsDroppedTableAndImages(t *testing.T) {
	before := repaircontract.StructureSnapshot{
		Sections:      2,
		TableTopology: map[string]int{"2x2": 1},
		Drawings:      1,
		Pictures:      1,
	}
	if err := validateSelfHealStructure(before, repaircontract.StructureSnapshot{
		Sections:      2,
		TableTopology: map[string]int{},
		Drawings:      1,
		Pictures:      1,
	}, false); err == nil {
		t.Fatal("expected error when table count drops")
	}
	if err := validateSelfHealStructure(before, repaircontract.StructureSnapshot{
		Sections:      2,
		TableTopology: map[string]int{"2x2": 1},
		Drawings:      0,
		Pictures:      1,
	}, false); err == nil {
		t.Fatal("expected error when drawing count drops")
	}
	if err := validateSelfHealStructure(before, repaircontract.StructureSnapshot{
		Sections:      3,
		TableTopology: map[string]int{"2x2": 1},
		Drawings:      1,
		Pictures:      1,
	}, false); err == nil {
		t.Fatal("expected error when section count changes without sectionHF flag")
	}
	if err := validateSelfHealStructure(before, repaircontract.StructureSnapshot{
		Sections:      3,
		TableTopology: map[string]int{"2x2": 1},
		Drawings:      1,
		Pictures:      1,
	}, true); err != nil {
		t.Fatalf("expected section growth allowed when sectionHF flag is true, got %v", err)
	}
}

func TestWorkflowSelfHealEnablesEvenOddHeadersInLoopController(t *testing.T) {
	// 复制仓库已有真实最小 docx 或直接用 ooxmlpkg 构造带偶数页眉引用但缺少 evenAndOddHeaders 的合法 docx
	tmp := t.TempDir()
	docPath := filepath.Join(tmp, "even_hdr.docx")
	seedPath := filepath.Join("..", "..", "uploads", "user.docx")
	data, err := os.ReadFile(seedPath)
	if err != nil {
		t.Skipf("seed docx not available: %v", err)
	}
	if err := os.WriteFile(docPath, data, 0644); err != nil {
		t.Fatalf("copy seed: %v", err)
	}
	pkg, err := ooxmlpkg.Open(docPath)
	if err != nil {
		t.Fatalf("open docx: %v", err)
	}
	settingsBytes, ok := pkg.Get("word/settings.xml")
	if ok {
		stripped := strings.ReplaceAll(string(settingsBytes), `<w:evenAndOddHeaders/>`, "")
		stripped = strings.ReplaceAll(stripped, `<w:evenAndOddHeaders w:val="1"/>`, "")
		stripped = strings.ReplaceAll(stripped, `<w:evenAndOddHeaders w:val="true"/>`, "")
		if err := pkg.Set("word/settings.xml", []byte(stripped)); err != nil {
			t.Fatalf("set settings: %v", err)
		}
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing document.xml")
	}
	docStr := string(docBytes)
	if !strings.Contains(docStr, `w:type="even"`) {
		docStr = strings.Replace(docStr, `<w:sectPr>`, `<w:sectPr><w:headerReference w:type="even" r:id="rIdFakeEvenTest"/>`, 1)
		if err := pkg.Set("word/document.xml", []byte(docStr)); err != nil {
			t.Fatalf("set document.xml: %v", err)
		}
	}
	if err := pkg.Write(docPath); err != nil {
		t.Fatalf("write docx: %v", err)
	}

	// 验证自愈写入器启用并补回 evenAndOddHeaders（模板要求 odd_even 且文档含 even 引用）
	writer := newWorkflowSelfHealPatchWriter(&templateprofile.Profile{
		RulePack: templateprofile.RulePack{HeaderPolicy: "odd_even"},
	}, nil)
	summary, err := writer.ApplyForIssues(context.Background(), docPath, []verify.Issue{
		{Kind: "even_headers_not_enabled", Severity: "error", Target: "word/settings.xml"},
	})
	if err != nil {
		t.Fatalf("ApplyForIssues() error = %v", err)
	}
	if len(summary) == 0 || !strings.HasPrefix(summary[0], "physical_layer:") {
		t.Fatalf("expected physical_layer self-heal summary, got %v", summary)
	}
	pkgAfter, err := ooxmlpkg.Open(docPath)
	if err != nil {
		t.Fatalf("reopen docx: %v", err)
	}
	afterSettings, _ := pkgAfter.Get("word/settings.xml")
	if !strings.Contains(string(afterSettings), "evenAndOddHeaders") {
		t.Fatalf("expected evenAndOddHeaders enabled in settings.xml, got: %s", string(afterSettings))
	}

	// 验证 isWorkflowSelfHealEnabled 开关逻辑
	t.Setenv("WORKFLOW_SELF_HEAL_ENABLED", "false")
	if isWorkflowSelfHealEnabled() {
		t.Fatal("expected self-heal disabled when WORKFLOW_SELF_HEAL_ENABLED=false")
	}
	t.Setenv("WORKFLOW_SELF_HEAL_ENABLED", "")
	if !isWorkflowSelfHealEnabled() {
		t.Fatal("expected self-heal enabled by default")
	}
	_ = workflow.StatusVerifiedPass
}
