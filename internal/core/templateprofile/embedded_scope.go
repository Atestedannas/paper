package templateprofile

import "strings"

// embeddedTemplateStart recognizes a complete example following a writing
// guide. A cover title alone, or ordinary thesis front matter, is insufficient.
// Multiple candidate covers remain ambiguous and are not silently selected.
func embeddedTemplateStart(paras []paragraph) (int, bool) {
	compact := func(text string) string { return strings.Join(strings.Fields(text), "") }
	guide := false
	for _, p := range paras {
		text := compact(p.Text)
		if text == "" {
			continue
		}
		guide = strings.Contains(text, "撰写规范") || strings.Contains(text, "写作规范")
		break
	}
	if !guide {
		return 0, false
	}
	starts := []int{}
	for i, p := range paras {
		title := compact(p.Text)
		if title != "毕业论文（设计）" && title != "毕业论文(设计)" && title != "本科毕业论文（设计）" {
			continue
		}
		start := -1
		for j := i - 1; j >= 0 && j >= i-6; j-- {
			if strings.HasPrefix(compact(paras[j].Text), "学号：") || strings.HasPrefix(compact(paras[j].Text), "学号:") {
				start = j
				break
			}
		}
		if start < 1 {
			continue
		}
		declaration, abstract := false, false
		for j := i + 1; j < len(paras) && j <= i+80; j++ {
			text := compact(paras[j].Text)
			if len([]rune(text)) <= 45 && (strings.HasSuffix(text, "独创性声明") || strings.HasSuffix(text, "原创性声明")) {
				declaration = true
			}
			if declaration && (text == "摘要" || strings.HasPrefix(text, "摘要（") || strings.HasPrefix(text, "摘要(")) {
				abstract = true
				break
			}
		}
		if abstract {
			starts = append(starts, start)
		}
	}
	if len(starts) != 1 {
		return 0, false
	}
	return starts[0], true
}
