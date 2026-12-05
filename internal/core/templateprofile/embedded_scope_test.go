package templateprofile

import "testing"

func TestRequirementsWithEmbeddedCoverScope(t *testing.T) {
	paras := []paragraph{{Text: "某大学本科生毕业论文（设计）撰写规范要求"}, {Text: "一、整体要求"}, {Text: "学号："}, {Text: "某 大 学"}, {Text: "毕业论文（设计）"}, {Text: "论文独创性声明"}, {Text: "摘 要（小四号）："}, {Text: "1 绪论"}}
	scope, selected := SelectTemplateScope(paras)
	if scope.SelectedSample == "" || len(selected) != 6 || selected[0].Text != "学号：" {
		t.Fatalf("SelectTemplateScope combined guide: scope=%+v selected=%d, want cover scope at index 2", scope, len(selected))
	}
	for _, tc := range []struct {
		name  string
		paras []paragraph
	}{
		{"ordinary thesis", paras[2:]},
		{"no declaration", append(append([]paragraph{}, paras[:5]...), paras[6:]...)},
		{"no abstract", paras[:6]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, selected := SelectTemplateScope(tc.paras)
			if scope.SelectedSample != "" || len(selected) != len(tc.paras) {
				t.Errorf("SelectTemplateScope(%s)=%+v, want unchanged ambiguous scope", tc.name, scope)
			}
		})
	}
}

func TestEmbeddedScopeRejectsMultipleCovers(t *testing.T) {
	paras := []paragraph{{Text: "本科毕业论文撰写规范"}}
	sample := []paragraph{{Text: "学号："}, {Text: "毕业论文（设计）"}, {Text: "原创性声明"}, {Text: "摘要"}}
	paras = append(paras, sample...)
	paras = append(paras, sample...)
	scope, selected := SelectTemplateScope(paras)
	if scope.SelectedSample != "" || len(selected) != len(paras) {
		t.Errorf("multiple embedded covers: scope=%+v selected=%d, want unchanged scope", scope, len(selected))
	}
}
