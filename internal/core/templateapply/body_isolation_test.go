package templateapply

import (
	"context"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestBodyOnlyPlanPreservesSharedHeadingStyleAndRunningParts(t *testing.T) {
	parts := map[string]string{
		"word/styles.xml":  `<w:styles><w:style w:type="paragraph" w:styleId="Heading1"><w:pPr><w:numPr><w:numId w:val="7"/></w:numPr></w:pPr></w:style></w:styles>`,
		"word/header1.xml": `<w:hdr><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>页眉</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml": `<w:ftr><w:p><w:fldSimple w:instr=" PAGE "><w:r><w:t>1</w:t></w:r></w:fldSimple></w:p></w:ftr>`,
	}
	file := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABCD"><w:r><w:rPr><w:b/></w:rPr><w:t>需要取消整段加粗的正文。</w:t></w:r></w:p>`, parts)
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {BoldSet: true}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "body", Trusted: true}}
	if n, err := ApplyRoleFormatPlan(context.Background(), file, profile, assignments); err != nil || n == 0 {
		t.Fatalf("body repair changes=%d error=%v, want actual repair", n, err)
	}
	for name, want := range parts {
		if got := readCQRWSTEntry(t, file, name); got != want {
			t.Errorf("body-only repair changed shared part %s: got %s, want %s", name, got, want)
		}
	}
}
