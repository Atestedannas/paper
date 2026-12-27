package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRepairIsolatedHeadingPages(t *testing.T) {
	body := `<w:p w14:paraId="H1"><w:r><w:t>目   录</w:t><w:br w:type="page"/></w:r></w:p>` +
		`<w:p w14:paraId="P1"><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>1 绪论……1</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)

	changes, err := RepairIsolatedHeadingPages(context.Background(), path, []string{"目录"})
	if err != nil || changes == 0 {
		t.Fatalf("RepairIsolatedHeadingPages() = %d, %v, want >0/nil", changes, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, `<w:keepNext/>`) {
		t.Errorf("expected keepNext injected on isolated heading: %s", got)
	}
	if strings.Contains(got, `w:type="page"`) || strings.Contains(got, `pageBreakBefore`) {
		t.Errorf("expected stray page breaks removed: %s", got)
	}
}

func TestRepairOverflowOrSplitFigures(t *testing.T) {
	// 宽度 7000000 EMU (> A4 版心 ~5274310 EMU)，应等比缩放到版心安全宽以内
	body := `<w:p w14:paraId="F1"><w:r><w:drawing><wp:inline><wp:extent cx="7000000" cy="4000000"/><a:graphic><a:graphicData><a:xfrm><a:ext cx="7000000" cy="4000000"/></a:xfrm></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p w14:paraId="F2"><w:r><w:drawing><wpg:wgp><w:t>查阅文献确定选题</w:t></wpg:wgp><wp:inline><wp:extent cx="4000000" cy="5000000"/></wp:inline></w:drawing></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	profile := &templateprofile.Profile{}

	changes, err := RepairOverflowOrSplitFigures(context.Background(), path, profile, 0.80, []string{"查阅文献确定选题"})
	if err != nil || changes != 2 {
		t.Fatalf("RepairOverflowOrSplitFigures() = %d, %v, want 2/nil", changes, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if strings.Contains(got, `cx="7000000"`) || strings.Contains(got, `cy="5000000"`) {
		t.Errorf("expected both overflowing and split figures scaled down: %s", got)
	}
}

func TestRepairCrampedTables(t *testing.T) {
	body := `<w:tbl><w:tblGrid><w:gridCol w:w="5000"/><w:gridCol w:w="400"/><w:gridCol w:w="1200"/><w:gridCol w:w="1200"/><w:gridCol w:w="1200"/></w:tblGrid>` +
		`<w:tr><w:tc><w:tcPr><w:tcW w:w="5000" w:type="dxa"/></w:tcPr><w:p><w:pPr><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>单因素分析表</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="400" w:type="dxa"/></w:tcPr><w:p><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>46.72</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="1200" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>c3</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="1200" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>c4</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:tcW w:w="1200" w:type="dxa"/></w:tcPr><w:p><w:r><w:t>c5</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	path := writeCQRWSTDocx(t, body)

	changes, err := RepairCrampedTables(context.Background(), path, &templateprofile.Profile{}, []string{"单因素分析表"})
	if err != nil || changes != 1 {
		t.Fatalf("RepairCrampedTables() = %d, %v, want 1/nil", changes, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if strings.Contains(got, `<w:gridCol w:w="400"/>`) || strings.Contains(got, `w:firstLineChars="200"`) {
		t.Errorf("expected narrow column widened and cell indent cleared: %s", got)
	}
	if !strings.Contains(got, `w:sz w:val="18"`) {
		t.Errorf("expected >=5-col cramped table font lowered to 18 half-pt: %s", got)
	}
}

func TestRepairBrokenReferenceFields(t *testing.T) {
	body := `<w:p><w:bookmarkStart w:id="1" w:name="_RefFig1"/><w:r><w:t>图1.1</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		// 大小写偏差：可自动重绑为 _RefFig1 并置 dirty="true"
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF _reffig1 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>错误! 引用源未找到</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		// 完全缺失书签：替换报错提示为中性占位
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF _Missing999 \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>错误: 引用源未找到</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)

	changes, err := RepairBrokenReferenceFields(context.Background(), path)
	if err != nil || changes != 2 {
		t.Fatalf("RepairBrokenReferenceFields() = %d, %v, want 2/nil", changes, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, `REF _RefFig1`) || !strings.Contains(got, `w:dirty="true"`) {
		t.Errorf("expected case-mismatched REF rebound with dirty flag: %s", got)
	}
	if strings.Contains(got, `错误: 引用源未找到`) || !strings.Contains(got, `[引用待核对]`) {
		t.Errorf("expected unresolvable field error replaced with neutral placeholder: %s", got)
	}
}

func TestRepairIsolatedHeadingPagesStrictAnchorMatching(t *testing.T) {
	body := `<w:p w14:paraId="T1"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="T2"><w:r><w:t>1.1 绪论背景概述</w:t></w:r></w:p>` +
		`<w:p w14:paraId="T3"><w:r><w:t>第1章</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)

	// 短锚点 "1" 或 "绪论" 应优先去编号精确匹配 "1 绪论"，不得误命中 "1.1 绪论背景概述" 或 "第1章"
	changes, err := RepairIsolatedHeadingPages(context.Background(), path, []string{"1", "绪论"})
	if err != nil {
		t.Fatalf("RepairIsolatedHeadingPages() err = %v", err)
	}
	if changes != 1 {
		t.Fatalf("expected exactly 1 matched heading, got %d", changes)
	}
	got := readCQRWSTDocumentXML(t, path)
	if strings.Count(got, `<w:keepNext/>`) != 1 {
		t.Fatalf("expected keepNext only on exact heading, got: %s", got)
	}
	t2Idx := strings.Index(got, `w14:paraId="T2"`)
	if strings.Contains(got[t2Idx:], `<w:keepNext/>`) {
		t.Fatalf("short anchor must not hit T2 or T3: %s", got)
	}
}
