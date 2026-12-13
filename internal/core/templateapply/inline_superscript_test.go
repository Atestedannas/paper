package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
)

func TestApplyInlineCircledNoteSuperscriptsInDocumentXML(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">
  <w:body>
    <w:p w14:paraId="1001"><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>时值山东书局邮介张公①重刻之②。</w:t></w:r></w:p>
    <w:p w14:paraId="1002"><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>③</w:t></w:r></w:p>
    <w:p w14:paraId="1003"><w:r><w:t>① 王氏所言“张公”即晚清大臣张曜。</w:t></w:r></w:p>
    <w:p w14:paraId="1004"><w:r><w:t>[1] 参考文献内带①说明</w:t></w:r></w:p>
  </w:body>
</w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:1001", Role: "body", Trusted: true, Index: 0},
		{NodeID: "p:1002", Role: "body", Trusted: true, Index: 1},
		{NodeID: "p:1003", Role: "body", Trusted: true, Index: 2},
		{NodeID: "p:1004", Role: "references", Trusted: true, Index: 3},
	}

	updated, changed := ApplyInlineCircledNoteSuperscriptsInDocumentXML(doc, assignments)
	if changed != 1 {
		t.Fatalf("expected 1 paragraph changed, got %d", changed)
	}
	if !strings.Contains(updated, `<w:vertAlign w:val="superscript"/>`) || !strings.Contains(updated, `<w:t>①</w:t>`) || !strings.Contains(updated, `<w:t>②</w:t>`) {
		t.Fatalf("expected circled markers ① and ② split with superscript, got: %s", updated)
	}
	if !strings.Contains(updated, `<w:t>时值山东书局邮介张公</w:t>`) || !strings.Contains(updated, `<w:t>重刻之</w:t>`) {
		t.Fatalf("expected surrounding body runs preserved: %s", updated)
	}
	// 行首独立注释条目 ① 与 references 段落均不得被改成上标
	if strings.Contains(updated, `<w:p w14:paraId="1003"><w:r><w:rPr><w:vertAlign`) {
		t.Fatalf("annotation item at start of line should not be superscripted: %s", updated)
	}
	if strings.Contains(updated, `<w:p w14:paraId="1004"><w:r><w:rPr><w:vertAlign`) {
		t.Fatalf("references paragraph should not be modified: %s", updated)
	}
}
