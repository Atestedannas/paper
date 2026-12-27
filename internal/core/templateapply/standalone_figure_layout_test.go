package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNormalizeStandaloneFigureParagraphs(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		// 封面校徽：必须原样保留
		`<w:p w14:paraId="LOGO"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		// 正文标题
		`<w:p w14:paraId="H1"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		// 正文纯图段（错带缩进 200 与 fixed exact 行距）+ 紧随图题：应修正居中/零缩进/单倍行距/keepNext
		`<w:p w14:paraId="FIG1"><w:pPr><w:spacing w:before="120" w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200" w:firstLine="480"/><w:jc w:val="both"/></w:pPr><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		`<w:p w14:paraId="CAP1"><w:r><w:t>图1.1 系统架构</w:t></w:r></w:p>` +
		// 图文混排长正文段：不应被误当作纯图段
		`<w:p w14:paraId="MIX1"><w:pPr><w:ind w:firstLineChars="200"/><w:jc w:val="both"/></w:pPr><w:r><w:t>如图中符号</w:t></w:r><w:r><w:drawing><wp:inline/></w:drawing></w:r><w:r><w:t>所示。</w:t></w:r></w:p>` +
		// 表格内缩略图：不应被修改
		`<w:tbl><w:tr><w:tc><w:p><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`</w:body></w:document>`

	roles := []roleclassify.Assignment{
		{NodeID: "p:LOGO", Role: "cover_logo", Index: 0, Trusted: true},
		{NodeID: "p:H1", Role: "heading_1", Index: 1, Trusted: true},
		{NodeID: "p:FIG1", Role: "body", Index: 2, Trusted: true},
		{NodeID: "p:CAP1", Role: "figure_caption", Index: 3, Trusted: true},
		{NodeID: "p:MIX1", Role: "body", Index: 4, Trusted: true},
	}

	got, changed := NormalizeStandaloneFigureParagraphsInDocumentXML(docXML, roles)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only FIG1)", changed)
	}
	slicePara := func(id string) string {
		s := strings.Index(got, `w14:paraId="`+id+`"`)
		e := strings.Index(got[s:], "</w:p>")
		return got[s : s+e+len("</w:p>")]
	}

	fig1 := slicePara("FIG1")
	for _, want := range []string{`w:jc w:val="center"`, `w:firstLineChars="0"`, `w:line="240"`, `w:lineRule="auto"`, `w:before="120"`, `<w:keepNext/>`} {
		if !strings.Contains(fig1, want) {
			t.Errorf("FIG1 missing %q: %s", want, fig1)
		}
	}
	if strings.Contains(slicePara("LOGO"), `w:val="center"`) {
		t.Errorf("cover logo should remain untouched: %s", slicePara("LOGO"))
	}
	if !strings.Contains(slicePara("MIX1"), `w:jc w:val="both"`) {
		t.Errorf("inline text+icon paragraph should remain untouched: %s", slicePara("MIX1"))
	}
	if !strings.Contains(got[strings.Index(got, "<w:tbl"):], `w:jc w:val="left"`) {
		t.Errorf("table cell thumbnail should remain untouched")
	}

	if _, again := NormalizeStandaloneFigureParagraphsInDocumentXML(got, roles); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestNormalizeStandaloneFigureParagraphsClampsOversizedInlineImages(t *testing.T) {
	// printableW = (11906 - 1800 - 1800) * 635 = 8306 * 635 = 5274310 EMU
	// maxH = floor((16838 - 1440 - 1440) * 635 * 0.75) = floor(13958 * 635 * 0.75) = 6647497 EMU
	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:    "11906",
			MarginLeftTwips:   "1800",
			MarginRightTwips:  "1800",
			PageHeightTwips:   "16838",
			MarginTopTwips:    "1440",
			MarginBottomTwips: "1440",
		},
	}

	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><w:body>` +
		// 封面校徽超宽也不应缩放
		`<w:p w14:paraId="LOGO"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:drawing><wp:inline><wp:extent cx="9000000" cy="3000000"/><a:graphic><a:graphicData><pic:pic><pic:spPr><a:xfrm><a:ext cx="9000000" cy="3000000"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		`<w:p w14:paraId="H1"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		// 正文超宽位图：8000000x4000000 -> 等比缩放到 width<=5274310, height<=2637155
		`<w:p w14:paraId="WIDE"><w:pPr><w:jc w:val="center"/><w:ind w:firstLine="0" w:firstLineChars="0" w:left="0" w:leftChars="0"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:drawing><wp:inline><wp:extent cx="8000000" cy="4000000"/><a:graphic><a:graphicData><pic:pic><pic:spPr><a:xfrm><a:ext cx="8000000" cy="4000000"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		// 正文合规尺寸位图：3000000x2000000 -> 不应缩放
		`<w:p w14:paraId="OK"><w:pPr><w:jc w:val="center"/><w:ind w:firstLine="0" w:firstLineChars="0" w:left="0" w:leftChars="0"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:drawing><wp:inline><wp:extent cx="3000000" cy="2000000"/><a:graphic><a:graphicData><pic:pic><pic:spPr><a:xfrm><a:ext cx="3000000" cy="2000000"/></a:xfrm></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		`</w:body></w:document>`

	roles := []roleclassify.Assignment{
		{NodeID: "p:LOGO", Role: "cover_logo", Index: 0, Trusted: true},
		{NodeID: "p:H1", Role: "heading_1", Index: 1, Trusted: true},
		{NodeID: "p:WIDE", Role: "body", Index: 2, Trusted: true},
		{NodeID: "p:OK", Role: "body", Index: 3, Trusted: true},
	}

	got, changed := NormalizeStandaloneFigureParagraphsInDocumentXML(docXML, roles, profile)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1 (only WIDE)", changed)
	}
	if !strings.Contains(got, `<wp:extent cx="9000000" cy="3000000"/>`) {
		t.Errorf("cover logo extent should remain unchanged")
	}
	if !strings.Contains(got, `<wp:extent cx="3000000" cy="2000000"/>`) {
		t.Errorf("compliant figure extent should remain unchanged")
	}
	if !strings.Contains(got, `<wp:extent cx="5274310" cy="2637155"/>`) || !strings.Contains(got, `<a:ext cx="5274310" cy="2637155"/>`) {
		t.Errorf("oversized figure was not proportionally clamped on both wp:extent and a:ext: %s", got)
	}
	if _, again := NormalizeStandaloneFigureParagraphsInDocumentXML(got, roles, profile); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}
