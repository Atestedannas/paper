package templateprofile

import "regexp"

var annotatedTemplateHeading = regexp.MustCompile(`^(中文摘要|摘要|目录|目次|引言|绪论)(?:[（(](?:注意(?:[：:]|只有|只(?:保留|显示|列出|使用))[^）)]*|是对(?:论文|文章)[^）)]*|主要包括[一二三四五六七八九十0-9]+个部分)[）)])?$`)
var templateFormatNote = regexp.MustCompile(`^(?:黑体|宋体|楷体|仿宋|TimesNewRoman)(?:小?[一二三四五六七八九1-9]+号?)?(?:[，,、](?:居中|顶格|加粗|首行缩进[一二三四五六七八九两0-9]+(?:字符|格)|缩进[一二三四五六七八九两0-9]+(?:字符|格)))*$`)
var formattedSectionLabel = regexp.MustCompile(`^(目录|目次|参考文献|附录|致谢)[（(]([^（）()]+)[）)]$`)
var sampleLevelLabel = regexp.MustCompile(`^(?:[0-9]+[.．、]|[（(][0-9]+[）)]|[一二三四五六七八九]+、)?([一二三四五六七八九])级标题[0-9]*(?:[（(]([^（）()]+)[）)])?$`)

// An explicit teaching label supplies the level even when "1.三级标题" has no
// space or native outline. Ordinary research titles do not supply that cue.
func templateSampleHeadingLevel(text string) int {
	m := sampleLevelLabel.FindStringSubmatch(normalizeLabel(text))
	if len(m) != 3 || m[2] != "" && !templateFormatNote.MatchString(m[2]) {
		return 0
	}
	return map[string]int{"一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}[m[1]]
}

// Recognize the sample heading without using its inline teaching note as text.
func templateHeadingText(text string) string {
	normalized := normalizeLabel(text)
	if m := annotatedTemplateHeading.FindStringSubmatch(normalized); len(m) == 2 {
		if m[1] == "中文摘要" {
			return "摘要"
		}
		return m[1]
	}
	if m := formattedSectionLabel.FindStringSubmatch(normalized); len(m) == 3 && templateFormatNote.MatchString(m[2]) {
		return m[1]
	}
	return text
}
