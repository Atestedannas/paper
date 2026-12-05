package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestHeadingGuideContinuesPastOutlineAndSavesZeroIndent(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>二级标题：小三号黑体，大纲级别2级，首行无缩进，段前1行，段后1行，1.5倍行距。</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	target := `<w:p w14:paraId="DA01"><w:pPr><w:ind w:firstLine="480" w:firstLineChars="200" w:hanging="120" w:hangingChars="50"/><w:spacing w:line="240" w:lineRule="auto" w:before="120" w:after="120"/></w:pPr><w:r><w:t>2.1 研究方法</w:t></w:r></w:p>`
	neighbor := `<w:p w14:paraId="DA02"><w:r><w:rPr><w:i/></w:rPr><w:t>正文变量 x 与公式内容保持原样。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, target+neighbor)
	assignments := []roleclassify.Assignment{{NodeID: "p:DA01", Role: "heading_2", Trusted: true, Confidence: 1}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(heading guide) = %d,%v, want 1/nil", n, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{`w:firstLineChars="0"`, `w:firstLine="0"`, `w:beforeLines="100"`, `w:afterLines="100"`, `w:line="360"`} {
		if !strings.Contains(after, want) {
			t.Errorf("ApplyRoleFormatPlan(heading guide) XML=%s, want %s", after, want)
		}
	}
	for _, forbidden := range []string{`w:firstLine="480"`, `w:hanging=`, `w:hangingChars=`} {
		if strings.Contains(after, forbidden) {
			t.Errorf("ApplyRoleFormatPlan(heading guide) XML=%s, want no obsolete %s", after, forbidden)
		}
	}
	if !strings.Contains(after, neighbor) || paragraphPlainText(target+neighbor) != paragraphPlainText(after) {
		t.Errorf("ApplyRoleFormatPlan(heading guide) changed neighboring XML or text: %s", after)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(saved heading) = %d,%v, want 0/nil", n, err)
	}
}
