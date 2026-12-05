package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestChineseGuideCompilesRepairsAndVerifiesSeparateRoles(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>排版说明</w:t></w:r></w:p><w:p><w:r><w:t>正文采用小四号宋体，行距固定值20磅，首行缩进两个字符，不加粗；图题采用五号宋体，居中。</w:t></w:r></w:p><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	body := `<w:p w14:paraId="AA01"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="22"/><w:b/></w:rPr><w:t>正文内容保留</w:t></w:r></w:p>`
	caption := `<w:p w14:paraId="AA02"><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>图1 测试图</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body+caption)
	roles := []roleclassify.Assignment{{NodeID: "p:AA01", Role: "body", Trusted: true, Confidence: 1}, {NodeID: "p:AA02", Role: "figure_caption", Trusted: true, Confidence: 1}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || n != 2 {
		t.Fatalf("ApplyRoleFormatPlan(Chinese guide)=%d,%v, want 2/nil", n, err)
	}
	saved := readCQRWSTDocumentXML(t, path)
	paragraphs := templateProfileDocElementPattern.FindAllString(saved, -1)
	if len(paragraphs) != 2 {
		t.Fatalf("saved paragraph count=%d, want 2", len(paragraphs))
	}
	if !strings.Contains(paragraphs[0], `w:val="left"`) || strings.Contains(paragraphs[0], `w:val="center"`) || !strings.Contains(paragraphs[0], `w:line="400"`) || !strings.Contains(paragraphs[1], `w:val="center"`) || !strings.Contains(paragraphs[1], `w:val="21"`) {
		t.Errorf("saved XML=%s, want body left/400 and independent caption center/21", saved)
	}
	if paragraphPlainText(saved) != "正文内容保留图1 测试图" {
		t.Errorf("saved text=%q, want unchanged content", paragraphPlainText(saved))
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(Chinese guide)=%v,%v, want no issues", issues, err)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(Chinese guide)=%d,%v, want 0/nil", n, err)
	}
}
