package paperast

import (
	"regexp"
	"strings"
)

var englishCaption = regexp.MustCompile(`(?i)^(figure|fig\.?|table)[ \t]+[0-9]+(?:[.\-][0-9]+)*(?:[ \t]*[:：.]|[ \t]+)\s*\S`)
var englishCaptionProse = regexp.MustCompile(`(?i)^(?:figure|fig\.?|table)[ \t]+[0-9]+(?:[.\-][0-9]+)*[ \t]+(?:shows?|illustrates?|depicts?|presents?|compares?|is|are|and|provides?|represents?|demonstrates?)\b`)
var chineseCaptionProse = regexp.MustCompile(`^(?:续)?[图表][0-9]+(?:[.\-][0-9]+)*(?:具体)?(?:给出|展示|显示|表明|说明|描述|描绘|反映|列出|提供|对比|比较)了`)

func translationSectionTitle(text string) bool {
	switch strings.Join(strings.Fields(text), "") {
	case "翻译部分", "外文翻译", "英文原文", "外文原文", "中文译文", "中文翻译":
		return true
	}
	return false
}

func captionDiscussion(text string) bool {
	// A completed predicate identifies a reference sentence even without commas;
	// noun titles such as “显示器结构” must remain eligible captions.
	return englishCaptionProse.MatchString(text) || chineseCaptionProse.MatchString(strings.Join(strings.Fields(text), "")) || strings.ContainsAny(text, "。！？") && strings.ContainsAny(text, "，,；;")
}
