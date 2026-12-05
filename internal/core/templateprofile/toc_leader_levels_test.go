package templateprofile

import (
	"path/filepath"
	"slices"
	"testing"
)

func leaderLevelParagraph(text, font, size, alignment, left string) string {
	return `<w:p><w:pPr><w:jc w:val="` + alignment + `"/><w:ind w:leftChars="` + left + `"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="` + font + `"/><w:sz w:val="` + size + `"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
}

func TestExtractManualLeaderTOCSamplesStayInTheirActualLevel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual-leader-levels.docx")
	body := leaderLevelParagraph("目录", "黑体", "32", "center", "0") +
		leaderLevelParagraph("1 绪论…………1", "宋体", "24", "left", "0") +
		leaderLevelParagraph("1.1 课题背景…………1", "宋体", "22", "both", "200") +
		leaderLevelParagraph("1.1.1 模型…………2", "楷体", "20", "right", "400") +
		leaderLevelParagraph("1 绪论", "黑体", "32", "center", "0")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ key, font, size, alignment, left string }{
		{"toc_entry", "宋体", "24", "left", "0"},
		{"toc_entry_2", "宋体", "22", "both", "200"},
		{"toc_entry_3", "楷体", "20", "right", "400"},
	} {
		got := profile.Styles[want.key]
		if got.SampleCount != 1 || got.FontEastAsia != want.font || got.FontSizeHalfPt != want.size || got.Alignment != want.alignment || got.LeftChars != want.left {
			t.Errorf("Extract(manual leader TOC).Styles[%s] = count:%d font:%q size:%q align:%q left:%q, want 1/%s/%s/%s/%s from that level only", want.key, got.SampleCount, got.FontEastAsia, got.FontSizeHalfPt, got.Alignment, got.LeftChars, want.font, want.size, want.alignment, want.left)
		}
	}
}

func TestExtractManualLeaderTOCConflictsAreLocalToOneLevel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual-leader-conflict.docx")
	body := leaderLevelParagraph("目录", "黑体", "32", "center", "0") +
		leaderLevelParagraph("1 绪论…………1", "宋体", "24", "left", "0") +
		leaderLevelParagraph("1.1 课题背景…………1", "宋体", "22", "both", "200") +
		leaderLevelParagraph("1.2 研究内容…………2", "黑体", "22", "both", "200") +
		leaderLevelParagraph("1.1.1 模型…………2", "楷体", "20", "right", "400") +
		leaderLevelParagraph("1 绪论", "黑体", "32", "center", "0")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	second, blocked := ExecutableStyle(profile.Styles["toc_entry_2"])
	if second.FontEastAsia != "" || !slices.Contains(blocked, "FontEastAsia") {
		t.Errorf("Extract(competing level2 font).ExecutableStyle = font:%q blocked:%v, want retained same-level conflict", second.FontEastAsia, blocked)
	}
	if profile.Styles["toc_entry"].FontEastAsia != "宋体" || profile.Styles["toc_entry_3"].FontEastAsia != "楷体" {
		t.Errorf("Extract(level2 conflict) contaminated other levels: %+v", profile.Styles)
	}
}

func TestExtractUniformTOCRequirementOverlaysObservedLevelsWithoutGeometry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual-leader-uniform-guide.docx")
	body := `<w:p><w:r><w:t>目次页字体用小四号宋体。</w:t></w:r></w:p><w:p><w:r><w:t>7-1.理工类毕业设计（论文）范本</w:t></w:r></w:p>` +
		leaderLevelParagraph("目录", "黑体", "32", "center", "0") +
		leaderLevelParagraph("1 绪论…………1", "黑体", "32", "left", "0") +
		leaderLevelParagraph("1.1 课题背景…………1", "楷体", "22", "right", "200") +
		leaderLevelParagraph("1.1.1 模型…………2", "仿宋", "20", "both", "400")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ key, alignment, left string }{{"toc_entry_2", "right", "200"}, {"toc_entry_3", "both", "400"}} {
		got := profile.Styles[want.key]
		if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.Alignment != want.alignment || got.LeftChars != want.left {
			t.Errorf("Extract(common TOC guide).Styles[%s] = font:%q size:%q align:%q left:%q, want explicit宋体/24 with original %s/%s", want.key, got.FontEastAsia, got.FontSizeHalfPt, got.Alignment, got.LeftChars, want.alignment, want.left)
		}
	}
}

func TestUniformTOCRequirementsRetainSpecificExplicitLevelEvidence(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{
		"toc_entry": {FontEastAsia: "宋体", FontSizeHalfPt: "24", PropertyEvidence: map[string]PropertyEvidence{
			"FontEastAsia":   {State: "resolved", Value: "宋体", Source: "explicit_requirement: 目录项小四号宋体"},
			"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "explicit_requirement: 目录项小四号宋体"},
		}},
		"toc_entry_2": {FontSizeHalfPt: "22", LeftChars: "200", PropertyEvidence: map[string]PropertyEvidence{
			"FontEastAsia":   {State: "conflict", Source: "explicit_requirement: 二级目录宋体 | 二级目录黑体"},
			"FontSizeHalfPt": {State: "resolved", Value: "22", Source: "explicit_requirement: 二级目录11磅"},
		}},
	}}
	applyUniformTOCRequirements(profile)
	got := profile.Styles["toc_entry_2"]
	if got.FontEastAsia != "" || got.PropertyEvidence["FontEastAsia"].State != "conflict" || got.FontSizeHalfPt != "22" || got.LeftChars != "200" {
		t.Errorf("applyUniformTOCRequirements(specific level evidence) = %+v, want retained conflict/22/indent200", got)
	}
}

func TestExtractNativeTOCLevelPrecedesPrefixAndUnnumberedRowsStayGeneric(t *testing.T) {
	path := filepath.Join(t.TempDir(), "native-toc-level.docx")
	body := leaderLevelParagraph("目录", "黑体", "32", "center", "0") +
		`<w:p><w:pPr><w:pStyle w:val="NativeTOC2"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="22"/></w:rPr><w:t>1.1.1 自定义层级…………1</w:t></w:r></w:p>` +
		leaderLevelParagraph("参考文献…………5", "宋体", "24", "left", "0")
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="NativeTOC2"><w:name w:val="toc 2"/></w:style></w:styles>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Styles["toc_entry_2"].SampleCount != 1 || profile.Styles["toc_entry"].SampleCount != 1 {
		t.Errorf("Extract(native level plus unnumbered row) = level2:%d generic:%d, want one of each", profile.Styles["toc_entry_2"].SampleCount, profile.Styles["toc_entry"].SampleCount)
	}
	if _, exists := profile.Styles["toc_entry_3"]; exists {
		t.Error("Extract(native TOC2) invented TOC3 from a weaker numeric prefix")
	}
}
