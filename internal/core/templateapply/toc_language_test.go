package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAnnotatedChineseTOCDoesNotChangeEnglishTitleOrCopyNoteIndent(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:pPr><w:ind w:firstLine="1325"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:sz w:val="44"/></w:rPr><w:t>目录</w:t></w:r><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>（注意只有一级标题和二级标题）</w:t></w:r></w:p><w:p><w:r><w:t>摘要</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	english := `<w:p w14:paraId="CC02"><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>Contents</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="CC01"><w:pPr><w:ind w:firstLine="0"/></w:pPr><w:r><w:t>目录</w:t></w:r></w:p>`+english)
	assignments := []roleclassify.Assignment{{NodeID: "p:CC01", Role: "toc_title", Text: "目录", Trusted: true}, {NodeID: "p:CC02", Role: "toc_title", Text: "Contents", Trusted: true}}
	plan := BuildRoleFormatPlan(profile, assignments)
	if len(plan[0].ReviewProperties) == 0 || plan[1].Apply || plan[1].RuleKey != "toc_title_en" {
		t.Fatalf("BuildRoleFormatPlan(Chinese annotated title)=%+v, want indent review and no English fallback", plan)
	}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(Chinese annotated title)=%d,%v, want only Chinese label repaired", n, err)
	}
	output := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(output, `w:val="44"`) || !strings.Contains(output, `w:firstLine="0"`) || strings.Contains(output, `w:firstLine="1325"`) || !strings.Contains(output, english) {
		t.Errorf("ApplyRoleFormatPlan(Chinese annotated title)=%s, want44 with original zero indent and unchanged English XML", output)
	}
}
