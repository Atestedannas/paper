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

func TestBilingualFigureCaptionAndEnglishSubfigKeepNextChain(t *testing.T) {
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="4000000" cy="2500000"/></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p><w:r><w:t>Negative  order component</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>图2-9 内环电流控制器结构图</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Figure 2-9 Inner loop current controller structure diagram</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>后续正文段落。</w:t></w:r></w:p>` +
		`<w:sectPr/></w:body></w:document>`

	got, changed := bindCaptionAndFigureKeepNext(doc, nil)
	if changed < 3 {
		t.Fatalf("expected keepNext on image, English subfig label, and CN caption; changed=%d", changed)
	}
	elems := templateProfileDocElementPattern.FindAllString(got, -1)
	for i := 0; i <= 2; i++ {
		if !strings.Contains(elems[i], `<w:keepNext/>`) {
			t.Fatalf("elem[%d] missing keepNext after table_format: %s", i, elems[i])
		}
	}
	if strings.Contains(elems[3], `<w:keepNext/>`) {
		t.Fatalf("last English caption must not force keepNext to following body: %s", elems[3])
	}

	// 验证 RepairOrphanCaptions 能跨中文图题与英文子图注回溯到图片并全部补齐 keepNext
	repaired, rChanges := repairOrphanCaptionsInXML(doc, []string{"Figure 2-9 Inner loop current controller"})
	if rChanges < 3 {
		t.Fatalf("expected RepairOrphanCaptions to scale/pin across bilingual caption chain, changes=%d", rChanges)
	}
	rElems := templateProfileDocElementPattern.FindAllString(repaired, -1)
	for i := 0; i <= 2; i++ {
		if !strings.Contains(rElems[i], `<w:keepNext/>`) {
			t.Fatalf("repaired elem[%d] missing keepNext: %s", i, rElems[i])
		}
	}
}

func TestRepairHeaderFooterIndentationAndSpacingAndCoverOverflow(t *testing.T) {
	// 1. 封面溢出压缩：保留首个空段并压缩行距至 160，删除多余连续空段，保留 sectPr
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>本科毕业论文</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:spacing w:line="360"/></w:pPr></w:p>` +
		`<w:p/>` +
		`<w:p/>` +
		`<w:p><w:r><w:t>2026年5月</w:t></w:r><w:pPr><w:sectPr/></w:pPr></w:p>` +
		`<w:p><w:r><w:t>正文</w:t></w:r></w:p><w:p/><w:p/><w:sectPr/></w:body></w:document>`
	repaired, changes := repairCoverOverflowInXML(doc)
	if changes != 3 {
		t.Fatalf("repairCoverOverflowInXML() changes = %d, want 3 (1 compressed + 2 deleted); got=%s", changes, repaired)
	}
	if !strings.Contains(repaired, `w:line="160"`) || !strings.Contains(repaired, `<w:sectPr/>`) {
		t.Fatalf("expected compressed single blank and preserved sectPr: %s", repaired)
	}
	if !strings.Contains(repaired, `<w:p><w:r><w:t>正文</w:t></w:r></w:p><w:p/><w:p/>`) {
		t.Fatalf("body blanks must NOT be touched: %s", repaired)
	}

	// 2. 居中页眉/页脚显式归零缩进
	hdr := `<?xml version="1.0" encoding="UTF-8"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>测试页眉</w:t></w:r></w:p></w:hdr>`
	fixedHdr := normalizeCenteredRunningParagraphsXML(hdr)
	for _, want := range []string{`w:firstLine="0"`, `w:firstLineChars="0"`, `w:left="0"`, `w:right="0"`, `w:line="240"`} {
		if !strings.Contains(fixedHdr, want) {
			t.Errorf("centered header missing %s: %s", want, fixedHdr)
		}
	}
	if again := normalizeCenteredRunningParagraphsXML(fixedHdr); again != fixedHdr {
		t.Errorf("expected idempotent centered header normalization, got diff:\n%s\nvs\n%s", fixedHdr, again)
	}
}
