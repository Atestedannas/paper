package templateprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestExtractAnnotatedTOCHierarchyOverridesReusedLevelOneStyle(t *testing.T) {
	profile, err := Extract(writeAnnotatedTOCFixture(t, []string{
		"一、 ********（黑体小4，顶格）",
		"（一） ********（宋体小4，缩进两格）",
		"（二） ********",
		"1. ********（宋体小4，缩进4格）",
		"2. ********",
	}))
	if err != nil {
		t.Fatalf("Extract(annotated TOC) error = %v, want nil", err)
	}
	for _, tc := range []struct {
		key, indent string
		samples     int
	}{{"toc_entry_2", "200", 2}, {"toc_entry_3", "400", 2}} {
		rule, ok := profile.Styles[tc.key]
		if !ok || rule.FontEastAsia != "宋体" || rule.FontSizeHalfPt != "24" || rule.FirstLineChars != tc.indent || rule.SampleCount != tc.samples {
			t.Errorf("Extract(annotated TOC) %s = %+v found:%t, want 宋体24/indent%s/%d samples", tc.key, rule, ok, tc.indent, tc.samples)
		}
		if rule.FontASCII != "" || rule.FontHAnsi != "" || rule.Alignment != "" || rule.Line != "" || rule.BoldSet || rule.ItalicSet {
			t.Errorf("Extract(annotated TOC) %s promoted sampled/default properties: %+v", tc.key, rule)
		}
		if rule.SelectionEvidence == "" || !strings.HasPrefix(rule.PropertyEvidence["FirstLineChars"].Source, "explicit_requirement:") || !strings.Contains(rule.PropertyEvidence["FontEastAsia"].Source, "宋体小4") {
			t.Errorf("Extract(annotated TOC) %s lacks annotation provenance: %+v", tc.key, rule.PropertyEvidence)
		}
	}
	if got := profile.Styles["toc_entry"].SampleCount; got != 1 {
		t.Errorf("Extract(annotated TOC) first-level samples = %d, want 1 without second/third-level contamination", got)
	}
	base := profile.Styles["toc_entry"]
	if base.FontEastAsia != "黑体" || base.FontSizeHalfPt != "24" || !strings.Contains(base.PropertyEvidence["FontEastAsia"].Source, "黑体小4") {
		t.Errorf("Extract(complete annotated TOC) base = %+v, want explicit 黑体24 with source", base)
	}
	if base.FontASCII != "" || base.FontHAnsi != "" || base.FontCS != "" || base.FontASCIITheme != "" || base.FontHAnsiTheme != "" || base.FontCSTheme != "" || base.BoldSet || base.ItalicSet || base.Line != "" || base.LineRule != "" || base.Alignment != "" || base.FirstLineChars != "" || base.FirstLineTwips != "" || base.LeftChars != "" || base.HangingChars != "" {
		t.Errorf("Extract(complete annotated TOC) base promoted properties absent from its note: %+v", base)
	}
}

func TestExtractAnnotatedTOCHierarchyRequiresCompleteUnambiguousTeachingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		texts []string
	}{
		{name: "ordinary research entries", texts: []string{"一、 研究背景", "（一） 文献综述", "1. 方法说明"}},
		{name: "missing first annotation", texts: []string{"一、 ********", "（一） ********（宋体小4，缩进两格）", "1. ********（宋体小4，缩进4格）"}},
		{name: "incomplete hierarchy", texts: []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进两格）"}},
		{name: "optional annotation", texts: []string{"一、 ********（黑体小4，顶格）", "（一） ********（建议宋体小4，缩进两格）", "1. ********（宋体小4，缩进4格）"}},
		{name: "conflicting same level annotations", texts: []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进两格）", "（二） ********（黑体小4，缩进三格）", "1. ********（宋体小4，缩进4格）"}},
		{name: "nonmonotonic indent", texts: []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进4格）", "1. ********（宋体小4，缩进两格）"}},
		{name: "numbers in prose", texts: []string{"一、 原文（黑体小4，顶格）", "（一） 文献中的缩进两格示例", "1. 2024年页码与层级的研究"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile, err := Extract(writeAnnotatedTOCFixture(t, tc.texts))
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			for _, key := range []string{"toc_entry_2", "toc_entry_3"} {
				if rule, found := profile.Styles[key]; found {
					t.Errorf("Extract(%s) created %s = %+v, want native level preserved", tc.name, key, rule)
				}
			}
		})
	}
}

func TestRealHebtuAnnotatedTOCLevels(t *testing.T) {
	path := os.Getenv("PAPER_HEBTU_TEMPLATE")
	if path == "" {
		t.Skip("set PAPER_HEBTU_TEMPLATE to the original reviewed local template")
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(real hebtu) error = %v, want nil", err)
	}
	base := profile.Styles["toc_entry"]
	if base.FontASCII != "" || base.FontHAnsi != "" || base.FontCS != "" || base.FontASCIITheme != "" || base.FontHAnsiTheme != "" || base.FontCSTheme != "" || base.BoldSet || base.ItalicSet || base.Line != "" || base.FirstLineChars != "" || base.LeftChars != "" || base.HangingChars != "" {
		t.Errorf("Extract(real hebtu) first-level nonexplicit font/emphasis/geometry = %+v, want preserved target properties", base)
	}
	for _, tc := range []struct {
		key, indent, annotation string
		samples                 int
	}{{"toc_entry_2", "200", "缩进两格", 6}, {"toc_entry_3", "400", "缩进4格", 2}} {
		rule, found := profile.Styles[tc.key]
		if !found || rule.FontEastAsia != "宋体" || rule.FontSizeHalfPt != "24" || rule.FirstLineChars != tc.indent || rule.SampleCount != tc.samples || !strings.Contains(rule.PropertyEvidence["FirstLineChars"].Source, tc.annotation) {
			t.Errorf("Extract(real hebtu) %s = %+v found:%t, want explicit 宋体24/indent%s/%d samples with original note", tc.key, rule, found, tc.indent, tc.samples)
		}
	}
}

func TestAnnotatedTOCHierarchyRequiresDirectoryContextAndUnambiguousIndentKind(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{name: "outside directory", from: `<w:p><w:r><w:t>目录</w:t></w:r></w:p>`},
		{name: "left versus first line", from: `w:firstLineChars="100" w:firstLine="240"`, to: `w:leftChars="100" w:left="240"`},
		{name: "mixed hanging", from: `w:firstLineChars="100" w:firstLine="240"`, to: `w:firstLineChars="100" w:firstLine="240" w:hanging="100"`},
		{name: "no visible page tab", from: `<w:tab/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeAnnotatedTOCFixture(t, []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进两格）", "1. ********（宋体小4，缩进4格）"})
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			doc, _ := pkg.Get("word/document.xml")
			pkg.Set("word/document.xml", []byte(strings.ReplaceAll(string(doc), tc.from, tc.to)))
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			profile, err := Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s) error = %v, want nil", tc.name, err)
			}
			for _, key := range []string{"toc_entry_2", "toc_entry_3"} {
				if _, found := profile.Styles[key]; found {
					t.Errorf("Extract(%s) created %s, want native role preserved", tc.name, key)
				}
			}
		})
	}
}

func TestAnnotatedTOCHierarchyPreservesOrdinaryDistinctNativeLevels(t *testing.T) {
	path := writeAnnotatedTOCFixture(t, []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进两格）", "1. ********（宋体小4，缩进4格）"})
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	updated := strings.Replace(string(doc), `<w:pStyle w:val="1"/><w:ind w:firstLineChars="100"`, `<w:pStyle w:val="2"/><w:ind w:firstLineChars="100"`, 1)
	updated = strings.Replace(updated, `<w:pStyle w:val="1"/><w:ind w:firstLineChars="200"`, `<w:pStyle w:val="3"/><w:ind w:firstLineChars="200"`, 1)
	pkg.Set("word/document.xml", []byte(updated))
	styles, _ := pkg.Get("word/styles.xml")
	pkg.Set("word/styles.xml", []byte(strings.Replace(string(styles), `</w:styles>`, `<w:style w:type="paragraph" w:styleId="2"><w:name w:val="toc 2"/><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="22"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="3"><w:name w:val="toc 3"/><w:rPr><w:rFonts w:eastAsia="仿宋"/><w:sz w:val="26"/></w:rPr></w:style></w:styles>`, 1)))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(distinct native TOC levels) error = %v, want nil", err)
	}
	for _, tc := range []struct{ key, font, size string }{{"toc_entry_2", "楷体", "22"}, {"toc_entry_3", "仿宋", "26"}} {
		rule := profile.Styles[tc.key]
		if rule.FontEastAsia != tc.font || rule.FontSizeHalfPt != tc.size || strings.Contains(rule.SelectionEvidence, "annotated_toc") {
			t.Errorf("Extract(distinct native levels) %s = %+v, want original %s/%s", tc.key, rule, tc.font, tc.size)
		}
	}
}

func TestAnnotatedTOCHierarchyConflictingRegionsStayUnderReview(t *testing.T) {
	path := writeAnnotatedTOCFixture(t, []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进两格）", "1. ********（宋体小4，缩进4格）"})
	other := writeAnnotatedTOCFixture(t, []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进三格）", "1. ********（宋体小4，缩进5格）"})
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ooxmlpkg.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	otherDoc, _ := second.Get("word/document.xml")
	body := string(otherDoc)
	body = body[strings.Index(body, `<w:body>`)+len(`<w:body>`) : strings.Index(body, `</w:body>`)]
	pkg.Set("word/document.xml", []byte(strings.Replace(string(doc), `</w:body>`, body+`</w:body>`, 1)))
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(conflicting annotated TOC regions) error = %v, want structured review", err)
	}
	for _, key := range []string{"toc_entry_2", "toc_entry_3"} {
		rule, blocked := ExecutableStyle(profile.Styles[key])
		if rule.FirstLineChars != "" || len(blocked) == 0 || rule.SelectionEvidence != "conflicting_annotated_toc_hierarchies" {
			t.Errorf("ExecutableStyle(conflicting annotated TOC %s) = %+v blocked:%v, want no executable indent and explicit review", key, rule, blocked)
		}
	}
}

func TestAnnotatedTOCBaseFlushLeftDoesNotInventIndentKinds(t *testing.T) {
	for _, tc := range []struct{ name, properties, wantFirst string }{
		{name: "absent kind"},
		{name: "first line kind", properties: `<w:ind w:firstLineChars="100" w:firstLine="240"/>`, wantFirst: "0"},
		{name: "left kind", properties: `<w:ind w:leftChars="100" w:left="240"/>`},
		{name: "mixed kinds", properties: `<w:ind w:firstLineChars="100" w:firstLine="240" w:left="240"/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeAnnotatedTOCFixture(t, []string{"一、 ********（黑体小4，顶格）", "（一） ********（宋体小4，缩进两格）", "1. ********（宋体小4，缩进4格）"})
			pkg, err := ooxmlpkg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			doc, _ := pkg.Get("word/document.xml")
			pkg.Set("word/document.xml", []byte(strings.Replace(string(doc), `<w:pStyle w:val="1"/></w:pPr>`, `<w:pStyle w:val="1"/>`+tc.properties+`</w:pPr>`, 1)))
			if err := pkg.Write(path); err != nil {
				t.Fatal(err)
			}
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			rule := profile.Styles["toc_entry"]
			if rule.FirstLineChars != tc.wantFirst || rule.LeftChars != "" || rule.LeftTwips != "" || rule.HangingChars != "" || rule.HangingTwips != "" {
				t.Errorf("Extract(flush-left %s) first/left/hanging = %q/%q/%q, want only existing kind %q", tc.name, rule.FirstLineChars, rule.LeftChars, rule.HangingChars, tc.wantFirst)
			}
		})
	}
}

func writeAnnotatedTOCFixture(t *testing.T, texts []string) string {
	t.Helper()
	var body strings.Builder
	body.WriteString(`<w:p><w:r><w:t>目录</w:t></w:r></w:p>`)
	for _, text := range texts {
		indent := ""
		if strings.HasPrefix(text, "（") {
			indent = `<w:ind w:firstLineChars="100" w:firstLine="240"/>`
		} else if strings.HasPrefix(text, "1.") || strings.HasPrefix(text, "2.") {
			indent = `<w:ind w:firstLineChars="200" w:firstLine="480"/>`
		}
		body.WriteString(`<w:p><w:pPr><w:pStyle w:val="1"/>` + indent + `</w:pPr><w:r><w:t>` + text + `</w:t></w:r><w:r><w:tab/><w:t>42</w:t></w:r></w:p>`)
	}
	path := filepath.Join(t.TempDir(), "annotated-toc.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="1"><w:name w:val="toc 1"/><w:pPr><w:jc w:val="right"/><w:spacing w:line="540" w:lineRule="exact"/></w:pPr><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="微软雅黑"/><w:sz w:val="32"/><w:b/><w:i/></w:rPr></w:style></w:styles>`,
	})
	return path
}
