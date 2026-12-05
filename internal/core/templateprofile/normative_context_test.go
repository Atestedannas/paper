package templateprofile

import (
	"slices"
	"strings"
	"testing"
)

func TestReviewedGlobalLatinFontRetainsProvenance(t *testing.T) {
	for _, font := range []string{"Times New Roman", "Arial"} {
		text := "用户审订补充（2026年10月10日）：英文和数字字体为 " + font + "；中文字体维持各角色要求。本补充来源于用户审查意见，不属于学校原文件原文。"
		profile := &Profile{Styles: map[string]StyleRule{
			"heading_3":   {FontEastAsia: "黑体", FontHAnsi: "宋体", PropertyEvidence: map[string]PropertyEvidence{"FontHAnsi": {State: "conflicting_samples", Source: "template_samples"}}},
			"cover_title": {FontASCII: "Calibri"},
		}}
		applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
		got, blocked := ExecutableStyle(profile.Styles["heading_3"])
		if got.FontASCII != font || got.FontHAnsi != font || got.FontEastAsia != "黑体" || slices.Contains(blocked, "FontHAnsi") {
			t.Errorf("applyNormativeLayout(reviewed font %q) = ascii:%q hansi:%q cjk:%q blocked:%v, want %q/%q/黑体 and resolved hansi", font, got.FontASCII, got.FontHAnsi, got.FontEastAsia, blocked, font, font)
		}
		if evidence := profile.Styles["heading_3"].PropertyEvidence["FontHAnsi"].Source; !strings.Contains(evidence, "用户审订补充") {
			t.Errorf("applyNormativeLayout(reviewed font %q) source = %q, want retained review provenance", font, evidence)
		}
		if got := profile.Styles["cover_title"].FontASCII; got != "Calibri" {
			t.Errorf("applyNormativeLayout(reviewed font %q) cover font = %q, want Calibri", font, got)
		}
	}
}

func TestReviewedGlobalLatinFontDoesNotPromoteExamplesOrOptions(t *testing.T) {
	for _, text := range []string{
		"示例：英文和数字字体为Arial。",
		"假设用户审订补充：英文和数字字体为Arial。",
		"用户审订补充：英文和数字字体为Arial或Calibri。",
		"用户审订补充：图题采用五号宋体，英文和数字字体为Arial。",
	} {
		profile := &Profile{Styles: map[string]StyleRule{"body": {FontASCII: "Times New Roman"}}}
		applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
		if got := profile.Styles["body"].FontASCII; got != "Times New Roman" {
			t.Errorf("applyNormativeLayout(%q) body font = %q, want Times New Roman without global propagation", text, got)
		}
	}
}

func TestContentDescriptionDoesNotMakeFollowingExactFontOptional(t *testing.T) {
	for _, tc := range []struct{ text, role, size string }{
		{"参考文献应是毕业设计或论文作者亲自考察过的对自己的设计或论文有参考价值的文献，用五号宋体编写。参考文献应具有权威性。", "references", "21"},
		{"目次页由毕业设计或论文的章、节、条等序号和名称构成，字体用小四号宋体，目录层次为2-4级。", "toc_entry", "24"},
	} {
		profile := &Profile{Styles: map[string]StyleRule{tc.role: {FontEastAsia: "黑体", FontSizeHalfPt: "32"}}}
		applyNormativeLayout(profile, []paragraph{{Text: tc.text}}, nil)
		got, blocked := ExecutableStyle(profile.Styles[tc.role])
		if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != tc.size || slices.Contains(blocked, "FontEastAsia") || slices.Contains(blocked, "FontSizeHalfPt") {
			t.Errorf("applyNormativeLayout(%q) %s = font:%q size:%q blocked:%v, want 宋体/%s and resolved font/size", tc.text, tc.role, got.FontEastAsia, got.FontSizeHalfPt, blocked, tc.size)
		}
	}
}

func TestContentDescriptionStillProtectsOptionalFormatting(t *testing.T) {
	for _, text := range []string{
		"参考文献应是亲自考察过的资料，用五号宋体或黑体编写。",
		"参考文献应是亲自考察过的资料，可用五号宋体编写。",
		"参考文献可由多种资料组成，用五号宋体编写。",
	} {
		profile := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
		got, blocked := ExecutableStyle(profile.Styles["references"])
		if got.FontEastAsia != "" || got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontEastAsia") {
			t.Errorf("applyNormativeLayout(%q) = font:%q size:%q blocked:%v, want optional formatting preserved for review", text, got.FontEastAsia, got.FontSizeHalfPt, blocked)
		}
	}
}
