package templateprofile

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNumberedReferenceRequirementKeepsPropertyScope(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	text := "（4）参考文献正文设置成字体：宋体，居左，字号：五号，固定行距22磅，段后、段前均为0行。"
	applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
	got, blocked := ExecutableStyle(profile.Styles["references"])
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "21" || got.Alignment != "left" || got.Line != "440" || got.LineRule != "exact" || got.BeforeLines != "0" || got.AfterLines != "0" || len(blocked) != 0 {
		t.Errorf("applyNormativeLayout(%q) = font:%q size:%q align:%q line:%q/%q spacing:%q/%q blocked:%v, want 宋体/21/left/440/exact/0/0/no conflicts", text, got.FontEastAsia, got.FontSizeHalfPt, got.Alignment, got.Line, got.LineRule, got.BeforeLines, got.AfterLines, blocked)
	}
	if profile.Styles["body"].FontSizeHalfPt != "" || profile.Styles["references_title"].FontSizeHalfPt != "" {
		t.Errorf("applyNormativeLayout(reference body) = unrelated styles %+v, want no body/title propagation", profile.Styles)
	}
}

func TestExtractRoleFormatSectionWithoutEnglishPlaceholders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reference-guide.docx")
	texts := []string{"参考文献的格式说明", "1. 参考文献在正文中引用的示例", "参考文献正文采用三号黑体。", "3. 参考文献的书写格式", "（4）参考文献正文设置成字体：宋体，居左，字号：五号，固定行距22磅，段后、段前均为0行。", "4. 参考文献的书写格式示例", "参考文献正文采用小四号黑体。", "1 绪论"}
	var body strings.Builder
	for _, text := range texts {
		body.WriteString(`<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`)
	}
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body.String() + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["references"]
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "21" || got.Line != "440" || got.PropertyEvidence["FontSizeHalfPt"].State != "resolved" {
		t.Errorf("Extract(scoped numbered Chinese guide) = %+v, want explicit 宋体/21/440 without examples", got)
	}
}

func TestFormatGuideStopsAtExplicitExampleIntroductions(t *testing.T) {
	for _, heading := range []string{"参考文献书写示例如下：", "参考文献书写示例（仅供参考）", "样例如下：", "书写例子如下："} {
		t.Run(heading, func(t *testing.T) {
			guide := confirmedInstructionGuidance([]paragraph{{Text: "参考文献的格式说明"}, {Text: heading}, {Text: "参考文献正文采用三号黑体。"}})
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, guide, nil)
			if rule := profile.Styles["references"]; rule.FontSizeHalfPt != "" || rule.FontEastAsia != "" {
				t.Errorf("confirmedInstructionGuidance(example heading %q) = %+v, want no example promoted to requirements", heading, rule)
			}
		})
	}
}

func TestRangeAndApproximateSizeDoNotBecomeExactRequirements(t *testing.T) {
	for _, clause := range []string{"字号不小于五号", "字号不大于五号", "字号至少五号", "字号为五号以上", "字号约为五号", "字号不超过五号", "字号在小四号与五号之间"} {
		t.Run(clause, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: "正文采用宋体，" + clause + "。"}}, nil)
			got, blocked := ExecutableStyle(profile.Styles["body"])
			if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
				t.Errorf("applyNormativeLayout(%q) = font:%q size:%q blocked:%v, want independent 宋体 with exact size unresolved", clause, got.FontEastAsia, got.FontSizeHalfPt, blocked)
			}
		})
	}
}

func TestNumericLineRangesPreserveIndependentCertainFormatting(t *testing.T) {
	for _, separator := range []string{"～", "~", "-", "—", "–", "至", "到"} {
		for _, firstUnit := range []string{"", "倍"} {
			text := "正文采用小四号宋体行距1.2" + firstUnit + separator + "1.5倍，首行缩进两个字符。"
			t.Run(text, func(t *testing.T) {
				profile := &Profile{Styles: map[string]StyleRule{}}
				applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
				got, blocked := ExecutableStyle(profile.Styles["body"])
				if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.FirstLineChars != "200" || got.Line != "" || got.LineRule != "" || !slices.Contains(blocked, "Line") || !slices.Contains(blocked, "LineRule") {
					t.Errorf("applyNormativeLayout(%q) = font:%q size:%q first:%q line:%q/%q blocked:%v, want 宋体/24/200 with line range unresolved", text, got.FontEastAsia, got.FontSizeHalfPt, got.FirstLineChars, got.Line, got.LineRule, blocked)
				}
			})
		}
	}
}

func TestChineseSizeRangesPreserveIndependentCertainFormatting(t *testing.T) {
	for _, size := range []string{"四至五号", "四号至五号", "小四～五号", "小四号—五号", "四到五号"} {
		text := "参考文献采用" + size + "宋体，居左。"
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			got, blocked := ExecutableStyle(profile.Styles["references"])
			if got.FontEastAsia != "宋体" || got.Alignment != "left" || got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") || slices.Contains(blocked, "FontEastAsia") || slices.Contains(blocked, "Alignment") {
				t.Errorf("applyNormativeLayout(%q) = font:%q align:%q size:%q blocked:%v, want independent 宋体/left with only size range unresolved", text, got.FontEastAsia, got.Alignment, got.FontSizeHalfPt, blocked)
			}
		})
	}
}

func TestRangeDetectionDoesNotBlockUnrelatedWords(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	text := "正文采用小四号宋体，首行缩进两个字符，行距1.5倍，英文和中文之间统一。"
	applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
	got, blocked := ExecutableStyle(profile.Styles["body"])
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.Line != "360" || got.FirstLineChars != "200" || len(blocked) != 0 || uncertainRequirementText("正文采用小四号宋体直至毕业") {
		t.Errorf("applyNormativeLayout(unrelated 之间/至) = %+v blocked:%v, want exact formatting retained", got, blocked)
	}
}

func TestNegatedFormatValueIsNeverPromotedToRequirement(t *testing.T) {
	for _, text := range []string{"正文不是小四号宋体。", "正文不为小四号宋体。", "正文并非小四号宋体。", "正文不宜采用小四号宋体。", "正文不得为小四号宋体。"} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			got, blocked := ExecutableStyle(profile.Styles["body"])
			if got.FontEastAsia != "" || got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontEastAsia") || !slices.Contains(blocked, "FontSizeHalfPt") {
				t.Errorf("applyNormativeLayout(%q) = font:%q size:%q blocked:%v, want no negated value and both properties under review", text, got.FontEastAsia, got.FontSizeHalfPt, blocked)
			}
		})
	}
}

func TestCaptionPlacementDoesNotEraseExplicitIndentEvidence(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "表题首行缩进两个字符。"}, {Text: "表序和表题置于表格上方中间位置。"}}, nil)
	got := profile.Styles["table_caption"]
	if got.FirstLineChars != "200" || got.PropertyEvidence["FirstLineChars"].State != "resolved" || got.Alignment != "center" {
		t.Errorf("applyNormativeLayout(explicit caption indent then placement) = %+v, want explicit200 retained with centered alignment", got)
	}
	applyNormativeLayout(profile, []paragraph{{Text: "表题首行缩进3个字符。"}, {Text: "表序和表题置于表格上方中间位置。"}}, nil)
	got, blocked := ExecutableStyle(profile.Styles["table_caption"])
	if got.FirstLineChars != "" || !slices.Contains(blocked, "FirstLineChars") || got.Alignment != "center" {
		t.Errorf("ExecutableStyle(conflicting caption indent then placement) = %+v blocked:%v, want conflict retained and independent center executable", got, blocked)
	}
}

func TestCaptionPlacementDoesNotHideUnresolvedSampleIndent(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{"table_caption": {PropertyEvidence: map[string]PropertyEvidence{"FirstLineChars": {State: "conflicting_samples", Source: "template_samples"}}}}}
	applyNormativeLayout(profile, []paragraph{{Text: "表序和表题置于表格上方中间位置。"}}, nil)
	got, blocked := ExecutableStyle(profile.Styles["table_caption"])
	if got.Alignment != "center" || !slices.Contains(blocked, "FirstLineChars") {
		t.Errorf("ExecutableStyle(sample indent conflict plus placement) = %+v blocked:%v, want unresolved indent retained with executable center", got, blocked)
	}
}
