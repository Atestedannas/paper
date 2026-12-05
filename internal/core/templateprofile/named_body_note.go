package templateprofile

import "strings"

// namedBodyInstructionIndices requires a local settings heading and a note
// that explicitly names body typography. Research prose is not a default rule.
func namedBodyInstructionIndices(paras []paragraph) []int {
	var result []int
	settings := false
	for i, p := range paras {
		text := requirementText(p.Text)
		if text == "" {
			continue
		}
		if text == "字体设置" && !p.InTable {
			settings = true
			continue
		}
		if settings && !p.InTable && strings.HasPrefix(text, "中文字体为") && strings.Contains(text, "正文行距") && strings.Contains(text, "段落首行缩进") && !strings.Contains(text, "示例") && !strings.Contains(text, "例如") && !strings.Contains(text, "假设") {
			result = append(result, i)
		}
		settings = false
	}
	return result
}
