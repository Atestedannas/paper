package templateprofile

import "strings"

// tableComponentFontClauses requires a same-paragraph definition explicitly
// including captions. It projects only the immediately following font sentence.
func tableComponentFontClauses(original string) ([]normativeRequirementClause, bool) {
	sentences := strings.SplitN(requirementText(original), "。", 3)
	if len(sentences) < 2 || sentences[0] != "表格一般由表、表题、表注构成" && sentences[0] != "表格由表、表题、表注构成" {
		return nil, false
	}
	parts := strings.FieldsFunc(sentences[1], func(ch rune) bool { return ch == '，' || ch == ',' })
	if len(parts) == 0 || !strings.HasPrefix(parts[0], "文字中文") || !normativePredicate.MatchString(strings.TrimPrefix(parts[0], "文字中文")) {
		return nil, false
	}
	for index, part := range parts {
		if index > 0 && !strings.HasPrefix(part, "英文和阿拉伯数字") && !strings.HasPrefix(part, "字号") {
			return nil, false
		}
		for _, marker := range []string{"行距", "行间距", "段前", "段后", "缩进", "居中", "居左", "居右", "对齐", "加粗"} {
			if strings.Contains(part, marker) {
				return nil, false
			}
		}
	}
	clauses := normativeRequirementClauses("表题" + strings.TrimPrefix(sentences[1], "文字"))
	for index := range clauses {
		clauses[index].Text = strings.Replace(clauses[index].Text, "表题", "文字", 1)
		clauses[index].Source = original
	}
	if len(sentences) == 3 {
		clauses = append(clauses, normativeRequirementClauses(sentences[2])...)
	}
	return clauses, true
}
