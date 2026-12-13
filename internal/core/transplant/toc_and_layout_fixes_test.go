package transplant

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestGeneratedTOCEntriesForTemplate_FollowsTemplatePolicy(t *testing.T) {
	payloads := []string{
		"1 绪论",
		"1.1 研究背景",
		"参考文献",
		"致谢",
		"附录A 实验数据",
	}

	allowedAll := ExtractTemplateTOCUnnumberedCategories([]string{
		"1 绪论........1",
		"参考文献......16",
		"致谢..........17",
		"附录A（无附录内容可删除）....18",
	})
	gotWithAll := generatedTOCEntriesForTemplate(payloads, allowedAll)
	wantWithAll := []string{"1 绪论", "1.1 研究背景", "参考文献", "致谢", "附录A 实验数据"}
	if strings.Join(gotWithAll, "|") != strings.Join(wantWithAll, "|") {
		t.Fatalf("with template backmatter = %v, want %v", gotWithAll, wantWithAll)
	}

	gotNumberedOnly := generatedTOCEntriesForTemplate(payloads, nil)
	wantNumberedOnly := []string{"1 绪论", "1.1 研究背景"}
	if strings.Join(gotNumberedOnly, "|") != strings.Join(wantNumberedOnly, "|") {
		t.Fatalf("without unnumbered entries = %v, want %v", gotNumberedOnly, wantNumberedOnly)
	}
}

func TestApplyThreeLineTableBorders_ConsistentHeaderWidthFallbackAndProfile(t *testing.T) {
	tbl := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>H</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>D</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	SetTransplantProfile(nil)
	gotDefault := applyThreeLineTableBorders(tbl)
	if !strings.Contains(gotDefault, `w:sz="8"`) {
		t.Fatalf("expected unified 1pt (sz=8) default header border, got: %s", gotDefault)
	}

	SetTransplantProfile(&templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			TableTopBorderEighthPt:    12,
			TableHeaderBorderEighthPt: 6,
			TableBottomBorderEighthPt: 12,
		},
	})
	defer SetTransplantProfile(nil)
	gotProfile := applyThreeLineTableBorders(tbl)
	if !strings.Contains(gotProfile, `w:sz="6"`) {
		t.Fatalf("expected profile header border sz=6, got: %s", gotProfile)
	}
}

func TestNormalizeImageParagraphs_PreservesWrappedOrBackgroundAnchors(t *testing.T) {
	wrappedPara := `<w:p><w:r><w:t>正文图文环绕文字</w:t></w:r><w:r><w:drawing><wp:anchor behindDoc="0"><wp:wrapSquare wrapText="bothSides"/></wp:anchor></w:drawing></w:r></w:p>`
	if got := normalizeImageParagraphs(wrappedPara); !strings.Contains(got, "<wp:anchor") {
		t.Fatalf("expected wrapped anchor with prose preserved, got: %s", got)
	}

	behindPara := `<w:p><w:r><w:drawing><wp:anchor behindDoc="1"><wp:wrapNone/></wp:anchor></w:drawing></w:r></w:p>`
	if got := normalizeImageParagraphs(behindPara); !strings.Contains(got, "<wp:anchor") {
		t.Fatalf("expected behindDoc anchor preserved, got: %s", got)
	}

	isolatedPara := `<w:p><w:r><w:drawing><wp:anchor behindDoc="0"><wp:wrapTopAndBottom/></wp:anchor></w:drawing></w:r></w:p>`
	if got := normalizeImageParagraphs(isolatedPara); !strings.Contains(got, "<wp:inline>") {
		t.Fatalf("expected isolated floating anchor converted to inline, got: %s", got)
	}
}

func TestRenderBindings_DoesNotHardSplitLongTableByRowCount(t *testing.T) {
	var rows strings.Builder
	for i := 0; i < 20; i++ {
		rows.WriteString(`<w:tr><w:tc><w:p><w:r><w:t>row</w:t></w:r></w:p></w:tc></w:tr>`)
	}
	tbl := `<w:tbl><w:tblPr/><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid>` + rows.String() + `</w:tbl>`
	got := renderParagraphsWithPolicy([]string{"表1.1 长测试表", tbl}, true)
	if strings.Count(got, "<w:tbl>") != 1 {
		t.Fatalf("expected single unified table instead of hard row-count split, got %d tables", strings.Count(got, "<w:tbl>"))
	}
	if !strings.Contains(got, "<w:tblHeader/>") {
		t.Fatalf("expected native <w:tblHeader/> for automatic page-break header repeat: %s", got)
	}
}
