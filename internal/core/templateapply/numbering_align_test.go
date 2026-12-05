package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCleanDirtyFormattingStripsManualLeadingSpacesAndProtectsCode(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="00000001"><w:r><w:t>　　这是学生手敲两个全角空格伪缩进的正文段落。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000002"><w:r><w:rPr><w:rFonts w:ascii="Consolas"/></w:rPr><w:t>    return a + b;</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	prof := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {FirstLineChars: "200"},
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:00000001", Index: 0, Role: "body"},
		{NodeID: "p:00000002", Index: 1, Role: "body"},
	}

	cleaned, count := CleanDirtyFormattingInDocumentXML(docXML, prof, assignments)
	if count != 1 {
		t.Fatalf("CleanDirtyFormattingInDocumentXML() count = %d, want 1", count)
	}
	if strings.Contains(cleaned, "　　这是学生") || !strings.Contains(cleaned, "这是学生手敲两个全角空格伪缩进的正文段落。") {
		t.Errorf("leading full-width spaces were not stripped cleanly: %s", cleaned)
	}
	if !strings.Contains(cleaned, "    return a + b;") {
		t.Errorf("code block indentation was unexpectedly stripped: %s", cleaned)
	}
}

func TestAlignNumberingAndCaptionsPreservesBookmarksAndSyncsCrossRefs(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="00000010"><w:r><w:t>摘要</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000011"><w:pPr><w:jc w:val="center"/></w:pPr><w:bookmarkStart w:id="1" w:name="_Toc101"/><w:r><w:rPr><w:b/></w:rPr><w:t>第一章 绪论</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p w14:paraId="00000012"><w:r><w:t>系统总体设计如图3-1所示，核心参数见表 1-2。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000013"><w:r><w:t>图3-1 系统总体架构图</w:t></w:r></w:p>` +
		`<w:p w14:paraId="00000014"><w:r><w:t>表 1-2 核心性能参数</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	prof := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{
			TwoCharTitleSpaced:   true,
			Heading1StylePattern: "decimal_space",
			CaptionSeparator:     ".",
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:00000010", Index: 0, Role: "abstract_cn"},
		{NodeID: "p:00000011", Index: 1, Role: "heading_1"},
		{NodeID: "p:00000012", Index: 2, Role: "body"},
		{NodeID: "p:00000013", Index: 3, Role: "figure_caption"},
		{NodeID: "p:00000014", Index: 4, Role: "table_caption"},
	}

	aligned, rewrites := AlignNumberingAndCaptionsInDocumentXML(docXML, prof, assignments)
	if len(rewrites) != 5 {
		t.Fatalf("AlignNumberingAndCaptionsInDocumentXML() rewrites = %d (%+v), want 5", len(rewrites), rewrites)
	}
	for _, want := range []string{
		`xml:space="preserve">摘  要</w:t>`,
		`<w:bookmarkStart w:id="1" w:name="_Toc101"/>`,
		`<w:bookmarkEnd w:id="1"/>`,
		`w14:paraId="00000011"`,
		`>1 绪论</w:t>`,
		`系统总体设计如图3.1所示，核心参数见表1.2。`,
		`>图3.1 系统总体架构图</w:t>`,
		`>表1.2 核心性能参数</w:t>`,
	} {
		if !strings.Contains(aligned, want) {
			t.Errorf("aligned XML missing %q:\n%s", want, aligned)
		}
	}
}
