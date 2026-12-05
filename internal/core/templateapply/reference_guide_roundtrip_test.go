package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestQuotedReferenceContentGuideRepairsInheritedCharacterFontsAfterSave(t *testing.T) {
	const guide = "参考文献集中著录于正文之后，不得分章节著录。属于外文文献的，直接使用外文著录，不必译成中文。“参考文献”四个字与章标题格式相同。内容部分五号字体，中文用宋体，英文用Times New Roman体，固定行距20磅，段前0磅、段后0磅。"
	template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>`+guide+`</w:t></w:r></w:p>`)
	base, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	profile := templatecontract.ExecutionProfile(base, templatecontract.Build(base))
	styles := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="character" w:styleId="af1"><w:name w:val="Local Reference Latin"/><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="30"/></w:rPr></w:style></w:styles>`
	target := `<w:p w14:paraId="596F67C0"><w:pPr><w:spacing w:line="999" w:lineRule="auto" w:before="100" w:after="120"/></w:pPr><w:r><w:t>[1] 作者. </w:t></w:r><w:r><w:rPr><w:rStyle w:val="af1"/></w:rPr><w:t>MMC</w:t></w:r><w:r><w:t>控制策略</w:t></w:r><w:r><w:rPr><w:rStyle w:val="af1"/><w:i/></w:rPr><w:t>[D]</w:t></w:r><w:r><w:t>. 2024.</w:t></w:r></w:p>`
	neighbor := `<w:p w14:paraId="596F67C1"><w:r><w:rPr><w:i/></w:rPr><w:t>原有正文与变量 x 保留。</w:t></w:r></w:p>`
	path := writeCQRWSTDocxWithEntries(t, target+neighbor, map[string]string{"word/styles.xml": styles})
	before := readCQRWSTDocumentXML(t, path)
	assignments := []roleclassify.Assignment{{NodeID: "p:596F67C0", Role: "references", Text: "[1] 作者. MMC控制策略[D]. 2024.", Trusted: true, Confidence: 1}}
	plan := BuildRoleFormatPlan(profile, assignments)
	if len(plan) != 1 || !plan[0].Apply || plan[0].RuleKey != "references" {
		t.Fatalf("BuildRoleFormatPlan(quoted reference content) = %+v, want one executable references plan", plan)
	}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(quoted reference content) = %d,%v, want 1/nil", n, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	paragraphs := templateProfileDocElementPattern.FindAllString(after, -1)
	if len(paragraphs) != 2 {
		t.Fatalf("saved reference document paragraphs = %d, want 2", len(paragraphs))
	}
	if strings.Replace(after, paragraphs[0], "", 1) != strings.Replace(before, target, "", 1) || paragraphPlainText(before) != paragraphPlainText(after) || readCQRWSTEntry(t, path, "word/styles.xml") != styles {
		t.Error("ApplyRoleFormatPlan(quoted reference content) changed neighboring XML, reference text/order or character style definitions")
	}
	if strings.Count(paragraphs[0], `<w:rStyle w:val="af1"/>`) != 2 || !strings.Contains(paragraphs[0], `<w:i/>`) {
		t.Errorf("ApplyRoleFormatPlan(quoted reference content) XML = %s, want existing character-style references and local italic preserved", paragraphs[0])
	}
	actual, err := templateprofile.ResolveDocumentEffectiveStyles(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(actual) < 1 {
		t.Fatal("ResolveDocumentEffectiveStyles(saved references) returned no paragraphs")
	}
	for _, run := range actual[0].RunStyles {
		if strings.TrimSpace(run.Text) != "" && (run.Style.FontASCII != "Times New Roman" || run.Style.FontHAnsi != "Times New Roman" || run.Style.FontEastAsia != "宋体" || run.Style.FontSizeHalfPt != "21") {
			t.Errorf("ResolveDocumentEffectiveStyles(reference run %q) = %q/%q/%q/%q, want Times New Roman/Times New Roman/宋体/21 despite inherited Calibri", run.Text, run.Style.FontASCII, run.Style.FontHAnsi, run.Style.FontEastAsia, run.Style.FontSizeHalfPt)
		}
	}
	if got := actual[0]; got.Line != "400" || got.LineRule != "exact" || got.BeforeTwips != "0" || got.AfterTwips != "0" {
		t.Errorf("ResolveDocumentEffectiveStyles(reference spacing) = %q/%q/%q/%q, want 400/exact/0/0", got.Line, got.LineRule, got.BeforeTwips, got.AfterTwips)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved quoted reference content) = %v,%v, want no issues", issues, err)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(saved quoted reference content) = %d,%v, want 0/nil", n, err)
	}
}

func TestNumberedReferenceGuideRepairsSavedDocumentWithoutOtherChanges(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>参考文献的格式说明</w:t></w:r></w:p><w:p><w:r><w:t>3. 参考文献的书写格式</w:t></w:r></w:p><w:p><w:r><w:t>（4）参考文献正文设置成字体：宋体，居左，字号：五号，固定行距22磅，段后、段前均为0行。</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	target := `<w:p w14:paraId="FE01"><w:pPr><w:jc w:val="right"/><w:spacing w:line="360" w:lineRule="auto" w:before="100" w:after="120"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Times New Roman"/><w:sz w:val="24"/><w:szCs w:val="30"/></w:rPr><w:t>[1] 作者. 中文文献 Title.</w:t></w:r></w:p>`
	neighbor := `<w:p w14:paraId="FE02"><w:r><w:rPr><w:i/></w:rPr><w:t>原有正文与变量 x 保留。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, target+neighbor)
	before := readCQRWSTDocumentXML(t, path)
	assignments := []roleclassify.Assignment{{NodeID: "p:FE01", Role: "references", Trusted: true, Confidence: 1}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(numbered reference guide) = %d,%v, want 1/nil", n, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	paragraphs := templateProfileDocElementPattern.FindAllString(after, -1)
	if len(paragraphs) != 2 {
		t.Fatalf("saved reference document paragraphs = %d, want 2", len(paragraphs))
	}
	for _, attribute := range []string{`w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:val="21"`, `w:val="30"`, `w:val="left"`, `w:line="440"`, `w:lineRule="exact"`, `w:beforeLines="0"`, `w:afterLines="0"`} {
		if !strings.Contains(paragraphs[0], attribute) {
			t.Errorf("saved reference XML = %s, want independently checked attribute %s", paragraphs[0], attribute)
		}
	}
	if strings.Replace(after, paragraphs[0], "", 1) != strings.Replace(before, target, "", 1) || paragraphPlainText(before) != paragraphPlainText(after) {
		t.Errorf("ApplyRoleFormatPlan(reference) changed neighboring XML or visible text, want only authorized target formatting changes")
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved reference) = %v,%v, want no issues", issues, err)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(saved reference) = %d,%v, want 0/nil", n, err)
	}
}

func TestCombinedSpacingGuideRepairsBothSavedParagraphSides(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>正文段前后均为0.5行。</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	target := `<w:p w14:paraId="FE03"><w:pPr><w:spacing w:before="100" w:after="120"/></w:pPr><w:r><w:t>正文内容保持不变。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, target)
	assignments := []roleclassify.Assignment{{NodeID: "p:FE03", Role: "body", Trusted: true, Confidence: 1}}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(combined spacing) = %d,%v, want 1/nil", n, err)
	}
	after := readCQRWSTDocumentXML(t, path)
	for _, attribute := range []string{`w:beforeLines="50"`, `w:afterLines="50"`} {
		if !strings.Contains(after, attribute) {
			t.Errorf("ApplyRoleFormatPlan(combined spacing) XML = %s, want %s", after, attribute)
		}
	}
	if paragraphPlainText(target) != paragraphPlainText(after) {
		t.Errorf("ApplyRoleFormatPlan(combined spacing) text = %q, want %q", paragraphPlainText(after), paragraphPlainText(target))
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(combined spacing) = %d,%v, want 0/nil after save", n, err)
	}
}
