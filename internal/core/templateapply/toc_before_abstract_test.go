package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCBeforeAbstractUsesSavedSampleInsteadOfStyleFallback(t *testing.T) {
	template := writeCQRWSTDocxWithEntries(t,
		`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>目录</w:t></w:r><w:r><w:rPr><w:sz w:val="20"/></w:rPr><w:t>（注意只保留一级标题）</w:t></w:r></w:p>`+
			`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TOC </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>`+
			`<w:p><w:pPr><w:pStyle w:val="TOC1"/><w:spacing w:line="480" w:lineRule="exact"/></w:pPr><w:r><w:t>1 研究方法</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>3</w:t></w:r></w:p>`+
			`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p><w:p><w:r><w:t>摘要</w:t></w:r></w:p>`,
		map[string]string{"word/styles.xml": `<w:styles><w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="TOC 1"/><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr></w:style></w:styles>`})
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="BC01"><w:r><w:t>目录</w:t></w:r></w:p><w:p w14:paraId="BC02"><w:hyperlink w:anchor="chapter1"><w:r><w:t>1 研究方法</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>3</w:t></w:r></w:hyperlink></w:p>`)
	before := readCQRWSTDocumentXML(t, path)
	assignments := []roleclassify.Assignment{{NodeID: "p:BC01", Role: "toc_title", Trusted: true, Confidence: 1}, {NodeID: "p:BC02", Role: "toc_entry", LogicalLevel: 1, Trusted: true, Confidence: 1}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 2 {
		t.Fatalf("ApplyRoleFormatPlan(TOC before abstract)=%d,%v, want 2/nil", n, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	paras := templateProfileDocElementPattern.FindAllString(after, -1)
	if len(paras) != 2 || !strings.Contains(paras[0], `w:val="32"`) || !strings.Contains(paras[1], `w:line="480"`) || !strings.Contains(paras[1], `w:lineRule="exact"`) {
		t.Errorf("ApplyRoleFormatPlan(TOC before abstract)=%s, want title32 and sampled entry480/exact", after)
	}
	if paragraphPlainText(before) != paragraphPlainText(after) || !strings.Contains(after, `w:anchor="chapter1"`) {
		t.Errorf("ApplyRoleFormatPlan(TOC before abstract) changed text or link: %s", after)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(saved TOC)=%d,%v, want 0/nil", n, err)
	}
}
