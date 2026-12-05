package templateapply

import (
	"strings"
	"testing"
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
