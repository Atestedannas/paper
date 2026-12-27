package templateprofile

import (
	"path/filepath"
	"testing"
)

func TestBodyRequirementExpandedForms(t *testing.T) {
	for _, tc := range []struct{ text, key, want string }{
		{"字体用仿宋_GB2312小三号", "FontEastAsia", "仿宋_GB2312"},
		{"字体用仿宋_GB2312小三号", "FontSizeHalfPt", "30"},
		{"正文字体Times New Roman", "FontASCII", "Times New Roman"},
		{"正文字体TimesNewRoman", "FontEastAsia", ""},
		{"1. 字体用宋体小四号、首行缩进两个字，两端对齐，1.5倍行距。测量统计数据一律用阿拉伯数字，数字与外文一律采用Times New Roman字体。", "FontEastAsia", "宋体"},
		{"1. 字体用宋体小四号、首行缩进两个字，两端对齐，1.5倍行距。测量统计数据一律用阿拉伯数字，数字与外文一律采用Times New Roman字体。", "FontASCII", "Times New Roman"},
		{"1. 字体用宋体小四号、首行缩进两个字，两端对齐，1.5倍行距。测量统计数据一律用阿拉伯数字，数字与外文一律采用Times New Roman字体。", "FontHAnsi", "Times New Roman"},
		{"1. 字体用宋体小四号、首行缩进两个字，两端对齐，1.5倍行距。测量统计数据一律用阿拉伯数字，数字与外文一律采用Times New Roman字体。", "FontCS", "Times New Roman"},
		{"左右对齐", "Alignment", "both"},
		{"左对齐或居中", "Alignment", ""},
		{"不居中", "Alignment", ""},
		{"首行缩进1.5个字符", "FirstLineChars", "150"},
		{"首行缩进0个字符", "FirstLineChars", "0"},
		{"固定值20.5磅", "Line", "410"},
		{"最小值18磅", "LineRule", "atLeast"},
		{"1.5倍行距或固定值20磅", "Line", ""},
	} {
		t.Run(tc.text+tc.key, func(t *testing.T) {
			if got := explicitBodyProperties(tc.text)[tc.key]; got != tc.want {
				t.Errorf("explicitBodyProperties(%q)[%s]=%q, want %q", tc.text, tc.key, got, tc.want)
			}
		})
	}
}

func TestTemplateHeadingVariantsAndCounterexamples(t *testing.T) {
	for text, want := range map[string]string{"Table of Contents": "toc_title", "参 考 文 献": "references_title", "第十一节 实验方法": "heading_2", "（一）研究背景": "heading_2", "1.2.3.4四级标题": "heading_4", "1.1.1 第一套三级标题": "heading_3", "8.7×10-2": "", "2026 年实验数据": "", "1.2 mm 厚度": "", "（1）加入试剂。": "", "1.2.3.4.5 过深编号": ""} {
		if got := classifyParagraph(text); got != want {
			t.Errorf("classifyParagraph(%q)=%q, want %q", text, got, want)
		}
	}
}

func TestActiveRunningSlotsResolveInheritanceAndIgnoreInactiveVariants(t *testing.T) {
	file := filepath.Join(t.TempDir(), "slots.docx")
	writeDocxEntries(t, file, map[string]string{
		"word/document.xml":            `<w:document><w:body><w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="h"/><w:headerReference w:type="even" r:id="broken"/><w:titlePg w:val="0"/></w:sectPr></w:pPr></w:p><w:sectPr/></w:body></w:document>`,
		"word/settings.xml":            `<w:settings><w:evenAndOddHeaders w:val="0"/></w:settings>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="h" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="/word/header1.xml"/></Relationships>`,
		"word/header1.xml":             `<w:hdr><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="21"/></w:rPr><w:t>论文 Header</w:t></w:r></w:p></w:hdr>`,
	})
	slots, err := ReadHeaderFooterSlots(file)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, s := range slots {
		if s.Variant != "default" || s.Error != "" {
			t.Fatalf("unexpected slot=%#v", s)
		}
		if s.Kind == "header" {
			count++
			if s.Target != "word/header1.xml" || s.Rule.FontAscii != "Times New Roman" || s.Rule.FontSizeHalfPt != "21" {
				t.Errorf("header slot=%#v", s)
			}
		}
	}
	if count != 2 {
		t.Errorf("active headers=%d, want 2 inherited slots", count)
	}
}

func TestRunningFieldSignatureIgnoresCacheButNotInstruction(t *testing.T) {
	field := func(code, result string) string {
		return `<w:ftr><w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText>` + code + `</w:instrText><w:fldChar w:fldCharType="separate"/><w:t>` + result + `</w:t><w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`
	}
	a, err := runningTextSignature(field(" PAGE ", "3"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := runningTextSignature(field(" PAGE ", "4"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := runningTextSignature(field(" NUMPAGES ", "3"))
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a == c {
		t.Fatalf("field signatures PAGE3=%q PAGE4=%q NUMPAGES=%q", a, b, c)
	}
}

func TestDirectFontStillKnownWithMissingInheritedStyle(t *testing.T) {
	got := resolveEffectiveFormatting(StyleRule{}, `<w:p><w:pPr><w:pStyle w:val="Missing"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="21"/></w:rPr><w:t>1</w:t></w:r></w:p>`, parseStyleDefinitions(""), nil)
	if got.FontASCII != "Times New Roman" || got.FontSizeHalfPt != "21" || got.Line != "" {
		t.Fatalf("direct declarations=%#v, want known Times/10.5pt and unknown inherited line", got)
	}
}
