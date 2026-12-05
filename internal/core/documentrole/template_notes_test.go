package documentrole

import "testing"

func TestTemplateEvidenceRequiresPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"本文研究小四号宋体与1.5倍行距的视觉效果。", false},
		{"Your abstract Your abstract Your abstract 关键词1，关键词2", true},
		{"Your abstract is a summary of research.", false},
	} {
		if got := HasTemplatePlaceholders(tc.text); got != tc.want {
			t.Errorf("HasTemplatePlaceholders(%q)=%v, want %v", tc.text, got, tc.want)
		}
	}
}
