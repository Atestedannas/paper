package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFormatFootnotesInDOCXPreservesSeparatorsRefAndRepairContract(t *testing.T) {
	footnotesXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>` +
		`<w:footnote w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:footnote>` +
		`<w:footnote w:id="1"><w:p><w:pPr><w:jc w:val="both"/><w:ind w:firstLine="480"/></w:pPr>` +
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:footnoteRef/></w:r>` +
		`<w:r><w:rPr><w:rFonts w:eastAsia="微软雅黑" w:ascii="Arial"/><w:sz w:val="28"/><w:b/><w:i/></w:rPr><w:t>参见相关文献说明。</w:t></w:r>` +
		`</w:p></w:footnote>` +
		`</w:footnotes>`

	body := `<w:p><w:r><w:t>正文引用位置</w:t><w:footnoteReference w:id="1"/></w:r></w:p>`
	path := writeCQRWSTDocxWithEntries(t, body, map[string]string{
		"word/footnotes.xml": footnotesXML,
	})

	beforeSnap, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatalf("CaptureStructure(before) error = %v", err)
	}

	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman"},
		},
	}

	changed, err := FormatFootnotesInDOCX(context.Background(), path, profile)
	if err != nil || changed != 1 {
		t.Fatalf("FormatFootnotesInDOCX() = %d, %v, want 1/nil", changed, err)
	}

	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, ok := pkg.Get("word/footnotes.xml")
	if !ok {
		t.Fatal("missing word/footnotes.xml")
	}
	got := string(gotBytes)

	// 分隔符节点未修改
	if !strings.Contains(got, `<w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>`) {
		t.Errorf("separator footnote was altered: %s", got)
	}
	if !strings.Contains(got, `<w:footnote w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:footnote>`) {
		t.Errorf("continuationSeparator footnote was altered: %s", got)
	}
	// 上标 footnoteRef 保留，斜体保留，正文已统一为宋体小五(18)、非加粗、单倍行距、左对齐零缩进
	for _, want := range []string{
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:footnoteRef/></w:r>`,
		`<w:jc w:val="left"/>`,
		`w:line="240" w:lineRule="auto"`,
		`w:firstLineChars="0"`,
		`w:eastAsia="宋体"`,
		`<w:sz w:val="18"/>`,
		`<w:i/>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("formatted footnote missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `<w:b/>`) || strings.Contains(got, `微软雅黑`) || strings.Contains(got, `<w:sz w:val="28"/>`) {
		t.Errorf("old footnote styles were not cleaned:\n%s", got)
	}

	// 幂等校验
	again, err := FormatFootnotesInDOCX(context.Background(), path, profile)
	if err != nil || again != 0 {
		t.Fatalf("second FormatFootnotesInDOCX() = %d, %v, want 0/nil", again, err)
	}

	// repaircontract 结构保全门禁校验（应零 issue 通过）
	afterSnap, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatalf("CaptureStructure(after) error = %v", err)
	}
	if issues := repaircontract.ValidateStructurePreserved(beforeSnap, afterSnap); len(issues) != 0 {
		t.Fatalf("ValidateStructurePreserved() = %+v, want clean", issues)
	}
}
