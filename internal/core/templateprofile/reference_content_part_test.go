package templateprofile

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const referenceContentPartGuide = "参考文献集中著录于正文之后，不得分章节著录。属于外文文献的，直接使用外文著录，不必译成中文。“参考文献”四个字与章标题格式相同。内容部分五号字体，中文用宋体，英文用Times New Roman体，固定行距20磅，段前0磅、段后0磅。"

func TestExtractReferenceContentPartAfterQuotedTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reference-content-guide.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>` + referenceContentPartGuide + `</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got, blocked := ExecutableStyle(profile.Styles["references"])
	if got.FontEastAsia != "宋体" || got.FontASCII != "Times New Roman" || got.FontHAnsi != "Times New Roman" || got.FontSizeHalfPt != "21" || got.Line != "400" || got.LineRule != "exact" || got.BeforeTwips != "0" || got.AfterTwips != "0" || len(blocked) != 0 {
		t.Errorf("Extract(quoted reference title/content guide) = font:%q/%q/%q size:%q line:%q/%q spacing:%q/%q blocked:%v, want 宋体/TNR/TNR/21/400/exact/0/0 without blocked properties", got.FontEastAsia, got.FontASCII, got.FontHAnsi, got.FontSizeHalfPt, got.Line, got.LineRule, got.BeforeTwips, got.AfterTwips, blocked)
	}
	for _, role := range []string{"body", "references_title", "figure_caption"} {
		if other := profile.Styles[role]; other.FontSizeHalfPt == "21" || other.Line == "400" {
			t.Errorf("Extract(reference content) %s = %+v, want no content formatting propagated to unrelated role", role, other)
		}
	}
	if source := got.PropertyEvidence["FontASCII"].Source; !strings.Contains(source, "“参考文献”") || !strings.Contains(source, "内容部分") {
		t.Errorf("Extract(reference content) FontASCII source = %q, want original quoted-title/content evidence", source)
	}
}

func TestReferenceContentPartDoesNotGuessSubjectOrCrossBoundaries(t *testing.T) {
	for _, text := range []string{
		"内容部分五号字体，中文用宋体。",
		"“图题”两个字与章标题格式相同。内容部分五号字体，中文用宋体。",
		"“参考文献”四个字与章标题格式相同。表格内容需要完整。内容部分五号字体，中文用宋体。",
		"“参考文献”四个字与章标题格式相同。正文采用小四号黑体。内容部分五号字体，中文用宋体。",
	} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			if got := profile.Styles["references"]; got.FontSizeHalfPt != "" || got.FontEastAsia != "" {
				t.Errorf("applyNormativeLayout(%q) references = %+v, want no guessed content scope", text, got)
			}
		})
	}
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "“参考文献”四个字与章标题格式相同。"}, {Text: "内容部分五号字体，中文用宋体。"}}, nil)
	if got := profile.Styles["references"]; got.FontSizeHalfPt != "" || got.FontEastAsia != "" {
		t.Errorf("applyNormativeLayout(separate paragraphs) references = %+v, want no paragraph scope leak", got)
	}
}

func TestReferenceContentPartKeepsOptionalAndConflictingFontsForReview(t *testing.T) {
	for _, content := range []string{"可用五号宋体", "建议使用五号宋体", "五号宋体或黑体"} {
		text := "“参考文献”四个字与章标题格式相同。内容部分" + content + "。"
		profile := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
		got, blocked := ExecutableStyle(profile.Styles["references"])
		if got.FontEastAsia != "" || got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontEastAsia") || !slices.Contains(blocked, "FontSizeHalfPt") {
			t.Errorf("applyNormativeLayout(%q) references = font:%q size:%q blocked:%v, want uncertain font/size retained for review", text, got.FontEastAsia, got.FontSizeHalfPt, blocked)
		}
	}
}
