package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCleanDirtyFormattingSanitizesPastedArtifactsAndPreservesSemantics(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FirstLineChars: "200"},
		},
	}

	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body>` +
		// 1. 应净化：段首全角空格 + 段落边框 + 浅灰底纹 + 高亮 + 网页深灰 + 异常缩放 + vanish + 保留红色强调
		`<w:p w14:paraId="D1"><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="4"/></w:pBdr><w:shd w:val="clear" w:fill="F5F5F5"/></w:pPr>` +
		`<w:r><w:rPr><w:highlight w:val="yellow"/><w:shd w:val="clear" w:fill="FAFAFA"/><w:color w:val="333333"/><w:w w:val="85"/><w:vanish/></w:rPr><w:t>　　粘贴正文</w:t></w:r>` +
		`<w:r><w:rPr><w:color w:val="FF0000"/><w:shd w:val="clear" w:fill="D9EAD3"/><w:w w:val="100"/></w:rPr><w:t>重点</w:t></w:r>` +
		`<w:hyperlink r:id="rId1"><w:r><w:rPr><w:color w:val="333333"/><w:highlight w:val="yellow"/></w:rPr><w:t>https://example.edu</w:t></w:r></w:hyperlink>` +
		`</w:p>` +
		// 2. 保护：代码段（Consolas）
		`<w:p w14:paraId="D2"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/><w:color w:val="333333"/><w:shd w:val="clear" w:fill="F5F5F5"/></w:rPr><w:t>func main() {}</w:t></w:r></w:p>` +
		// 3. 保护：含公式段落
		`<w:p w14:paraId="D3"><w:r><w:rPr><w:color w:val="333333"/></w:rPr><w:t>x=</w:t></w:r><m:oMath><m:r><m:t>1</m:t></m:r></m:oMath></w:p>` +
		// 4. 保护：含域代码段落
		`<w:p w14:paraId="D4"><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:rPr><w:vanish/><w:color w:val="333333"/></w:rPr><w:t>REF x</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		// 5. 标题角色：仅净化 run 脏属性，保留标题段落边框
		`<w:p w14:paraId="D5"><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="6"/></w:pBdr></w:pPr><w:r><w:rPr><w:highlight w:val="cyan"/><w:color w:val="222222"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:D1", Role: "body", Index: 0, Trusted: true},
		{NodeID: "p:D2", Role: "body", Index: 1, Trusted: true},
		{NodeID: "p:D3", Role: "body", Index: 2, Trusted: true},
		{NodeID: "p:D4", Role: "body", Index: 3, Trusted: true},
		{NodeID: "p:D5", Role: "heading_1", Index: 4, Trusted: true},
	}

	got, changed := CleanDirtyFormattingInDocumentXML(docXML, profile, assignments)
	if changed != 2 {
		t.Fatalf("changed = %d, want 2 (D1 + D5); got=%s", changed, got)
	}

	// 验证 D1 净化与保留边界
	d1Start := strings.Index(got, `w14:paraId="D1"`)
	d2Start := strings.Index(got, `w14:paraId="D2"`)
	d1 := got[d1Start:d2Start]
	for _, removed := range []string{`<w:pBdr>`, `w:fill="F5F5F5"`, `<w:highlight w:val="yellow"/>`, `w:fill="FAFAFA"`, `<w:w w:val="85"/>`, `<w:vanish/>`, `　　`} {
		if removed == `<w:highlight w:val="yellow"/>` {
			// 超链接内部必须原样保留
			if count := strings.Count(d1, removed); count != 1 {
				t.Errorf("D1 highlight count = %d, want 1 (inside hyperlink only): %s", count, d1)
			}
			continue
		}
		if strings.Contains(d1, removed) {
			t.Errorf("D1 still contains dirty artifact %q: %s", removed, d1)
		}
	}
	for _, kept := range []string{`<w:color w:val="000000"/>`, `<w:color w:val="FF0000"/>`, `w:fill="D9EAD3"`, `<w:w w:val="100"/>`, `<w:hyperlink r:id="rId1"><w:r><w:rPr><w:color w:val="333333"/><w:highlight w:val="yellow"/></w:rPr>`} {
		if !strings.Contains(d1, kept) {
			t.Errorf("D1 lost expected content %q: %s", kept, d1)
		}
	}

	// 验证 D2/D3/D4 原样保护
	d5Start := strings.Index(got, `w14:paraId="D5"`)
	middle := got[d2Start:d5Start]
	for _, kept := range []string{`w:fill="F5F5F5"`, `<m:oMath>`, `<w:vanish/>`} {
		if !strings.Contains(middle, kept) {
			t.Errorf("protected paragraphs D2-D4 lost %q: %s", kept, middle)
		}
	}

	// 验证 D5 保留标题边框，去掉高亮并规范黑字
	d5 := got[d5Start:]
	if !strings.Contains(d5, `<w:pBdr>`) || strings.Contains(d5, `<w:highlight`) || !strings.Contains(d5, `<w:color w:val="000000"/>`) {
		t.Errorf("D5 heading sanitization mismatch: %s", d5)
	}
}

func TestCleanDirtyFormattingInvisibleCharsAndTrailingBreaksAndLedger(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{"body": {FirstLineChars: "200"}},
	}
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		// 1. 零宽字符 + 中文相邻 NBSP + 英文间 NBSP + 尾部悬空软回车 + 保护超链接内部
		`<w:p w14:paraId="I1"><w:r><w:t>人工` + "\u200B\uFEFF\u00A0" + `智能与Deep` + "\u00A0" + `Learning技术。</w:t></w:r>` +
		`<w:hyperlink r:id="rId1"><w:r><w:t>a` + "\u200B" + `b</w:t></w:r></w:hyperlink>` +
		`<w:r><w:br w:type="textWrapping"/></w:r></w:p>` +
		// 2. 分页符必须原样保留
		`<w:p w14:paraId="I2"><w:r><w:t>段落末尾保留分页符。</w:t></w:r><w:r><w:br w:type="page"/></w:r></w:p>` +
		// 3. 代码段必须原样保留
		`<w:p w14:paraId="I3"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>x = 1` + "\u00A0" + `// keep</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:I1", Role: "body", Index: 0, Trusted: true},
		{NodeID: "p:I2", Role: "body", Index: 1, Trusted: true},
		{NodeID: "p:I3", Role: "body", Index: 2, Trusted: true},
	}

	got, changed, rewrites := CleanDirtyFormattingInDocumentXMLWithRewrites(docXML, profile, assignments)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only I1); got=%s", changed, got)
	}
	if len(rewrites) != 1 || rewrites[0].Reason != "dirty_invisible_chars_cleanup" {
		t.Fatalf("rewrites = %+v, want 1 dirty_invisible_chars_cleanup entry", rewrites)
	}
	if !strings.Contains(got, `<w:t>人工智能与Deep Learning技术。</w:t>`) {
		t.Errorf("I1 invisible chars/NBSP were not cleaned properly: %s", got)
	}
	if !strings.Contains(got, `<w:hyperlink r:id="rId1"><w:r><w:t>a`+"\u200B"+`b</w:t></w:r></w:hyperlink>`) {
		t.Errorf("hyperlink internal content should remain untouched: %s", got)
	}
	if strings.Contains(got, `w:type="textWrapping"`) {
		t.Errorf("trailing dangling soft break should be removed: %s", got)
	}
	if !strings.Contains(got, `<w:br w:type="page"/>`) {
		t.Errorf("page break must be preserved: %s", got)
	}
	if !strings.Contains(got, "x = 1\u00A0// keep") {
		t.Errorf("code paragraph must be preserved: %s", got)
	}

	// 幂等校验
	if _, again, _ := CleanDirtyFormattingInDocumentXMLWithRewrites(got, profile, assignments); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}

	// 内容保全账本联动校验
	beforeSnap := paperast.Snapshot{Nodes: []paperast.Node{{Text: rewrites[0].Before}}}
	afterSnap := paperast.Snapshot{Nodes: []paperast.Node{{Text: rewrites[0].After}}}
	auth := []repaircontract.AuthorizedTextRewrite{{
		Before: rewrites[0].Before,
		After:  rewrites[0].After,
		Reason: rewrites[0].Reason,
	}}
	if issues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeSnap, afterSnap, auth); len(issues) != 0 {
		t.Fatalf("ValidateVisibleContentPreservedWithAuthorizedRewrites() = %+v, want clean", issues)
	}
}

func TestCleanDirtyFormattingStripsRunSpacingAndNeutralizesReferenceHyperlinks(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{"body": {FirstLineChars: "200"}},
	}
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
		// 正文：run 级异常字距 -5 / -10 清除，保留 pPr 段落行距与 spacing=0
		`<w:p w14:paraId="S1"><w:pPr><w:spacing w:line="360" w:lineRule="auto"/></w:pPr>` +
		`<w:r><w:rPr><w:spacing w:val="-5"/><w:strike/><w:position w:val="4"/><w:color w:val="010205"/></w:rPr><w:t>紧密文字</w:t></w:r>` +
		`<w:r><w:rPr><w:spacing w:val="0"/><w:vertAlign w:val="superscript"/><w:position w:val="2"/></w:rPr><w:t>2</w:t></w:r></w:p>` +
		// 参考文献：外部超链接剥离 rStyle，写纯黑无下划线，清字距挤压，且保留 hyperlink r:id 跳转结构
		`<w:p w14:paraId="R1"><w:r><w:rPr><w:color w:val="0563C1"/><w:spacing w:val="-10"/></w:rPr><w:t>[1] 参考来源. </w:t></w:r>` +
		`<w:hyperlink r:id="rIdExt1"><w:r><w:rPr><w:rStyle w:val="Hyperlink"/><w:spacing w:val="-4"/><w:color w:val="0563C1"/><w:u w:val="single"/></w:rPr><w:t>https://example.edu/paper</w:t></w:r></w:hyperlink></w:p>` +
		`</w:body></w:document>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:S1", Role: "body", Index: 0, Trusted: true},
		{NodeID: "p:R1", Role: "references", Index: 1, Trusted: true},
	}

	got, changed := CleanDirtyFormattingInDocumentXML(docXML, profile, assignments)
	if changed != 2 {
		t.Fatalf("changed = %d, want 2; got=%s", changed, got)
	}
	for _, removed := range []string{`w:val="-5"`, `w:val="-10"`, `w:val="-4"`, `<w:strike/>`, `w:position w:val="4"`, `w:rStyle w:val="Hyperlink"`, `w:val="0563C1"`, `w:val="010205"`, `w:u w:val="single"`} {
		if strings.Contains(got, removed) {
			t.Errorf("expected dirty artifact %q removed: %s", removed, got)
		}
	}
	for _, kept := range []string{`<w:spacing w:line="360" w:lineRule="auto"/>`, `<w:spacing w:val="0"/>`, `<w:vertAlign w:val="superscript"/>`, `<w:position w:val="2"/>`, `<w:hyperlink r:id="rIdExt1">`, `<w:color w:val="000000"/>`, `<w:u w:val="none"/>`} {
		if !strings.Contains(got, kept) {
			t.Errorf("expected preserved/normalized markup %q missing: %s", kept, got)
		}
	}
	if _, again := CleanDirtyFormattingInDocumentXML(got, profile, assignments); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestHideVisibleCommentReferenceRunsPreservesNodeAndText(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="REF1"><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:b/><w:sz w:val="32"/></w:rPr><w:t>参考文献</w:t></w:r>` +
		`<w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:b/><w:vanish w:val="false"/><w:sz w:val="32"/></w:rPr><w:commentReference w:id="4"/></w:r></w:p>` +
		`</w:body></w:document>`
	assigns := []roleclassify.Assignment{{NodeID: "p:REF1", Role: "references_title", Index: 0, Trusted: true}}
	got, changed := CleanDirtyFormattingInDocumentXML(docXML, &templateprofile.Profile{}, assigns)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1; got=%s", changed, got)
	}
	if !strings.Contains(got, `<w:commentReference w:id="4"/>`) {
		t.Fatalf("commentReference node must be preserved: %s", got)
	}
	if strings.Contains(got, `w:vanish w:val="false"`) {
		t.Fatalf("visible vanish=false must be replaced: %s", got)
	}
	if !strings.Contains(got, `<w:vanish/>`) {
		t.Fatalf("expected <w:vanish/> added to commentReference run: %s", got)
	}
	if strings.Contains(got, `<w:vanish/></w:rPr><w:t>参考文献</w:t>`) {
		t.Fatalf("visible heading text run must not be hidden: %s", got)
	}
	if _, again := CleanDirtyFormattingInDocumentXML(got, &templateprofile.Profile{}, assigns); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestCleanDirtyFormattingStripsSingleLeadingSpaceRunInBodyParagraph(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FirstLineChars: "200"},
		},
	}
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="S1"><w:r><w:t xml:space="preserve"> </w:t></w:r><w:r><w:t>核心代码</w:t></w:r></w:p>` +
		`<w:p w14:paraId="S2"><w:r><w:t xml:space="preserve"> 实现原理</w:t></w:r></w:p>` +
		`<w:p w14:paraId="S3"><w:r><w:t xml:space="preserve"> </w:t></w:r></w:p>` +
		`</w:body></w:document>`
	assigns := []roleclassify.Assignment{
		{NodeID: "P:S1", Index: 0, Role: "body", Trusted: true},
		{NodeID: "P:S2", Index: 1, Role: "body", Trusted: true},
		{NodeID: "P:S3", Index: 2, Role: "body", Trusted: true},
	}

	got, changed := CleanDirtyFormattingInDocumentXML(docXML, profile, assigns)
	if changed != 2 {
		t.Fatalf("changed = %d, want 2 (S1 + S2); got=%s", changed, got)
	}
	if strings.Contains(got, `<w:t xml:space="preserve"> </w:t></w:r><w:r><w:t>核心代码</w:t></w:r>`) {
		t.Errorf("expected single leading space run stripped before 核心代码: %s", got)
	}
	if !strings.Contains(got, `<w:t>核心代码</w:t>`) || !strings.Contains(got, `<w:t>实现原理</w:t>`) {
		t.Errorf("expected visible text preserved: %s", got)
	}
	if !strings.Contains(got, `<w:p w14:paraId="S3"><w:r><w:t xml:space="preserve"> </w:t></w:r></w:p>`) {
		t.Errorf("expected pure blank paragraph S3 untouched: %s", got)
	}
	if _, again := CleanDirtyFormattingInDocumentXML(got, profile, assigns); again != 0 {
		t.Fatalf("expected idempotent 0 changes, got %d", again)
	}
}
