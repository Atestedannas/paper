package documentrole

import "strings"

// Template instructions require independent placeholder evidence. A thesis
// discussing typography must not be classified from font words alone.
func HasTemplatePlaceholders(text string) bool {
	lower := strings.ToLower(text)
	return strings.Count(lower, "your abstract") >= 3 && (strings.Contains(text, "关键词1") || strings.Contains(lower, "keywords1"))
}

func IsTemplateFormatNote(text string) bool {
	t := strings.Join(strings.Fields(text), "")
	for _, marker := range []string{"三号", "四号", "五号", "字号", "行距", "缩进", "半角空格", "字体", "居中", "居左", "右对齐"} {
		if strings.Contains(t, marker) && (strings.HasPrefix(t, "中文为") && strings.Contains(t, "缩进") || strings.Contains(t, "正文") || strings.Contains(t, "摘要") || strings.Contains(t, "标题") || strings.Contains(t, "关键词") || strings.Contains(t, "图序") || strings.Contains(t, "表格") || strings.Contains(t, "注释") || strings.Contains(t, "致谢") || strings.Contains(t, "参考文献") || strings.HasPrefix(t, "公式居中") || strings.HasPrefix(t, "公式编号") || strings.HasPrefix(t, "ABSTRACT")) {
			return true
		}
	}
	return strings.HasPrefix(t, "列出作者直接阅读") || strings.HasPrefix(t, "参考文献需") || strings.HasPrefix(t, "参考文献采用") || strings.HasPrefix(t, "参考文献中主要责任者") || strings.HasPrefix(t, "英文摘要应与中文") || strings.HasPrefix(t, "论文的关键词是") || strings.Contains(t, "模板中的“公式式样”")
}
