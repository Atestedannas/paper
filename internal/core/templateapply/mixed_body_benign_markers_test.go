package templateapply

import (
	"context"
	"strings"
	"testing"
)

func TestMixedBodyAllowsBenignLastRenderedPageBreakAndTempBookmarks(t *testing.T) {
	tests := []struct {
		name      string
		paraXML   string
		keepTags  []string
		wantPlain string
	}{
		{
			name:      "lastRenderedPageBreak preserved",
			paraXML:   `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:lastRenderedPageBreak/><w:t>跨页正文 </w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Calibri"/></w:rPr><w:t>API</w:t></w:r></w:p>`,
			keepTags:  []string{`<w:lastRenderedPageBreak/>`, `<w:b/>`},
			wantPlain: "跨页正文 API",
		},
		{
			name:      "GoBack temporary bookmark preserved",
			paraXML:   `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:bookmarkStart w:id="0" w:name="_GoBack"/><w:r><w:rPr><w:i/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>带光标书签正文</w:t></w:r><w:bookmarkEnd w:id="0"/></w:p>`,
			keepTags:  []string{`<w:bookmarkStart w:id="0" w:name="_GoBack"/>`, `<w:bookmarkEnd w:id="0"/>`, `<w:i/>`},
			wantPlain: "带光标书签正文",
		},
		{
			name:      "Hlk temporary bookmark preserved",
			paraXML:   `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:bookmarkStart w:id="12" w:name="_Hlk17654321"/><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>粘贴高亮书签正文</w:t></w:r><w:bookmarkEnd w:id="12"/></w:p>`,
			keepTags:  []string{`<w:bookmarkStart w:id="12" w:name="_Hlk17654321"/>`, `<w:bookmarkEnd w:id="12"/>`},
			wantPlain: "粘贴高亮书签正文",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			profile := mixedBodyTestProfile()
			roles := mixedBodyTestRoles()
			path := writeCQRWSTDocx(t, tc.paraXML)

			if changed, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || changed != 1 {
				t.Fatalf("ApplyRoleFormatPlan() = %d, %v, want 1/nil", changed, err)
			}
			got := readCQRWSTDocumentXML(t, path)
			for _, want := range append(tc.keepTags, `w:eastAsia="宋体"`, `w:sz w:val="24"`, `w:line="360"`) {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in %s", want, got)
				}
			}
			if plain := paragraphPlainText(got); plain != tc.wantPlain {
				t.Errorf("plain text = %q, want %q", plain, tc.wantPlain)
			}
			if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
				t.Errorf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
			}
			if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || pending != 0 {
				t.Errorf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
			}
		})
	}
}

func TestMixedBodyStillProtectsNamedReferenceBookmarks(t *testing.T) {
	raw := `<w:p w14:paraId="ABC123"><w:bookmarkStart w:id="5" w:name="Ref1"/><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>具名引用书签正文</w:t></w:r><w:bookmarkEnd w:id="5"/></w:p>`
	path := writeCQRWSTDocx(t, raw)
	before := readCQRWSTDocumentXML(t, path)
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changed != 0 {
		t.Fatalf("ApplyRoleFormatPlan(named bookmark) = %d, %v, want 0/nil", changed, err)
	}
	if after := readCQRWSTDocumentXML(t, path); after != before {
		t.Fatalf("named bookmark paragraph was modified:\n%s", after)
	}
}
