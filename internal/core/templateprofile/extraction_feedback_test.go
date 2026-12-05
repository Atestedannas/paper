package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveDocumentEffectiveStylesReadsFullBasedOnChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "based-on-chain.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:pStyle w:val="Body"/></w:pPr><w:r><w:t>正文 English</w:t></w:r></w:p></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Arial" w:eastAsia="宋体"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="Middle"><w:basedOn w:val="Normal"/><w:pPr><w:ind w:leftChars="100"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="Body"><w:basedOn w:val="Middle"/><w:rPr><w:sz w:val="28"/></w:rPr></w:style></w:styles>`,
	})
	styles, err := ResolveDocumentEffectiveStyles(path)
	if err != nil {
		t.Fatal(err)
	}
	got := styles[0]
	if got.FontASCII != "Times New Roman" || got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "28" || got.Line != "400" || got.LeftChars != "100" {
		t.Errorf("ResolveDocumentEffectiveStyles(Body→Middle→Normal) = ASCII:%q EA:%q size:%q line:%q left:%q, want TNR/宋体/28/400/100", got.FontASCII, got.FontEastAsia, got.FontSizeHalfPt, got.Line, got.LeftChars)
	}
	for property, source := range map[string]string{"FontASCII": "style:Normal", "FontSizeHalfPt": "style:Body", "LeftChars": "style:Middle", "FontEastAsia": "document_defaults"} {
		if got.PropertyEvidence[property].Source != source {
			t.Errorf("ResolveDocumentEffectiveStyles(chain).Evidence[%s] = %+v, want source %s", property, got.PropertyEvidence[property], source)
		}
	}
}

func TestExtractKeywordBodySamplesEveryVisibleScriptRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keyword-script-runs.docx")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:rPr><w:rFonts w:ascii="黑体" w:eastAsia="黑体"/><w:sz w:val="24"/></w:rPr><w:t>关键词：</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>钇铝石榴石；</w:t></w:r><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>YAG</w:t></w:r></w:p></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["keywords_cn_body"]
	if got.FontASCII != "Times New Roman" || got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" {
		t.Errorf("Extract(keyword body with Chinese then ASCII runs) = ASCII:%q EA:%q size:%q, want actual YAG default TNR/宋体/24", got.FontASCII, got.FontEastAsia, got.FontSizeHalfPt)
	}
}

func TestTrailingContentSamplingRetainsActualLatinConflict(t *testing.T) {
	definitions := parseStyleDefinitions(`<w:styles><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`)
	raw := `<w:p><w:r><w:t>关键词：</w:t></w:r><w:r><w:t>YAG</w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Arial"/></w:rPr><w:t>HTML</w:t></w:r></w:p>`
	got, ok := extractTrailingContentEffectiveStyle("keywords_cn_body", raw, definitions, nil)
	if !ok || got.FontASCII != "" || got.PropertyEvidence["FontASCII"].State != "mixed" {
		t.Errorf("extractTrailingContentEffectiveStyle(actual competing ASCII runs) = %+v found:%t, want mixed without invented winner", got, ok)
	}
}

func TestTrailingContentSamplingExcludesSplitLabelAndKeepsParagraphChain(t *testing.T) {
	definitions := parseStyleDefinitions(`<w:styles><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:styleId="Body"><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr></w:style></w:styles>`)
	raw := `<w:p><w:pPr><w:pStyle w:val="Body"/></w:pPr><w:r><w:rPr><w:sz w:val="32"/></w:rPr><w:t>Key</w:t></w:r><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>words: alpha; beta</w:t></w:r></w:p>`
	got, ok := extractTrailingContentEffectiveStyle("keywords_en_body", raw, definitions, nil)
	if !ok || got.FontSizeHalfPt != "21" || got.Line != "400" || got.LineRule != "exact" || got.RunStyles[0].Text != "alpha; beta" {
		t.Errorf("extractTrailingContentEffectiveStyle(split label) = %+v found:%t, want body21/400exact and no label text", got, ok)
	}
}

func TestResolveDocumentEffectiveStylesDoesNotInventBrokenParents(t *testing.T) {
	for _, parent := range []string{"Missing", "Body"} {
		t.Run(parent, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "broken-parent.docx")
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:pPr><w:pStyle w:val="Body"/></w:pPr><w:r><w:t>English</w:t></w:r></w:p></w:body></w:document>`,
				"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:styleId="Body"><w:basedOn w:val="` + parent + `"/></w:style></w:styles>`,
			})
			styles, err := ResolveDocumentEffectiveStyles(path)
			if err != nil {
				t.Fatal(err)
			}
			got := styles[0]
			if got.FontASCII != "" || got.PropertyEvidence["FontASCII"].State != "unresolved" {
				t.Errorf("ResolveDocumentEffectiveStyles(Body→%s) = font:%q evidence:%+v, want unresolved parent without default assumption", parent, got.FontASCII, got.PropertyEvidence["FontASCII"])
			}
		})
	}
}

func TestExtractTOCFontSurvivesTOCContentAndPlacementClauses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toc-content-guide.docx")
	guide := "5)目次页：毕业设计或论文应有目次页。目次页由设计或论文的章、节、条、附录等的序号、名称和页码组成；另起一页排在摘要页之后，章、节、小节分别按相应要求标出，字体用小四号宋体，目录层次为2-4级，下级目录依次右缩进两个字符。"
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + guide + `</w:t></w:r></w:p><w:p><w:r><w:t>7-1.理工类毕业设计（论文）范本</w:t></w:r></w:p><w:p><w:r><w:t>目录</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="TOC"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/></w:rPr><w:t>1 绪论…………1</w:t></w:r></w:p></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="TOC"><w:name w:val="toc 1"/></w:style></w:styles>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["toc_entry"]
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || !strings.HasPrefix(got.PropertyEvidence["FontSizeHalfPt"].Source, "explicit_requirement:") {
		t.Errorf("Extract(TOC guide with content/placement before font) = EA:%q size:%q evidence:%+v, want explicit 宋体/24", got.FontEastAsia, got.FontSizeHalfPt, got.PropertyEvidence["FontSizeHalfPt"])
	}
}

func TestMissingTOCLevelInheritsOnlyPairedExplicitCommonLineSpacing(t *testing.T) {
	for _, complete := range []bool{true, false} {
		base := StyleRule{FontEastAsia: "宋体", Line: "400", LineRule: "exact", LeftChars: "400", PropertyEvidence: map[string]PropertyEvidence{
			"FontEastAsia": {State: "resolved", Value: "宋体", Source: "explicit_requirement: 目录项采用宋体"},
			"Line":         {State: "resolved", Value: "400", Source: "explicit_requirement: 凡打印论文固定行距20磅"},
			"LineRule":     {State: "resolved", Value: "exact", Source: "explicit_requirement: 凡打印论文固定行距20磅"},
		}}
		if !complete {
			delete(base.PropertyEvidence, "LineRule")
		}
		got, ok := ExplicitUniformTOCFonts(base, "toc_entry_2")
		if !ok || got.LeftChars != "" {
			t.Errorf("ExplicitUniformTOCFonts(complete:%t) = %+v found:%t, want common rule without level geometry", complete, got, ok)
		}
		if complete && (got.Line != "400" || got.LineRule != "exact") {
			t.Errorf("ExplicitUniformTOCFonts(complete line pair) = %q/%q, want 400/exact", got.Line, got.LineRule)
		}
		if !complete && (got.Line != "" || got.LineRule != "") {
			t.Errorf("ExplicitUniformTOCFonts(incomplete line pair) = %q/%q, want no partial unit rewrite", got.Line, got.LineRule)
		}
	}
}

func TestTOCDescriptionContextDoesNotPromoteAnotherSubjectsFont(t *testing.T) {
	for _, text := range []string{
		"目次页由章、节和页码组成；另起一页排在摘要页之后，表格内容应简洁，字体用小四号宋体。",
		"示例：目次页由章、节和页码组成；另起一页排在摘要页之后，字体用小四号宋体。",
	} {
		profile := &Profile{Styles: map[string]StyleRule{"toc_entry": {FontEastAsia: "黑体", FontSizeHalfPt: "32"}}}
		applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
		got := profile.Styles["toc_entry"]
		if got.FontEastAsia != "黑体" || got.FontSizeHalfPt != "32" {
			t.Errorf("applyNormativeLayout(unrelated/example %q) = %q/%q, want original 黑体/32 without TOC scope leak", text, got.FontEastAsia, got.FontSizeHalfPt)
		}
	}
}
