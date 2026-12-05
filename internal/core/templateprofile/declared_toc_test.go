package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractDeclaredTOCLevelWithoutCachedEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toc-template.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p><w:p><w:fldSimple w:instr="TOC \o &quot;1-3&quot;"/></w:p><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="20"><w:name w:val="toc 2"/><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:leftChars="200" w:left="420"/></w:pPr></w:style></w:styles>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	rule, found := profile.Styles["toc_entry_2"]
	if !found || rule.LeftChars != "200" || rule.LeftTwips != "420" || rule.Line != "360" || rule.FontSizeHalfPt != "24" || rule.SampleCount != 0 {
		t.Errorf("Extract(declared same-level TOC) = found:%t rule:%+v, want current style's 200chars/420twips/360line/24size without sample count", found, rule)
	}
	if len(rule.Sources) != 1 || rule.Sources[0].Part != "word/styles.xml" || rule.Sources[0].ParagraphStyleID != "20" {
		t.Errorf("Extract(declared TOC) sources = %+v, want exact current styles.xml identity 20", rule.Sources)
	}
	if _, exists := profile.Styles["toc_entry_3"]; exists {
		t.Error("Extract(declared level2 only) created level3, want no level extrapolation")
	}
}

func TestDeclaredTOCRejectsInvalidAndAmbiguousIdentities(t *testing.T) {
	for _, style := range []string{
		`<w:style w:type="paragraph" w:styleId="20"><w:name w:val="toc 2"/><w:basedOn w:val="Missing"/><w:pPr><w:ind w:leftChars="200"/></w:pPr></w:style>`,
		`<w:style w:type="paragraph" w:styleId="20"><w:name w:val="toc 2"/><w:basedOn w:val="20"/><w:pPr><w:ind w:leftChars="200"/></w:pPr></w:style>`,
		`<w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 2"/><w:pPr><w:ind w:leftChars="200"/></w:pPr></w:style>`,
		`<w:style w:type="character" w:styleId="20"><w:name w:val="toc 2"/><w:rPr><w:sz w:val="24"/></w:rPr></w:style>`,
	} {
		t.Run(style, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			xml := `<w:styles>` + style + `</w:styles>`
			applyDeclaredTOCStyles(profile, xml, parseStyleDefinitions(xml))
			if len(profile.Styles) != 0 {
				t.Errorf("applyDeclaredTOCStyles(%q) = %+v, want no executable rule from invalid identity or inheritance", style, profile.Styles)
			}
		})
	}
}

func TestDeclaredTOCConflictsStayAtTheirOwnProperty(t *testing.T) {
	xml := `<w:styles><w:style w:type="paragraph" w:styleId="A"><w:name w:val="toc 2"/><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:leftChars="200"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="B"><w:name w:val="目录 2"/><w:pPr><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:leftChars="300"/></w:pPr></w:style></w:styles>`
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyDeclaredTOCStyles(profile, xml, parseStyleDefinitions(xml))
	rule, blocked := ExecutableStyle(profile.Styles["toc_entry_2"])
	if rule.LeftChars != "" || rule.Line != "360" || !strings.Contains(strings.Join(blocked, ","), "LeftChars") {
		t.Errorf("applyDeclaredTOCStyles(conflicting level2) = %+v blocked:%v, want only indentation blocked", rule, blocked)
	}
	profile.Styles["toc_entry_2"] = StyleRule{Line: "480", SelectionEvidence: "observed_template_entry"}
	applyDeclaredTOCStyles(profile, xml, parseStyleDefinitions(xml))
	if rule := profile.Styles["toc_entry_2"]; rule.Line != "480" || rule.SelectionEvidence != "observed_template_entry" {
		t.Errorf("applyDeclaredTOCStyles(existing observed rule) = %+v, want existing rule preserved", rule)
	}
}

func TestDeclaredTOCDoesNotOutvoteBrokenSameLevelStyle(t *testing.T) {
	for _, broken := range []string{
		`<w:style w:type="paragraph" w:styleId="Broken"><w:name w:val="目录 2"/><w:basedOn w:val="Missing"/><w:pPr><w:ind w:leftChars="300"/></w:pPr></w:style>`,
		`<w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:pPr><w:ind w:leftChars="200"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:pPr><w:ind w:leftChars="300"/></w:pPr></w:style>`,
	} {
		t.Run(broken, func(t *testing.T) {
			xml := `<w:styles><w:style w:type="paragraph" w:styleId="Valid"><w:name w:val="toc 2"/><w:pPr><w:ind w:leftChars="200"/></w:pPr></w:style>` + broken + `</w:styles>`
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyDeclaredTOCStyles(profile, xml, parseStyleDefinitions(xml))
			if _, exists := profile.Styles["toc_entry_2"]; exists {
				t.Errorf("applyDeclaredTOCStyles(valid plus invalid level2 %q) = %+v, want missing/review instead of outvoting invalid declarations", broken, profile.Styles["toc_entry_2"])
			}
		})
	}
}
