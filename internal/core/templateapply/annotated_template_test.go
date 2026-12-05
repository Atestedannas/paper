package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAnnotatedTemplateRepairsAbstractAndBodyWithDifferentRules(t *testing.T) {
	p := func(text, line string) string {
		return `<w:p><w:pPr><w:spacing w:line="` + line + `" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	template := writeCQRWSTDocx(t, p("中文摘要（是对论文中心思想的概括）", "240")+p("这是模板中真实的中文摘要正文样例，包含研究背景、方法和结论。", "400")+p("Abstract", "240")+p("This is the English abstract sample describing the research methods and conclusions.", "360")+p("引言（主要包括四个部分）", "240")+p("这是模板中真实的正文样例，说明研究设计与分析过程，不应作为英文摘要样例。", "440"))
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="AA01"><w:r><w:t>学生摘要内容。</w:t></w:r></w:p><w:p w14:paraId="AA02"><w:r><w:t>学生正文内容。</w:t></w:r></w:p>`)
	assignments := []roleclassify.Assignment{{NodeID: "p:AA01", Role: "abstract_body", Trusted: true, Confidence: 1}, {NodeID: "p:AA02", Role: "body", Trusted: true, Confidence: 1}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 2 {
		t.Fatalf("ApplyRoleFormatPlan(annotated template)=%d,%v, plan=%+v, want 2/nil", n, err, BuildRoleFormatPlan(profile, assignments))
	}
	xml := readCQRWSTDocumentXML(t, path)
	paragraphs := templateProfileDocElementPattern.FindAllString(xml, -1)
	if len(paragraphs) != 2 || !strings.Contains(paragraphs[0], `w:line="400"`) || !strings.Contains(paragraphs[1], `w:line="440"`) {
		t.Errorf("ApplyRoleFormatPlan(annotated template)=%s, want independent abstract400/body440", xml)
	}
	if paragraphPlainText(xml) != "学生摘要内容。学生正文内容。" {
		t.Errorf("ApplyRoleFormatPlan(annotated template) text=%q, want original text", paragraphPlainText(xml))
	}
}
