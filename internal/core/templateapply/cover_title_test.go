package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNormalizeCoverTitleToDocumentXML(t *testing.T) {
	label := `<w:p><w:pPr><w:jc w:val="both"/><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/><w:u w:val="single"/></w:rPr><w:t>题目</w:t></w:r></w:p>`
	line1 := `<w:p><w:pPr><w:jc w:val="both"/><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/><w:u w:val="single"/></w:rPr><w:t>社区2型糖尿病患者疾病知识</w:t></w:r></w:p>`
	spacer := `<w:p><w:pPr><w:jc w:val="left"/><w:rPr><w:b/><w:sz w:val="36"/><w:u w:val="single"/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="36"/><w:u w:val="single"/></w:rPr></w:r></w:p>`
	line2 := `<w:p><w:pPr><w:jc w:val="both"/><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/><w:u w:val="single"/></w:rPr><w:t>认知现状及影响因素分析</w:t></w:r></w:p>`
	input := `<w:document><w:body><w:tbl>` + label + line1 + spacer + line2 + `</w:tbl><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`

	out, count := normalizeCoverTitleToDocumentXML(input)
	if count != 3 {
		t.Fatalf("expected 3 paragraphs normalized, got %d", count)
	}
	if !strings.Contains(out, `<w:sz w:val="44"/>`) {
		t.Fatalf("title runs not resized to 22pt(44): %s", out)
	}
	if strings.Count(out, `<w:u w:val="single"/>`) != 2 {
		t.Fatalf("underline should remain only on spacer (2 elements), got %d: %s", strings.Count(out, `<w:u w:val="single"/>`), out)
	}
	if !strings.Contains(out, `<w:jc w:val="center"/>`) {
		t.Fatalf("title alignment not centered: %s", out)
	}
	if !strings.Contains(out, `<w:t>题目</w:t>`) {
		t.Fatalf("label lost: %s", out)
	}
	if !strings.Contains(out, `<w:t>社区`+"2"+`型糖尿病患者疾病知识</w:t>`) {
		t.Fatalf("line1 lost: %s", out)
	}
	if !strings.Contains(out, `<w:t>认知现状及影响因素分析</w:t>`) {
		t.Fatalf("line2 lost: %s", out)
	}
	// spacer must be untouched (still sz36 left)
	if !strings.Contains(out, spacer) {
		t.Fatalf("spacer paragraph was modified: %s", out)
	}
}

func TestNormalizeCoverTitleSkipsNonCoverTable(t *testing.T) {
	bodyTable := `<w:tbl><w:p><w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>表4-1 某信息</w:t></w:r></w:p></w:tbl>`
	input := `<w:document><w:body>` + bodyTable + `<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`
	out, count := normalizeCoverTitleToDocumentXML(input)
	if count != 0 {
		t.Fatalf("expected 0 for non-cover table, got %d", count)
	}
	if out != input {
		t.Fatalf("document should be unchanged:\n%s", out)
	}
}

func TestNormalizeCoverTitleClearsFirstLineIndentToPreventLabelWrap(t *testing.T) {
	label := `<w:p><w:pPr><w:ind w:firstLine="480"/><w:jc w:val="both"/><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>题目</w:t></w:r></w:p>`
	title := `<w:p><w:pPr><w:ind w:firstLine="480"/><w:jc w:val="left"/><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>基于深度学习的图像识别研究</w:t></w:r></w:p>`
	input := `<w:document><w:body><w:tbl>` + label + title + `</w:tbl></w:body></w:document>`
	out, count := normalizeCoverTitleToDocumentXML(input)
	if count != 2 {
		t.Fatalf("expected 2 paragraphs normalized, got %d", count)
	}
	if strings.Contains(out, `w:firstLine="480"`) {
		t.Fatalf("expected stale firstLine=480 cleared: %s", out)
	}
	for _, want := range []string{`w:firstLine="0"`, `w:firstLineChars="0"`, `w:left="0"`} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %s on normalized cover title cell: %s", want, out)
		}
	}
}

func TestNormalizeCoverInfoTableAndDateInXML(t *testing.T) {
	infoRow := func(k, v string) string {
		return `<w:tr>` +
			`<w:tc><w:tcPr/><w:p><w:pPr><w:ind w:firstLine="480"/><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>` + k + `</w:t></w:r></w:p></w:tc>` +
			`<w:tc><w:tcPr><w:tcBorders><w:bottom w:val="single" w:sz="6" w:color="000000"/></w:tcBorders></w:tcPr><w:p><w:pPr><w:ind w:firstLine="480"/><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>` + v + `</w:t></w:r></w:p></w:tc>` +
			`</w:tr>`
	}
	coverTbl := `<w:tbl>` +
		infoRow("学院", "护理学院") +
		infoRow("专业", "护理学") +
		infoRow("学号", "20220152192") +
		infoRow("指导教师", "杨严政") +
		`</w:tbl>`
	datePara := `<w:p><w:pPr><w:ind w:firstLine="480"/><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>2026年 3 月</w:t></w:r></w:p>`
	bodyTbl := `<w:tbl><w:tr><w:tc><w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>人数</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>专业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>100</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>张三</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	input := `<w:document><w:body>` + coverTbl + datePara + `<w:p><w:r><w:t>摘  要</w:t></w:r></w:p>` + bodyTbl + `</w:body></w:document>`

	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"cover_field_label": {FontEastAsia: "宋体", FontSizeHalfPt: "36", Bold: true, BoldSet: true, Alignment: "distribute"},
			"cover_field":       {FontEastAsia: "宋体", FontSizeHalfPt: "36", Bold: true, BoldSet: true, Alignment: "center"},
			"cover_date":        {FontEastAsia: "宋体", FontSizeHalfPt: "32", Bold: true, BoldSet: true, Alignment: "center"},
		},
	}

	out, count := normalizeCoverInfoTableAndDateInXML(input, profile)
	if count != 9 {
		t.Fatalf("expected 8 cover cells + 1 date = 9 changes, got %d", count)
	}
	if strings.Count(out, `<w:jc w:val="distribute"/>`) != 4 {
		t.Errorf("expected 4 distribute left-label cells, got:\n%s", out)
	}
	if strings.Count(out, `<w:jc w:val="center"/>`) < 5 {
		t.Errorf("expected 4 centered value cells + 1 centered date, got:\n%s", out)
	}
	if !strings.Contains(out, `<w:sz w:val="36"/>`) || !strings.Contains(out, `<w:sz w:val="32"/>`) {
		t.Errorf("expected sz=36 on cover table and sz=32 on cover date")
	}
	if !strings.Contains(out, `<w:bottom w:val="single" w:sz="6" w:color="000000"/>`) {
		t.Errorf("expected underline cell borders preserved")
	}
	if !strings.Contains(out, `2026年 3 月`) {
		t.Errorf("date text must not be altered")
	}
	if !strings.Contains(out, bodyTbl) {
		t.Errorf("body table after abstract must remain completely untouched")
	}
	// 幂等校验
	if _, again := normalizeCoverInfoTableAndDateInXML(out, profile); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestDisambiguateCoverBannerParagraph(t *testing.T) {
	p := `<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="72"/><w:b/></w:rPr><w:t>本科毕业论文/设计</w:t></w:r></w:p>`
	next, before, after, changed := disambiguateCoverBannerParagraph(p)
	if !changed {
		t.Fatalf("expected cover banner changed")
	}
	if before != "本科毕业论文/设计" || after != "本科毕业论文" {
		t.Fatalf("unexpected rewrite before=%q after=%q", before, after)
	}
	for _, want := range []string{`<w:jc w:val="center"/>`, `<w:sz w:val="72"/>`, `<w:b/>`, `<w:t>本科毕业论文</w:t>`} {
		if !strings.Contains(next, want) {
			t.Errorf("expected %s preserved in %s", want, next)
		}
	}
	if _, _, _, again := disambiguateCoverBannerParagraph(next); again {
		t.Fatalf("expected idempotent no-op on already disambiguated banner")
	}
	longBody := `<w:p><w:r><w:t>本文讨论了本科毕业论文/设计的质量评价体系与多维度自动化格式核查方法以及相关实验评估过程与结论。</w:t></w:r></w:p>`
	if _, _, _, ch := disambiguateCoverBannerParagraph(longBody); ch {
		t.Fatalf("must not rewrite long body sentence")
	}
}

func TestNormalizeCoverInfoTableUnifiesMinorityBoldValues(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl>` +
		`<w:tr><w:tc><w:p><w:r><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>护理学院</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>专业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>护理学</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>班级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>2022级护理学5班</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>20220152192</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>冉怡琴</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"cover_field": {FontEastAsia: "宋体", FontSizeHalfPt: "28", Alignment: "center"},
		},
	}
	out, count := normalizeCoverInfoTableAndDateInXML(docXML, profile)
	if count == 0 {
		t.Fatalf("expected cover info table normalized")
	}
	if strings.Contains(out, `<w:b/>`) {
		t.Fatalf("expected minority dirty bold on 班级/学号 cleared: %s", out)
	}
	if _, again := normalizeCoverInfoTableAndDateInXML(out, profile); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestNormalizeCoverDatePreservesTemplateRightTwipsAndComplexSize(t *testing.T) {
	docXML := `<w:document><w:body>` +
		`<w:p><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>2026年 5 月</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>摘 要</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"cover_date": {
				FontEastAsia:      "宋体",
				FontSizeHalfPt:    "32",
				ComplexSizeHalfPt: "24",
				Alignment:         "center",
				RightTwips:        "140",
			},
		},
	}
	out, count := normalizeCoverInfoTableAndDateInXML(docXML, profile)
	if count == 0 {
		t.Fatal("expected cover date normalized")
	}
	if !strings.Contains(out, `w:right="140"`) || strings.Contains(out, `w:rightChars=`) {
		t.Fatalf("expected template w:right=140 preserved without w:rightChars override, got: %s", out)
	}
	if !strings.Contains(out, `<w:szCs w:val="24"/>`) || !strings.Contains(out, `<w:sz w:val="32"/>`) {
		t.Fatalf("expected sz=32 and template szCs=24 preserved, got: %s", out)
	}
}
