package service

import (
	"os/exec"
	"strings"
	"testing"
)

func TestFitzTOCObserverScriptSelfTOCWhitelistSyntaxAndLogic(t *testing.T) {
	if _, err := exec.LookPath("python"); err != nil {
		if _, err3 := exec.LookPath("python3"); err3 != nil {
			t.Skip("no python available")
		}
	}
	pyBin := "python"
	if _, err := exec.LookPath("python"); err != nil {
		pyBin = "python3"
	}
	// 1. 编译检查整个 fitzTOCObserverScript 语法无误
	compileCmd := exec.Command(pyBin, "-c", "import sys; compile(sys.stdin.read(), 'fitzTOCObserverScript', 'exec')")
	compileCmd.Stdin = strings.NewReader(fitzTOCObserverScript)
	if out, err := compileCmd.CombinedOutput(); err != nil {
		t.Fatalf("fitzTOCObserverScript syntax error: %v\n%s", err, string(out))
	}
	// 2. 单元测试 is_footerless_self_toc_target：仅放行目录自指无页脚页，严格拒绝正文无页脚页
	probe := `
import re
ROMAN = re.compile(r"M{0,3}(?:CM|CD|D?C{0,3})(?:XC|XL|L?X{0,3})(?:IX|IV|V?I{0,3})\Z")
` + extractPythonFunc(fitzTOCObserverScript, "def is_footerless_self_toc_target") + `
class FakeRect:
    height = 842.0
class FakePage:
    def __init__(self, blocks):
        self.rect = FakeRect()
        self._blocks = blocks
    def get_text(self, mode):
        return self._blocks

toc_page = FakePage([(100, 100, 300, 120, "目  录"), (100, 200, 500, 220, "1 绪论 …… 1")])
full_contents_page = FakePage([(100, 100, 300, 120, "Contents"), (72, 725, 520, 742, "2.4 Summary .................. 28")])
footer_band_text_page = FakePage([(100, 100, 300, 120, "目  录"), (200, 785, 390, 800, "重庆人文科技学院")])
body_page = FakePage([(100, 100, 300, 120, "1 绪论"), (100, 200, 500, 220, "正文内容")])
with_footer = FakePage([(100, 100, 300, 120, "目  录"), (250, 760, 350, 780, "IV")])

assert is_footerless_self_toc_target(toc_page, {"title": "目录", "cached_page": "XI"}) is True
assert is_footerless_self_toc_target(toc_page, {"title": "Contents", "cached_page": "XII"}) is True
assert is_footerless_self_toc_target(full_contents_page, {"title": "Contents", "cached_page": "XII"}) is True
assert is_footerless_self_toc_target(footer_band_text_page, {"title": "目录", "cached_page": "XI"}) is False
assert is_footerless_self_toc_target(body_page, {"title": "1 绪论", "cached_page": "1"}) is False
assert is_footerless_self_toc_target(body_page, {"title": "目录", "cached_page": "XI"}) is False
assert is_footerless_self_toc_target(with_footer, {"title": "目录", "cached_page": "IV"}) is False
assert is_footerless_self_toc_target(toc_page, {"title": "目录", "cached_page": ""}) is False
print("SELF_TOC_CHECK_OK")
`
	cmd := exec.Command(pyBin, "-")
	cmd.Stdin = strings.NewReader(probe)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "SELF_TOC_CHECK_OK") {
		t.Fatalf("self-TOC whitelist logic test failed: %v\n%s", err, string(out))
	}
}

func extractPythonFunc(script, header string) string {
	start := strings.Index(script, header)
	if start < 0 {
		return ""
	}
	rest := script[start:]
	lines := strings.Split(rest, "\n")
	var out []string
	out = append(out, lines[0])
	for _, ln := range lines[1:] {
		if strings.TrimSpace(ln) != "" && !strings.HasPrefix(ln, " ") && !strings.HasPrefix(ln, "\t") {
			break
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}
