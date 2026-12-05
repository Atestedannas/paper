package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestApplyMultiSectionHeaderFooterAndPageNumbering(t *testing.T) {
	// 3 节文档：Section 0 封面 -> Section 1 摘要 -> Section 2 正文
	doc := `<w:p w14:paraId="C001"><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rId9"/><w:footerReference w:type="default" r:id="rId10"/><w:pgNumType w:fmt="decimal" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>毕业设计论文 学号 2026001</w:t></w:r></w:p>` +
		`<w:p w14:paraId="F001"><w:pPr><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B001"><w:r><w:t>1 绪论</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, doc)

	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{
			Exists:         true,
			Text:           "chapter",
			FontEastAsia:   "宋体",
			FontSizeHalfPt: "18",
			HasUnderline:   true,
		},
		HeaderEven: templateprofile.HeaderFooterRule{
			Exists: true,
			Text:   "xx大学毕业论文",
		},
		Footer: templateprofile.HeaderFooterRule{
			Exists:       true,
			HasPageField: true,
		},
		RulePack: templateprofile.RulePack{
			HeaderPolicy:    "odd_even",
			OddHeaderText:   "chapter",
			EvenHeaderText:  "xx大学毕业论文",
			HeaderLine:      "single",
			PageNumbering:   "front_roman_body_arabic_center",
			FrontPageFormat: "upperRoman",
			BodyPageFormat:  "decimal",
			BodyPageStart:   1,
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:C001", Role: "cover_title", Confidence: 0.99, Trusted: true, Index: 0},
		{NodeID: "p:F001", Role: "abstract_title", Confidence: 0.99, Trusted: true, Index: 1},
		{NodeID: "p:B001", Role: "heading_1", Confidence: 0.99, Trusted: true, Index: 2},
	}

	changed, err := ApplyMultiSectionHeaderFooterAndPageNumbering(context.Background(), path, profile, assignments)
	if err != nil || changed == 0 {
		t.Fatalf("ApplyMultiSectionHeaderFooterAndPageNumbering = %d, %v", changed, err)
	}

	got := readCQRWSTDocumentXML(t, path)
	sections := docSectPrPattern.FindAllString(got, -1)
	if len(sections) != 3 {
		t.Fatalf("expected 3 sections, got %d: %s", len(sections), got)
	}
	// Section 0 (Cover): 无页眉页脚与页码
	if strings.Contains(sections[0], "<w:headerReference") || strings.Contains(sections[0], "<w:footerReference") || strings.Contains(sections[0], "<w:pgNumType") {
		t.Errorf("cover section should not retain header/footer/pgNumType: %s", sections[0])
	}
	// Section 1 (Frontmatter): 无页眉，有页脚，大写罗马从 1 开始
	if strings.Contains(sections[1], "<w:headerReference") || !strings.Contains(sections[1], "<w:footerReference") || !strings.Contains(sections[1], `w:fmt="upperRoman" w:start="1"`) {
		t.Errorf("frontmatter section mismatch: %s", sections[1])
	}
	// Section 2 (Body): 奇偶页眉 + 页脚 + 阿拉伯数字从 1 开始
	if !strings.Contains(sections[2], `<w:headerReference w:type="default"`) || !strings.Contains(sections[2], `<w:headerReference w:type="even"`) || !strings.Contains(sections[2], `<w:footerReference w:type="default"`) || !strings.Contains(sections[2], `w:fmt="decimal" w:start="1"`) {
		t.Errorf("body section mismatch: %s", sections[2])
	}

	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := pkg.Get("word/settings.xml")
	if !strings.Contains(string(settings), "<w:evenAndOddHeaders/>") {
		t.Errorf("expected evenAndOddHeaders in word/settings.xml: %s", string(settings))
	}
}
